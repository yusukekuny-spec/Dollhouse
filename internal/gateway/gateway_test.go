package gateway

import (
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"dollhouse/engine/internal/adapter"
	"dollhouse/engine/internal/state"
)

// The shared address sends the engine key and the prompts only to an engine
// of this account, never to another account that took the engine's port.
func TestGatewayReachesOnlyThisAccountsEngine(t *testing.T) {
	store := state.Store{Home: t.TempDir()}
	key, err := store.AddKey("app")
	if err != nil {
		t.Fatal(err)
	}
	var heard string
	own := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		heard = r.Header.Get("Authorization")
		io.WriteString(w, `{"choices":[]}`)
	}))
	defer own.Close()
	g := New(store, log.New(io.Discard, "", 0))
	ask := func(engine string) int {
		if err := store.Save(state.State{Schema: 1, Serving: &state.Serving{Endpoint: adapter.Endpoint{URL: engine, Key: "engine-key"}, Model: "m"}}); err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"x"}`))
		r.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		return w.Code
	}
	if got := ask(own.URL); got != http.StatusOK || heard != "Bearer engine-key" {
		t.Errorf("an engine of this account: %d, it heard %q", got, heard)
	}
	if got := ask(otherAccountsServer(t)); got != http.StatusServiceUnavailable {
		t.Errorf("another account's engine was used: %d", got)
	}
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
