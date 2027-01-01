package llama

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestEngineSocketRequiresMatchingOwnerAndPair(t *testing.T) {
	const row = "1: 0100007F:1234 0100007F:4567 01 0:0 0:0 0 1000 0 9876"
	for _, tc := range []struct {
		server, client, uid int
		found, denied       bool
	}{
		{0x1234, 0x4567, 1000, true, false},
		{0x1234, 0x4567, 1001, false, true},
		{0x4567, 0x1234, 1000, false, false},
		{0x1234, 0x4568, 1000, false, false},
	} {
		found, err := checkEngineRow(strings.NewReader(row), "0100007F", tc.server, tc.client, tc.uid)
		if found != tc.found || (err != nil) != tc.denied {
			t.Errorf("%+v: got %v, %v", tc, found, err)
		}
	}
}

func TestDialEngineAcceptsLocalServer(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, _ := listener.Accept()
		accepted <- conn
	}()
	defer func() {
		listener.Close()
		if conn := <-accepted; conn != nil {
			conn.Close()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := DialEngine(ctx, "tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
}

// otherAccountsServer starts a small server on 127.0.0.1 that runs as
// another account and says it is Strata, as a squatter on an engine's port
// would. It needs root.
func otherAccountsServer(t *testing.T) string {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("starting a program as another account needs root")
	}
	for _, tool := range []string{"setpriv", "python3"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not installed")
		}
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	_, port, _ := net.SplitHostPort(addr)
	cmd := exec.Command("setpriv", "--reuid=65534", "--regid=65534", "--clear-groups", "python3", "-I", "-c", `import http.server, sys
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        b = b'{"service":"strata","loaded":true}'
        self.send_response(200)
        self.send_header("Content-Length", str(len(b)))
        self.end_headers()
        self.wfile.write(b)
    do_POST = do_GET
    def log_message(self, *a):
        pass
http.server.HTTPServer(("127.0.0.1", int(sys.argv[1])), H).serve_forever()`, port)
	cmd.Dir = "/"
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if c, err := net.Dial("tcp4", addr); err == nil {
			c.Close()
			return "http://" + addr
		}
		if time.Now().After(end) {
			t.Fatal("the other account's server did not start")
		}
	}
}

// LocalClient, which the engine command and the Strata status use, reaches
// an engine of this account and refuses one that another account runs.
func TestLocalClientRefusesAnotherAccountsEngine(t *testing.T) {
	own := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") }))
	defer own.Close()
	if resp, err := LocalClient.Get(own.URL); err != nil {
		t.Errorf("an engine of this account: %v", err)
	} else {
		resp.Body.Close()
	}
	if resp, err := LocalClient.Get(otherAccountsServer(t) + "/health"); err == nil {
		resp.Body.Close()
		t.Error("another account's engine was reached")
	} else if !strings.Contains(err.Error(), "another account") {
		t.Errorf("refused for the wrong reason: %v", err)
	}
}
