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
	if _, _, err := Certificate(dir); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"accounts.google.com", "www.yourbank.example"} {
		if verify(t, dir, sign(t, dir, []string{name}, nil), name) == nil {
			t.Errorf("a forged certificate for %s passes", name)
		}
	}
	if verify(t, dir, sign(t, dir, nil, []net.IP{net.ParseIP("8.8.8.8")}), "8.8.8.8") == nil {
		t.Error("a forged certificate for a public address passes")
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
	for _, network := range pair.Leaf.PermittedIPRanges {
		if ones, bits := network.Mask.Size(); ones != bits || bits == 0 {
			t.Errorf("subnet-wide permission: %v", network)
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
	if _, _, err := Certificate(dir); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(filepath.Join(dir, AuthorityFile)); string(after) == string(before) {
		t.Error("the unrestricted authority was retained")
	}
}

// The server's key stays the same when its certificate is made again, so a pin keeps working.
func TestKeyPinSurvivesRenewal(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := Certificate(dir); err != nil {
		t.Fatal(err)
	}
	pin, err := KeyPin(dir)
	if err != nil || !strings.HasPrefix(pin, "sha256//") || len(pin) != len("sha256//")+44 {
		t.Fatalf("%q %v", pin, err)
	}
	os.Remove(filepath.Join(dir, "server.pem")) // as when it is about to end
	if _, _, err := Certificate(dir); err != nil {
		t.Fatal(err)
	}
	if again, _ := KeyPin(dir); again != pin {
		t.Errorf("the pin changed from %s to %s", pin, again)
	}
	get := Renewing(dir)
	c, err := get(nil)
	if err != nil || c == nil || c.Leaf == nil {
		t.Fatalf("%v %v", c, err)
	}
}
