// Package gateway is the one address that apps use, whichever engine is behind it.
package gateway

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"dollhouse/engine/internal/llama"
	"dollhouse/engine/internal/state"
)

const largestRequest = 64 << 20

// Only these are passed on. An engine's own controls (load, unload, settings)
// are not reachable, because a key is for chatting and not for administration.
var passed = map[string]bool{
	"/v1/chat/completions":      true,
	"/v1/responses":             true,
	"/v1/messages":              true,
	"/v1/messages/count_tokens": true,
}

type Gateway struct {
	Store state.Store
	Log   *log.Logger
	proxy *httputil.ReverseProxy
}

type targetKey struct{}

func New(store state.Store, logger *log.Logger) *Gateway {
	g := &Gateway{Store: store, Log: logger}
	g.proxy = &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			s := r.In.Context().Value(targetKey{}).(*state.Serving)
			u, _ := url.Parse(s.Endpoint.URL) // checked before the request gets here
			r.SetURL(u)
			for _, h := range []string{"Authorization", "X-Api-Key", "Cookie", "Origin", "Referer"} {
				r.Out.Header.Del(h)
			}
			r.Out.Header.Set("Authorization", "Bearer "+s.Endpoint.Key)
		},
		// No proxy: the engine is on this computer, and only a socket of this
		// account gets the engine key and the prompts, never one that took
		// the engine's port first.
		Transport:     &http.Transport{DialContext: llama.DialEngine, MaxIdleConnsPerHost: 16, IdleConnTimeout: time.Minute},
		FlushInterval: -1, // words appear as they are written
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if r.Context().Err() == nil {
				fail(w, http.StatusServiceUnavailable, "The AI engine is not answering. The administrator can check it with: engine status")
			}
		},
		ErrorLog: log.New(io.Discard, "", 0),
	}
	return g
}

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/health" && r.Method == http.MethodGet {
		reply(w, http.StatusOK, map[string]string{"status": "ok"})
		return
	}
	who, ok := g.Store.Owner(secret(r))
	if !ok {
		w.Header().Set("WWW-Authenticate", "Bearer")
		fail(w, http.StatusUnauthorized, "This key is missing or not valid.")
		return
	}
	rec := &recorder{ResponseWriter: w, status: http.StatusOK}
	begin := time.Now()
	// Who used how much, never what was written.
	defer func() {
		g.Log.Printf("%q %s %s %d %.1fs", who, r.Method, r.URL.Path, rec.status, time.Since(begin).Seconds())
	}()
	g.serve(rec, r)
}

func (g *Gateway) serve(w http.ResponseWriter, r *http.Request) {
	models := r.URL.Path == "/v1/models" || strings.HasPrefix(r.URL.Path, "/v1/models/")
	switch {
	case models && r.Method == http.MethodGet:
	case passed[r.URL.Path] && r.Method == http.MethodPost:
	case models || passed[r.URL.Path]:
		fail(w, http.StatusMethodNotAllowed, "This address does not take "+r.Method+" requests.")
		return
	default:
		fail(w, http.StatusNotFound, "This address does not exist here.")
		return
	}
	st, err := g.Store.Load()
	if err != nil {
		g.Log.Printf("state: %v", err)
		fail(w, http.StatusInternalServerError, "The server's settings could not be read.")
		return
	}
	s := st.Serving
	if s == nil {
		w.Header().Set("Retry-After", "30")
		fail(w, http.StatusServiceUnavailable, "No AI model is loaded right now. It may be starting or changing; try again soon.")
		return
	}
	if models {
		model := map[string]any{"id": s.Model, "object": "model", "owned_by": "local", "context_length": s.Context, "images": s.Images}
		if r.URL.Path == "/v1/models" {
			reply(w, http.StatusOK, map[string]any{"object": "list", "data": []any{model}})
		} else {
			reply(w, http.StatusOK, model) // any name means the model in use
		}
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, largestRequest))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			fail(w, http.StatusRequestEntityTooLarge, "The request is larger than 64 MB.")
		} else {
			fail(w, http.StatusBadRequest, "The request did not arrive completely.")
		}
		return
	}
	// Apps ask for all kinds of model names; each one gets the model in use.
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil || fields == nil {
		fail(w, http.StatusBadRequest, "The request is not a JSON object.")
		return
	}
	fields["model"], _ = json.Marshal(s.Model)
	body, _ = json.Marshal(fields)
	r = r.WithContext(context.WithValue(r.Context(), targetKey{}, s))
	r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
	r.Header.Del("Content-Encoding")
	r.URL.RawQuery = ""
	g.proxy.ServeHTTP(w, r)
}

func secret(r *http.Request) string {
	if k := r.Header.Get("X-Api-Key"); k != "" { // how Anthropic-style apps send it
		return k
	}
	kind, k, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if !strings.EqualFold(kind, "bearer") {
		return ""
	}
	return strings.TrimSpace(k)
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, text string) {
	reply(w, status, map[string]any{"error": map[string]any{"message": text, "type": "server_error", "code": status}})
}

type recorder struct {
	http.ResponseWriter
	status int
}

func (r *recorder) WriteHeader(s int) {
	r.status = s
	r.ResponseWriter.WriteHeader(s)
}

func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// Run serves until ctx ends. Other computers are only served with encryption.
func Run(ctx context.Context, store state.Store, listen string, logger *log.Logger) error {
	l, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: New(store, logger), ReadHeaderTimeout: 15 * time.Second, IdleTimeout: 2 * time.Minute, ErrorLog: log.New(io.Discard, "", 0)}
	done := make(chan error, 1)
	if IsLocal(listen) {
		go func() { done <- srv.Serve(l) }()
	} else {
		certs := &certificates{dir: store.Path("tls"), replaced: func(why string) {
			logger.Printf("made a new authority because the old one %s; other computers must trust %s again", why, AuthorityFile)
		}}
		if _, err := certs.get(nil); err != nil {
			l.Close()
			return err
		}
		srv.TLSConfig = &tls.Config{GetCertificate: certs.get, MinVersion: tls.VersionTLS12}
		go func() { done <- srv.ServeTLS(l, "", "") }()
	}
	logger.Printf("listening on %s", l.Addr())
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(stop)
	}
}

// IsLocal says whether an address is only reachable from this computer.
func IsLocal(listen string) bool {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && ip.IsLoopback()
}
