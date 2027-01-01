package gateway

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// AuthorityFile is what other computers must trust, inside the tls folder.
const AuthorityFile = "authority.pem"

// certificates renews the certificate while the server runs, which may be for years.
type certificates struct {
	dir      string
	replaced func(why string) // told when the authority had to be made anew
	mu       sync.Mutex
	pair     *tls.Certificate
	checked  time.Time
}

func (c *certificates) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pair != nil && time.Since(c.checked) < time.Hour {
		return c.pair, nil
	}
	cert, key, err := Certificate(c.dir, c.replaced)
	if err == nil {
		var pair tls.Certificate
		if pair, err = tls.LoadX509KeyPair(cert, key); err == nil {
			c.pair, c.checked = &pair, time.Now()
		}
	}
	if err != nil && c.pair != nil {
		return c.pair, nil // the old one is better than none
	}
	return c.pair, err
}

// Renewing gives a server the certificate in dir, renewed while it runs, for
// tls.Config.GetCertificate. replaced, when not nil, is told whenever the
// authority had to be made anew, so the user can be told which file changed.
func Renewing(dir string, replaced func(why string)) func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	return (&certificates{dir: dir, replaced: replaced}).get
}

// Certificate returns the server's certificate and key files. It makes them on
// first use and again when they are about to end or the server's addresses
// changed. The authority stays the same, so other computers keep trusting it,
// and so does the server's key, so a computer that pinned it keeps trusting it.
// replaced, when not nil, is told why an existing authority had to be made anew.
func Certificate(dir string, replaced func(why string)) (cert, key string, err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", err
	}
	cert, key = filepath.Join(dir, "server.pem"), filepath.Join(dir, "server.key")
	ca, caKey, err := authority(dir, replaced)
	if err != nil {
		return "", "", err
	}
	names, ips := allowedNames(ca)
	if current(cert, key, names, ips, ca) {
		return cert, key, nil
	}
	k := serverKey(key)
	if k == nil {
		if k, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader); err != nil {
			return "", "", err
		}
	}
	t := &x509.Certificate{
		SerialNumber: serial(), Subject: pkix.Name{CommonName: names[0]},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(0, 0, 397), // Apple devices refuse longer ones
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames: names, IPAddresses: ips,
	}
	if t.NotAfter.After(ca.NotAfter) {
		t.NotAfter = ca.NotAfter
	}
	der, err := x509.CreateCertificate(rand.Reader, t, ca, &k.PublicKey, caKey)
	if err != nil {
		return "", "", err
	}
	return cert, key, writePair(cert, key, der, k)
}

// serverKey is the key of the last certificate, so that it stays the same.
func serverKey(file string) *ecdsa.PrivateKey {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	block, _ := pem.Decode(b)
	if block == nil {
		return nil
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil
	}
	ek, _ := k.(*ecdsa.PrivateKey)
	return ek
}

// KeyPin is the fingerprint of the server's key, as curl's --pinnedpubkey and
// most HTTP clients take it. A computer that checks it needs no authority.
func KeyPin(dir string) (string, error) {
	b, err := os.ReadFile(filepath.Join(dir, "server.pem"))
	if err != nil {
		return "", err
	}
	block, _ := pem.Decode(b)
	if block == nil {
		return "", errors.New("the server certificate is damaged")
	}
	c, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(c.RawSubjectPublicKeyInfo)
	return "sha256//" + base64.StdEncoding.EncodeToString(sum[:]), nil
}

// privateRanges are all the authority may vouch for besides this computer's
// names: loopback, the private ranges and the shared range that VPNs such as
// Tailscale use. Whole ranges, so that a new address from Wi-Fi, a VPN or a
// bridge needs no new authority, and still never a public address.
var privateRanges = func() []*net.IPNet {
	var out []*net.IPNet
	for _, s := range []string{"127.0.0.0/8", "::1/128", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "fc00::/7"} {
		_, n, _ := net.ParseCIDR(s)
		out = append(out, n)
	}
	return out
}()

// hostScope is what a new authority may vouch for: this computer's names, and
// the private address ranges, never public ones.
func hostScope() ([]string, []*net.IPNet) {
	names := []string{"localhost"}
	if h := hostname(); h != "localhost" && plainName.MatchString(h) {
		names = append(names, h)
	}
	ranges := make([]*net.IPNet, len(privateRanges))
	for i, r := range privateRanges {
		ranges[i] = &net.IPNet{IP: slices.Clone(r.IP), Mask: slices.Clone(r.Mask)}
	}
	return names, ranges
}

// inPrivate says whether every address of r lies in one of the private ranges.
func inPrivate(r *net.IPNet) bool {
	ones, bits := r.Mask.Size()
	return bits > 0 && slices.ContainsFunc(privateRanges, func(p *net.IPNet) bool {
		pOnes, pBits := p.Mask.Size()
		return pBits == bits && ones >= pOnes && p.Contains(r.IP)
	})
}

// misfit says why a stored authority cannot stay, or "" when it can: it must
// be limited to this computer's names and to private addresses, and cover the
// names and private addresses this computer has now.
func misfit(ca *x509.Certificate, names []string) string {
	switch {
	case ca == nil || !ca.IsCA:
		return "could not be read"
	case !ca.PermittedDNSDomainsCritical || len(ca.PermittedDNSDomains) == 0 || len(ca.PermittedIPRanges) == 0:
		return "had no limits, so it could vouch for any web site"
	}
	for _, d := range ca.PermittedDNSDomains {
		if !slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, d) }) {
			return "vouched for names other than this computer's"
		}
	}
	if slices.ContainsFunc(ca.PermittedIPRanges, func(r *net.IPNet) bool { return !inPrivate(r) }) {
		return "vouched for addresses outside the private ranges"
	}
	for _, n := range names {
		if !slices.ContainsFunc(ca.PermittedDNSDomains, func(d string) bool { return underDomain(n, d) }) {
			return "did not cover this computer's name " + n
		}
	}
	for _, ip := range append([]net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}, Addresses()...) {
		if v4 := ip.To4(); v4 != nil {
			ip = v4
		}
		if inPrivate(&net.IPNet{IP: ip, Mask: net.CIDRMask(len(ip)*8, len(ip)*8)}) &&
			!slices.ContainsFunc(ca.PermittedIPRanges, func(r *net.IPNet) bool { return r.Contains(ip) }) {
			return "did not cover this computer's address " + ip.String()
		}
	}
	return ""
}

const authorityLife = 2 // years

var plainName = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9_-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9_-]*[A-Za-z0-9])?)*$`)

func authority(dir string, replaced func(why string)) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	names, ranges := hostScope()
	cert, key := filepath.Join(dir, AuthorityFile), filepath.Join(dir, "authority.key")
	// Replace an authority that is unlimited, too wide, or no longer covers this
	// computer. The server key is kept either way, for pinned clients.
	why := ""
	if pair, err := tls.LoadX509KeyPair(cert, key); err == nil {
		k, ok := pair.PrivateKey.(*ecdsa.PrivateKey)
		switch why = misfit(pair.Leaf, names); {
		case why == "" && !ok:
			why = "could not be read"
		case why == "" && !time.Now().AddDate(0, 0, 30).Before(pair.Leaf.NotAfter):
			why = "was about to end"
		case why == "":
			return pair.Leaf, k, nil
		}
	} else if _, err := os.Stat(cert); err == nil {
		why = "could not be read"
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	t := &x509.Certificate{
		SerialNumber: serial(), Subject: pkix.Name{CommonName: "AI server on " + hostname()},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(authorityLife, 0, 0),
		KeyUsage: x509.KeyUsageCertSign, IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true,
		PermittedDNSDomainsCritical: true, PermittedDNSDomains: names, PermittedIPRanges: ranges,
	}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &k.PublicKey, k)
	if err != nil {
		return nil, nil, err
	}
	if err := writePair(cert, key, der, k); err != nil {
		return nil, nil, err
	}
	if why != "" && replaced != nil {
		replaced(why)
	}
	ca, err := x509.ParseCertificate(der)
	return ca, k, err
}

// allowedNames are this server's names and addresses that the authority may vouch for.
func allowedNames(ca *x509.Certificate) ([]string, []net.IP) {
	names, ips := serverNames()
	if !ca.PermittedDNSDomainsCritical && len(ca.PermittedDNSDomains)+len(ca.PermittedIPRanges) == 0 {
		return names, ips
	}
	names = slices.DeleteFunc(names, func(n string) bool {
		return !slices.ContainsFunc(ca.PermittedDNSDomains, func(d string) bool { return underDomain(n, d) })
	})
	if len(names) == 0 {
		names = []string{"localhost"}
	}
	ips = slices.DeleteFunc(ips, func(ip net.IP) bool {
		return !slices.ContainsFunc(ca.PermittedIPRanges, func(r *net.IPNet) bool { return r.Contains(ip) })
	})
	return names, ips
}

// underDomain follows the rules for name limits: "a.b" allows a.b and its
// subdomains, ".b" only subdomains.
func underDomain(name, domain string) bool {
	name, domain = strings.ToLower(name), strings.ToLower(domain)
	if strings.HasPrefix(domain, ".") {
		return strings.HasSuffix(name, domain)
	}
	return name == domain || strings.HasSuffix(name, "."+domain)
}

func current(cert, key string, names []string, ips []net.IP, ca *x509.Certificate) bool {
	pair, err := tls.LoadX509KeyPair(cert, key)
	if err != nil || pair.Leaf == nil || pair.Leaf.CheckSignatureFrom(ca) != nil || time.Now().AddDate(0, 0, 30).After(pair.Leaf.NotAfter) {
		return false
	}
	for _, n := range names {
		if !slices.Contains(pair.Leaf.DNSNames, n) {
			return false
		}
	}
	for _, ip := range ips {
		if !slices.ContainsFunc(pair.Leaf.IPAddresses, ip.Equal) {
			return false
		}
	}
	return true
}

func writePair(cert, key string, der []byte, k *ecdsa.PrivateKey) error {
	kb, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		return err
	}
	if err := os.WriteFile(key, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb}), 0o600); err != nil {
		return err
	}
	return os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644)
}

func serial() *big.Int {
	n, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	return n
}

func hostname() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "localhost"
	}
	return h
}

func serverNames() ([]string, []net.IP) {
	names := []string{hostname()}
	if names[0] != "localhost" {
		names = append(names, "localhost")
	}
	return names, append([]net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}, Addresses()...)
}

// Addresses are this computer's own addresses on its networks.
func Addresses() []net.IP {
	var out []net.IP
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.IsGlobalUnicast() {
			out = append(out, n.IP)
		}
	}
	return out
}
