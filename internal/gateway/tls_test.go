package gateway

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"dollhouse/engine/internal/state"
)

func TestOtherComputersGetEncryption(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(l.Addr().String())
	l.Close()
	store := state.Store{Home: t.TempDir()}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { done <- Run(ctx, store, "0.0.0.0:"+port, log.New(io.Discard, "", 0)) }()

	var pem []byte
	for range 100 {
		if pem, err = os.ReadFile(filepath.Join(store.Path("tls"), AuthorityFile)); err == nil && len(pem) > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	trusted := x509.NewCertPool()
	if !trusted.AppendCertsFromPEM(pem) {
		t.Fatal("no authority file")
	}
	client := http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: trusted}}}
	resp, err := client.Get("https://127.0.0.1:" + port + "/health")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("%v %v", resp, err)
	}
	resp.Body.Close()
	if resp, err := http.Get("http://127.0.0.1:" + port + "/health"); err == nil && resp.StatusCode == 200 {
		t.Error("it also answers without encryption")
	}
	cancel()
	if err := <-done; err != nil {
		t.Error(err)
	}
}

func TestCertificateIsKeptAndAuthorityStays(t *testing.T) {
	dir := t.TempDir()
	cert, key, err := Certificate(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	first, _ := os.ReadFile(cert)
	authority, _ := os.ReadFile(filepath.Join(dir, AuthorityFile))
	Certificate(dir, nil)
	if again, _ := os.ReadFile(cert); string(again) != string(first) {
		t.Error("a good certificate was replaced")
	}
	os.Remove(key)
	Certificate(dir, nil)
	if again, _ := os.ReadFile(cert); string(again) == string(first) {
		t.Error("the certificate was not made again")
	}
	if again, _ := os.ReadFile(filepath.Join(dir, AuthorityFile)); string(again) != string(authority) {
		t.Error("the authority changed, so every computer would have to trust it again")
	}
}

func TestIsLocal(t *testing.T) {
	for listen, want := range map[string]bool{"127.0.0.1:1": true, "[::1]:1": true, "localhost:1": true, "0.0.0.0:1": false, "192.168.1.5:1": false, ":1": false, "bad": false} {
		if IsLocal(listen) != want {
			t.Errorf("%s: %v", listen, !want)
		}
	}
}
