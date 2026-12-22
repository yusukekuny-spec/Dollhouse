package gateway

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// AuthorityFile is what other computers must trust, inside the tls folder.
const AuthorityFile = "authority.pem"

// certificates renews the certificate while the server runs, which may be for years.
type certificates struct {
	dir     string
	mu      sync.Mutex
	pair    *tls.Certificate
	checked time.Time
}

func (c *certificates) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pair != nil && time.Since(c.checked) < time.Hour {
		return c.pair, nil
	}
	cert, key, err := Certificate(c.dir)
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

// Certificate returns the server's certificate and key files. It makes them on
// first use and again when they are about to end or the server's addresses
// changed. The authority stays the same, so other computers keep trusting it.
func Certificate(dir string) (cert, key string, err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", err
	}
	cert, key = filepath.Join(dir, "server.pem"), filepath.Join(dir, "server.key")
	names, ips := serverNames()
	if current(cert, key, names, ips) {
		return cert, key, nil
	}
	ca, caKey, err := authority(dir)
	if err != nil {
		return "", "", err
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", err
	}
	t := &x509.Certificate{
		SerialNumber: serial(), Subject: pkix.Name{CommonName: names[0]},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(0, 0, 397), // Apple devices refuse longer ones
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames: names, IPAddresses: ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, t, ca, &k.PublicKey, caKey)
	if err != nil {
		return "", "", err
	}
	return cert, key, writePair(cert, key, der, k)
}

func authority(dir string) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	cert, key := filepath.Join(dir, AuthorityFile), filepath.Join(dir, "authority.key")
	if pair, err := tls.LoadX509KeyPair(cert, key); err == nil {
		if k, ok := pair.PrivateKey.(*ecdsa.PrivateKey); ok && time.Now().AddDate(0, 0, 398).Before(pair.Leaf.NotAfter) {
			return pair.Leaf, k, nil
		}
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	t := &x509.Certificate{
		SerialNumber: serial(), Subject: pkix.Name{CommonName: "AI server on " + hostname()},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(10, 0, 0),
		KeyUsage: x509.KeyUsageCertSign, IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &k.PublicKey, k)
	if err != nil {
		return nil, nil, err
	}
	if err := writePair(cert, key, der, k); err != nil {
		return nil, nil, err
	}
	ca, err := x509.ParseCertificate(der)
	return ca, k, err
}

func current(cert, key string, names []string, ips []net.IP) bool {
	pair, err := tls.LoadX509KeyPair(cert, key)
	if err != nil || time.Now().AddDate(0, 0, 30).After(pair.Leaf.NotAfter) {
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
	return names, append([]net.IP{net.IPv4(127, 0, 0, 1)}, Addresses()...)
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
