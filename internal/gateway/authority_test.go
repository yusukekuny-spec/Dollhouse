package gateway

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// sign makes a certificate with the authority's key, as whoever stole it would.
func sign(t *testing.T, dir string, names []string, ips []net.IP) *x509.Certificate {
	t.Helper()
	pair, err := tls.LoadX509KeyPair(filepath.Join(dir, AuthorityFile), filepath.Join(dir, "authority.key"))
	if err != nil {
		t.Fatal(err)
	}
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "x"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames: names, IPAddresses: ips}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, pair.Leaf, &k.PublicKey, pair.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	leaf, _ := x509.ParseCertificate(der)
	return leaf
}

func verify(t *testing.T, dir string, leaf *x509.Certificate, name string) error {
	t.Helper()
	pair, _ := tls.LoadX509KeyPair(filepath.Join(dir, AuthorityFile), filepath.Join(dir, "authority.key"))
	roots := x509.NewCertPool()
	roots.AddCert(pair.Leaf)
	_, err := leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: name})
	return err
}

// Whoever gets the authority's key must not be able to pose as other web sites.
func TestAuthorityVouchesOnlyForThisComputer(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := Certificate(dir, nil); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"accounts.google.com", "www.yourbank.example"} {
		if verify(t, dir, sign(t, dir, []string{name}, nil), name) == nil {
			t.Errorf("a forged certificate for %s passes", name)
		}
	}
	for _, ip := range []string{"8.8.8.8", "2001:4860:4860::8888"} {
		if verify(t, dir, sign(t, dir, nil, []net.IP{net.ParseIP(ip)}), ip) == nil {
			t.Errorf("a forged certificate for the public address %s passes", ip)
		}
	}
	for name, ips := range map[string][]net.IP{"localhost": nil, "127.0.0.1": {net.ParseIP("127.0.0.1")}} {
		names := []string{"localhost"}
		if ips == nil {
			names = []string{name}
		}
		if err := verify(t, dir, sign(t, dir, names, ips), name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	pair, _ := tls.LoadX509KeyPair(filepath.Join(dir, AuthorityFile), filepath.Join(dir, "authority.key"))
	// Whole private ranges are allowed, so that a new address on this computer
	// needs no new authority; anything public is not.
	for _, network := range pair.Leaf.PermittedIPRanges {
		if !inPrivate(network) {
			t.Errorf("permission outside the private ranges: %v", network)
		}
	}
	for _, name := range pair.Leaf.PermittedDNSDomains {
		if name == ".local" {
			t.Error("all .local names allowed")
		}
	}
	if life := time.Until(pair.Leaf.NotAfter); life > 2*366*24*time.Hour {
		t.Errorf("the authority lasts %v", life)
	}
	// Saya's own certificate passes.
	server, _ := tls.LoadX509KeyPair(filepath.Join(dir, "server.pem"), filepath.Join(dir, "server.key"))
	if err := verify(t, dir, server.Leaf, "localhost"); err != nil {
		t.Errorf("Saya's own certificate: %v", err)
	}
	if err := verify(t, dir, server.Leaf, "127.0.0.1"); err != nil {
		t.Errorf("Saya's own certificate by address: %v", err)
	}
}

// storeAuthority writes an authority limited to names and ranges, as an
// earlier Saya or someone else may have left it.
func storeAuthority(t *testing.T, dir string, names []string, ranges []*net.IPNet) []byte {
	t.Helper()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: "AI server on " + hostname()},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(2, 0, 0),
		KeyUsage: x509.KeyUsageCertSign, IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true,
		PermittedDNSDomainsCritical: true, PermittedDNSDomains: names, PermittedIPRanges: ranges}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePair(filepath.Join(dir, AuthorityFile), filepath.Join(dir, "authority.key"), der, k); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, AuthorityFile))
	return b
}

// exact is one address as a range of one, as earlier authorities held them.
func exact(ip net.IP) *net.IPNet {
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	return &net.IPNet{IP: ip, Mask: net.CIDRMask(len(ip)*8, len(ip)*8)}
}

// An address that goes away (Wi-Fi, a VPN, a bridge) must not replace the
// authority, or every computer that trusts authority.pem stops trusting Saya.
// This is an authority as earlier versions made it, one range per address,
// with one address the computer no longer has.
func TestAuthorityStaysWhenAnAddressGoesAway(t *testing.T) {
	dir := t.TempDir()
	names, _ := hostScope()
	ranges := []*net.IPNet{exact(net.IPv4(10, 99, 99, 99))}
	for _, ip := range append([]net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}, Addresses()...) {
		if r := exact(ip); inPrivate(r) {
			ranges = append(ranges, r)
		}
	}
	before := storeAuthority(t, dir, names, ranges)
	var told []string
	if _, _, err := Certificate(dir, func(why string) { told = append(told, why) }); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(filepath.Join(dir, AuthorityFile)); string(after) != string(before) {
		t.Error("losing one address replaced the authority")
	}
	if len(told) > 0 {
		t.Errorf("a kept authority was reported as new: %v", told)
	}
}

// An authority that is too wide or misses this computer is replaced, and
// the replacement is reported with the reason; a first authority is not.
func TestReplacedAuthorityIsReported(t *testing.T) {
	names, ranges := hostScope()
	_, world, _ := net.ParseCIDR("0.0.0.0/0")
	type stored struct {
		names  []string
		ranges []*net.IPNet
		why    string
	}
	cases := map[string]stored{
		"public range": {names, append(ranges, world), "outside the private ranges"},
		"other names":  {append(names, "example.com"), ranges, "names other than"},
		"no ip limit":  {names, nil, "no limits"},
		"misses an ip": {names, []*net.IPNet{exact(net.IPv4(127, 0, 0, 1))}, "address ::1"},
	}
	if len(names) > 1 { // a computer with its own name, as most have
		cases["misses a name"] = stored{names[:1], ranges, "name " + names[1]}
	}
	for name, c := range cases {
		dir := t.TempDir()
		before := storeAuthority(t, dir, c.names, c.ranges)
		var told []string
		if _, _, err := Certificate(dir, func(why string) { told = append(told, why) }); err != nil {
			t.Fatal(name, err)
		}
		if after, _ := os.ReadFile(filepath.Join(dir, AuthorityFile)); string(after) == string(before) {
			t.Errorf("%s: the authority was kept", name)
		}
		if len(told) != 1 || !strings.Contains(told[0], c.why) {
			t.Errorf("%s: reported %q, want one report about %q", name, told, c.why)
		}
	}
	dir := t.TempDir()
	if _, _, err := Certificate(dir, func(why string) { t.Errorf("a first authority was reported: %s", why) }); err != nil {
		t.Fatal(err)
	}
}

// Unconstrained authorities require a new trust anchor.
func TestUnconstrainedAuthorityIsReplaced(t *testing.T) {
	dir := t.TempDir()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "AI server"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(10, 0, 0),
		KeyUsage: x509.KeyUsageCertSign, IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	if err := writePair(filepath.Join(dir, AuthorityFile), filepath.Join(dir, "authority.key"), der, k); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(dir, AuthorityFile))
	if _, _, err := Certificate(dir, nil); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(filepath.Join(dir, AuthorityFile)); string(after) == string(before) {
		t.Error("the unrestricted authority was retained")
	}
}

// The server's key stays the same when its certificate is made again, so a pin keeps working.
func TestKeyPinSurvivesRenewal(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := Certificate(dir, nil); err != nil {
		t.Fatal(err)
	}
	pin, err := KeyPin(dir)
	if err != nil || !strings.HasPrefix(pin, "sha256//") || len(pin) != len("sha256//")+44 {
		t.Fatalf("%q %v", pin, err)
	}
	os.Remove(filepath.Join(dir, "server.pem")) // as when it is about to end
	if _, _, err := Certificate(dir, nil); err != nil {
		t.Fatal(err)
	}
	if again, _ := KeyPin(dir); again != pin {
		t.Errorf("the pin changed from %s to %s", pin, again)
	}
	get := Renewing(dir, nil)
	c, err := get(nil)
	if err != nil || c == nil || c.Leaf == nil {
		t.Fatalf("%v %v", c, err)
	}
}
