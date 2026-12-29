package saya

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"dollhouse/engine/internal/basalt"
	"dollhouse/engine/internal/library"
	"dollhouse/engine/internal/llama"
	"dollhouse/engine/internal/machine"
)

//go:embed ui
var uiFiles embed.FS

const largestRequest = 64 << 20

// Snapshot is everything the GUI shows.
type Snapshot struct {
	Version string `json:"version"`
	Address string `json:"address"`
	Folder  string `json:"folder"`
	Ready   bool   `json:"ready"`
	// Beginning is true while the first model is being set up.
	Beginning bool          `json:"beginning"`
	Builds    []buildView   `json:"builds"`
	Computer  computerView  `json:"computer"`
	Models    []modelView   `json:"models"`
	Catalog   []catalogView `json:"catalog"`
	Modules   []moduleView  `json:"modules"`
	Leases    []lease       `json:"leases"`
	Settings  Settings      `json:"settings"`
	Jobs      []Job         `json:"jobs"`
	Tuning    *tuningView   `json:"tuning"`
	Events    []Event       `json:"events"`
	Warnings  []string      `json:"warnings"`
}

type buildView struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Size      uint64 `json:"size"`
	Installed bool   `json:"installed"`
	Main      bool   `json:"main"`     // Basalt or Caldera
	Compiles  bool   `json:"compiles"` // built on this computer, which takes long
	Why       string `json:"why,omitempty"`
}

type cardView struct {
	Name    string `json:"name"`
	Total   int    `json:"total"` // MiB
	Free    int    `json:"free"`
	Problem string `json:"problem,omitempty"`
	Models  int    `json:"models"` // taken by models
	Leased  int    `json:"leased"` // promised to modules
	Place   int    `json:"place"`  // the "card" of a lease, -1 when Saya does not use it
}

type computerView struct {
	Processor string     `json:"processor"`
	Cores     int        `json:"cores"`
	Memory    int        `json:"memory"` // MiB
	Available int        `json:"available"`
	Models    int        `json:"models"`
	Leased    int        `json:"leased"`
	DiskFree  uint64     `json:"disk_free"`
	Cards     []cardView `json:"cards"`
}

type modelView struct {
	library.Model
	Kind     string        `json:"kind"`   // "gguf", "pack" or "program"
	Engine   string        `json:"engine"` // what runs it now, or would
	Server   *Server       `json:"server,omitempty"`
	State    string        `json:"state"` // "", "loading", "ready", "leaving"
	Busy     int           `json:"busy"`
	Waiting  int           `json:"waiting"`
	Squeezed bool          `json:"squeezed"`
	OnCards  int           `json:"on_cards"`
	Host     int           `json:"host"`
	Speed    llama.Speed   `json:"speed"`
	Recipe   *llama.Recipe `json:"recipe,omitempty"`
	Tuned    *Record       `json:"tuned,omitempty"`
}

type catalogView struct {
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	Maker    string     `json:"maker"`
	Licence  string     `json:"licence"`
	About    string     `json:"about"`
	Offer    Offer      `json:"offer"`
	Variants []sizeView `json:"variants"`
}

type sizeView struct {
	Name     string `json:"name"`
	Engine   string `json:"engine"`
	Download uint64 `json:"download"`
	Have     string `json:"have,omitempty"` // id of the model when it is here
	Fit      string `json:"fit"`            // "good", "slow" or "none"
	Why      string `json:"why"`
}

type moduleView struct {
	Module
	Link   link `json:"link"`
	HasKey bool `json:"has_key"`
}

type tuningView struct {
	Model   string    `json:"model"`
	Name    string    `json:"name"`
	Auto    bool      `json:"auto"`
	Step    string    `json:"step"`
	Trials  []Trial   `json:"trials"`
	Planned int       `json:"planned"`
	Started time.Time `json:"started"`
}

// Version of Saya.
const Version = "0.4.0"

var catalog = library.Catalog()

// Snapshot collects what the GUI shows.
func (e *Engine) Snapshot() Snapshot {
	suitable := e.suitable()
	e.mu.Lock()
	defer e.mu.Unlock()
	s := Snapshot{Version: Version, Address: e.Address, Folder: string(e.Home), Beginning: e.state.Unfinished != "", Settings: e.state.Settings,
		Models: []modelView{}, Modules: []moduleView{}, Leases: []lease{}, Jobs: []Job{}, Builds: []buildView{}, Catalog: []catalogView{},
		Events: append([]Event{}, e.events...), Warnings: append([]string{}, e.computer.Warnings...)}
	choice := basalt.Choose(e.computer)
	if choice.Engine != "" {
		in := e.Packs.Installed(choice.Engine)
		s.Ready = in
		s.Builds = append(s.Builds, buildView{choice.Engine, basalt.Name(choice.Engine), basalt.Size(choice.Engine, e.computer, choice.Card), in, true, choice.Engine == basalt.Caldera && !e.carries, e.packFault})
	} else {
		s.Builds = append(s.Builds, buildView{Name: "Basalt or Caldera", Main: true, Why: choice.Why})
	}
	for _, id := range suitable {
		b, _ := llama.BuildByID(id)
		in := e.Runtime.Installed(id)
		s.Ready = s.Ready || in
		s.Builds = append(s.Builds, buildView{ID: id, Name: "llama.cpp (" + b.Name + ")", Size: b.Size(), Installed: in})
	}
	c := e.computer
	s.Computer = computerView{Processor: c.CPU.Model, Cores: c.CPU.Cores, Memory: int(c.Memory.Usable() >> 20), Available: int(c.Memory.Available >> 20), DiskFree: c.Disk.Free, Cards: []cardView{}}
	var card uint64
	for _, k := range c.Cards {
		v := cardView{Name: k.Name, Total: int(k.Memory >> 20), Free: int(k.Free >> 20), Problem: k.Problem, Place: -1}
		if k.Problem == "" && !k.Integrated {
			card += k.Memory
		}
		s.Computer.Cards = append(s.Computer.Cards, v)
	}
	usable := []*cardView{} // in the order llama.cpp counts them
	for i := range s.Computer.Cards {
		if c.Cards[i].Problem == "" && (!c.Cards[i].Integrated || card == 0) {
			s.Computer.Cards[i].Place = len(usable)
			usable = append(usable, &s.Computer.Cards[i])
		}
	}
	for i := range e.devices {
		if i < len(usable) {
			usable[i].Models = e.oursLocked(i)
		}
	}
	for _, l := range e.leases {
		s.Leases = append(s.Leases, *l)
		s.Computer.Leased += l.RAM
		if l.Card >= 0 && l.Card < len(usable) {
			usable[l.Card].Leased += l.VRAM
		}
	}
	add := func(m library.Model, server *Server) {
		v := modelView{Model: m, Kind: "gguf", Engine: "llama.cpp", Server: server}
		if m.Pack {
			v.Kind, v.Engine = "pack", basalt.Name(choice.Engine)
		}
		if m.Runner != "" {
			v.Kind, v.Engine = m.Runner, engineName(m.Runner)
		}
		if server != nil {
			v.Kind, v.Engine = "program", ""
		} else if rec, ok := e.state.Tuned[e.tuneKeyLocked(m)]; ok {
			v.Tuned = &rec
		}
		if r := e.running[m.ID]; r != nil {
			v.State, v.Busy, v.Squeezed, v.Host, v.Speed = r.state, r.busy, r.squeezed, r.host, r.speed
			for _, n := range r.cards {
				v.OnCards += n
			}
			if r.gate != nil {
				v.Waiting = r.gate.queue()
				v.Busy -= v.Waiting
			}
			if r.server == nil && r.state != "loading" {
				recipe := r.recipe
				v.Recipe, v.Engine = &recipe, engineName(recipe.Build)
			}
			s.Computer.Models += r.host
		}
		s.Models = append(s.Models, v)
	}
	for _, m := range e.models {
		add(m, nil)
	}
	for _, x := range e.state.Servers {
		add(library.Model{ID: x.ID, Name: x.Name}, &x)
	}
	context := e.contextLocked()
	for _, x := range catalog {
		v := catalogView{ID: x.ID, Name: x.Name, Maker: x.Maker, Licence: x.Licence, About: x.About, Offer: e.offerLocked(x), Variants: []sizeView{}}
		size := func(engine, repo string, z library.Variant, a library.Advice) {
			view := sizeView{Name: z.Name, Engine: engine, Download: a.Download, Fit: a.Fit, Why: a.Why}
			for _, m := range e.models {
				if m.Error == "" && strings.HasSuffix(m.Path, "/"+repo+"/"+z.Files[0].Path) {
					view.Have = m.ID
				}
			}
			v.Variants = append(v.Variants, view)
		}
		for _, z := range x.Packs {
			if z.RunsOn(choice.Engine, choice.Chip) {
				size(basalt.Name(choice.Engine), z.Repo, z, x.RatePack(z, e.roomLocked(choice.Card), context))
			}
		}
		if o, ok := e.strataOfferLocked(); ok && x.ID == strataFamily {
			z := sizeView{Name: o.Variant, Engine: "Strata", Download: o.Download, Fit: o.Fit, Why: o.Why}
			if e.state.Strata {
				z.Have = strataID
			}
			v.Variants = append(v.Variants, z)
		}
		for _, z := range x.Variants {
			size("llama.cpp", x.Repo, z, x.Rate(z, e.roomLocked(-1), context))
		}
		s.Catalog = append(s.Catalog, v)
	}
	for _, m := range e.state.Modules {
		v := moduleView{Module: m, HasKey: m.KeyHash != ""}
		v.KeyHash = ""
		if l := e.links[m.ID]; l != nil {
			v.Link = *l
		}
		s.Modules = append(s.Modules, v)
	}
	for _, j := range e.jobs {
		s.Jobs = append(s.Jobs, *j)
	}
	if t := e.tuning; t != nil {
		s.Tuning = &tuningView{t.model, t.name, t.auto, t.step, append([]Trial{}, t.trials...), t.planned, t.started}
	}
	return s
}

// --- answering

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

// fail uses the shape OpenAI-compatible programs expect.
func fail(w http.ResponseWriter, code int, text string) {
	reply(w, code, map[string]any{"error": map[string]any{"message": text, "type": "saya", "code": code}})
}

func done(w http.ResponseWriter, err error) {
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	reply(w, http.StatusOK, map[string]bool{"ok": true})
}

func read[T any](w http.ResponseWriter, r *http.Request) (T, bool) {
	var v T
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&v)
	if err != nil && !errors.Is(err, io.EOF) {
		fail(w, http.StatusBadRequest, "The request is not valid JSON.")
		return v, false
	}
	return v, true
}

func secret(r *http.Request) string {
	if k := r.Header.Get("X-Api-Key"); k != "" {
		return k
	}
	k, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return strings.TrimSpace(k)
}

// passed are the requests that go on to a model.
var passed = []string{"/v1/chat/completions", "/v1/completions", "/v1/responses", "/v1/messages", "/v1/messages/count_tokens",
	"/v1/embeddings", "/v1/rerank", "/v1/images/generations", "/v1/audio/speech"}

// ForModules is the part modules may use. Every request needs a key.
func (e *Engine) ForModules() http.Handler {
	mux := http.NewServeMux()
	with := func(f func(http.ResponseWriter, *http.Request, Module)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			m, ok := e.Owner(secret(r))
			if !ok {
				w.Header().Set("WWW-Authenticate", "Bearer")
				fail(w, http.StatusUnauthorized, "This key is missing or not valid. Make one in Saya, on the module's tab.")
				return
			}
			e.Hello(m.ID, "")
			f(w, r, m)
		}
	}
	for _, p := range passed {
		mux.HandleFunc("POST "+p, with(func(w http.ResponseWriter, r *http.Request, m Module) { e.pass(w, r, m) }))
	}
	mux.HandleFunc("GET /v1/models", with(func(w http.ResponseWriter, r *http.Request, m Module) {
		list := []map[string]any{}
		for _, x := range e.Snapshot().Models {
			if x.Error == "" {
				list = append(list, map[string]any{"id": x.ID, "object": "model", "owned_by": "saya", "context_length": x.Info.ContextMax, "loaded": x.State == "ready", "images": x.Images != ""})
			}
		}
		reply(w, http.StatusOK, map[string]any{"object": "list", "data": list})
	}))
	mux.HandleFunc("GET /saya/v1/status", with(func(w http.ResponseWriter, r *http.Request, m Module) {
		s := e.Snapshot()
		type model struct {
			ID    string      `json:"id"`
			State string      `json:"state"`
			Busy  int         `json:"busy"`
			Speed llama.Speed `json:"speed"`
		}
		type module struct {
			ID    string `json:"id"`
			Name  string `json:"name"`
			Role  string `json:"role"`
			State string `json:"state"`
		}
		models, modules := []model{}, []module{}
		for _, x := range s.Models {
			models = append(models, model{x.ID, x.State, x.Busy, x.Speed})
		}
		for _, x := range s.Modules {
			modules = append(modules, module{x.ID, x.Name, x.Role, x.Link.State})
		}
		reply(w, http.StatusOK, map[string]any{"you": m.ID, "tuning": s.Tuning != nil, "cards": s.Computer.Cards, "models": models, "modules": modules})
	}))
	mux.HandleFunc("POST /saya/v1/hello", with(func(w http.ResponseWriter, r *http.Request, m Module) {
		if b, ok := read[struct{ URL string }](w, r); ok {
			done(w, e.Hello(m.ID, b.URL))
		}
	}))
	mux.HandleFunc("POST /saya/v1/lease", with(func(w http.ResponseWriter, r *http.Request, m Module) {
		b, ok := read[struct {
			VRAM    int `json:"vram_mib"`
			RAM     int `json:"ram_mib"`
			Seconds int `json:"seconds"`
			Wait    int `json:"wait_seconds"`
		}](w, r)
		if !ok {
			return
		}
		if b.Seconds <= 0 {
			b.Seconds = 600
		}
		if b.Wait <= 0 {
			b.Wait = 120
		}
		ctx, cancel := context.WithTimeout(r.Context(), time.Duration(min(b.Wait, 3600))*time.Second)
		defer cancel()
		l, err := e.Lease(ctx, m.ID, b.VRAM, b.RAM, time.Duration(min(b.Seconds, 86400))*time.Second)
		if err != nil {
			w.Header().Set("Retry-After", "10")
			fail(w, http.StatusConflict, err.Error())
			return
		}
		reply(w, http.StatusOK, l)
	}))
	mux.HandleFunc("POST /saya/v1/lease/{id}/renew", with(func(w http.ResponseWriter, r *http.Request, m Module) {
		b, ok := read[struct{ Seconds int }](w, r)
		if !ok {
			return
		}
		if b.Seconds <= 0 {
			b.Seconds = 600
		}
		if !e.RenewLease(r.PathValue("id"), m.ID, time.Duration(min(b.Seconds, 86400))*time.Second) {
			fail(w, http.StatusNotFound, "This promise does not exist any more.")
			return
		}
		done(w, nil)
	}))
	mux.HandleFunc("DELETE /saya/v1/lease/{id}", with(func(w http.ResponseWriter, r *http.Request, m Module) {
		if !e.EndLease(r.PathValue("id"), m.ID) {
			fail(w, http.StatusNotFound, "This promise does not exist any more.")
			return
		}
		done(w, nil)
	}))
	directs := func(f func(http.ResponseWriter, *http.Request, Module)) http.HandlerFunc {
		return with(func(w http.ResponseWriter, r *http.Request, m Module) {
			if !m.Directs {
				fail(w, http.StatusForbidden, m.Name+" may not direct other modules. You can allow it on its tab in Saya.")
				return
			}
			f(w, r, m)
		})
	}
	mux.HandleFunc("POST /saya/v1/modules/{id}/connect", directs(func(w http.ResponseWriter, r *http.Request, m Module) {
		if err := e.Connect(r.Context(), r.PathValue("id")); err != nil {
			fail(w, http.StatusConflict, err.Error())
			return
		}
		done(w, nil)
	}))
	mux.HandleFunc("POST /saya/v1/modules/{id}/disconnect", directs(func(w http.ResponseWriter, r *http.Request, m Module) {
		e.Disconnect(r.PathValue("id"))
		done(w, nil)
	}))
	mux.HandleFunc("/saya/v1/modules/{id}/call/{path...}", directs(func(w http.ResponseWriter, r *http.Request, m Module) {
		base, err := e.moduleURL(r.PathValue("id"))
		if err != nil {
			fail(w, http.StatusConflict, err.Error())
			return
		}
		to, _ := url.Parse(base)
		p := &httputil.ReverseProxy{FlushInterval: -1, Transport: straight, Rewrite: func(q *httputil.ProxyRequest) {
			q.Out.URL.Scheme, q.Out.URL.Host, q.Out.Host = to.Scheme, to.Host, to.Host
			q.Out.URL.Path, q.Out.URL.RawPath = strings.TrimSuffix(to.Path, "/")+"/"+r.PathValue("path"), ""
			q.Out.Header.Del("Authorization")
			q.Out.Header.Del("X-Api-Key")
			q.Out.Header.Set("X-Saya-From", m.ID)
		}, ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			fail(w, http.StatusBadGateway, "The module did not answer.")
		}}
		p.ServeHTTP(w, r)
	}))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		fail(w, http.StatusNotFound, "This address does not exist here.")
	})
	return mux
}

var straight = &http.Transport{Proxy: nil, MaxIdleConnsPerHost: 16, IdleConnTimeout: time.Minute}

// pass sends a request to a model, loading it first if needed, in fair turns.
func (e *Engine) pass(w http.ResponseWriter, r *http.Request, m Module) {
	started := time.Now()
	wait, first := time.Duration(-1), time.Duration(-1)
	success := false
	defer func() { e.recordRequest(time.Since(started), wait, first, success) }()
	who := m.ID
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, largestRequest))
	if err != nil {
		fail(w, http.StatusRequestEntityTooLarge, "The request is too large.")
		return
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil || fields == nil {
		fail(w, http.StatusBadRequest, "The request is not valid JSON.")
		return
	}
	var name string
	json.Unmarshal(fields["model"], &name)
	id, err := e.Pick(name, m.Model)
	if err != nil {
		fail(w, http.StatusNotFound, err.Error())
		return
	}
	e.mu.Lock()
	l := e.linkLocked(who)
	l.Requests++
	l.Active++
	e.last = time.Now()
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		l.Active--
		l.Seen = time.Now()
		e.mu.Unlock()
	}()
	queued := time.Now()
	run, err := e.hold(r.Context(), id)
	wait = time.Since(queued)
	if err != nil {
		if r.Context().Err() == nil {
			w.Header().Set("Retry-After", "10")
			fail(w, http.StatusServiceUnavailable, err.Error())
		}
		return
	}
	defer e.release(run)
	if err := run.gate.enter(r.Context(), who); err != nil {
		wait = time.Since(queued)
		return // the module hung up while waiting
	}
	begin := time.Now()
	wait = begin.Sub(queued)
	defer func() { run.gate.leave(who, time.Since(begin).Seconds(), max(m.Priority, 1)) }()

	serves := run.serves // some engines refuse a name they do not know, such as "auto"
	if run.server != nil {
		serves = run.server.Model
	}
	if serves != "" {
		fields["model"], _ = json.Marshal(serves)
		body, _ = json.Marshal(fields)
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, run.url+r.URL.RequestURI(), bytes.NewReader(body))
	if err != nil {
		fail(w, http.StatusInternalServerError, "The request could not be passed on.")
		return
	}
	for _, h := range []string{"Content-Type", "Accept", "Anthropic-Version", "Anthropic-Beta"} {
		if v := r.Header.Get(h); v != "" {
			req.Header.Set(h, v)
		}
	}
	if run.key != "" {
		req.Header.Set("Authorization", "Bearer "+run.key)
	}
	resp, err := straight.RoundTrip(req)
	if err != nil {
		if r.Context().Err() == nil {
			fail(w, http.StatusBadGateway, "The model stopped while answering. Try again; it is loaded again if needed.")
		}
		return
	}
	defer resp.Body.Close()
	for _, h := range []string{"Content-Type", "Cache-Control"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.Header().Set("X-Saya-Model", id)
	w.WriteHeader(resp.StatusCode)
	stream := bytes.Equal(fields["stream"], []byte("true")) || strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream")
	var tail []byte
	buf := make([]byte, 32<<10)
	out := http.NewResponseController(w)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if stream && first < 0 {
				first = time.Since(started)
			}
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			out.Flush() // words appear as they are written
			tail = append(tail, buf[:n]...)
			if len(tail) > 8<<10 {
				tail = append([]byte{}, tail[len(tail)-(8<<10):]...)
			}
		}
		if rerr != nil {
			success = rerr == io.EOF && resp.StatusCode < 400
			break
		}
	}
	e.learn(run, l, tail)
}

var (
	writeSpeed = regexp.MustCompile(`"predicted_per_second":\s*([\d.]+)`)
	readSpeed  = regexp.MustCompile(`"prompt_per_second":\s*([\d.]+)`)
	wrote      = regexp.MustCompile(`"predicted_n":\s*(\d+)`)
)

// learn takes the speed out of the end of an answer. Nothing else is kept.
func (e *Engine) learn(r *running, l *link, tail []byte) {
	last := func(x *regexp.Regexp) float64 {
		all := x.FindAllSubmatch(tail, -1)
		if len(all) == 0 {
			return 0
		}
		v, _ := strconv.ParseFloat(string(all[len(all)-1][1]), 64)
		return v
	}
	n := int(last(wrote))
	e.mu.Lock()
	defer e.mu.Unlock()
	l.Tokens += n
	if n >= 8 {
		r.speed = llama.Speed{Read: last(readSpeed), Write: last(writeSpeed)}
	}
}

// --- the GUI

// ForUser is the GUI and its controls, for this computer only, plus everything modules may use.
func (e *Engine) ForUser(quit func()) http.Handler {
	mux := http.NewServeMux()
	modules := e.ForModules()
	mux.Handle("/v1/", modules)
	mux.Handle("/saya/", modules)
	files, _ := fs.Sub(uiFiles, "ui")
	page := http.FileServerFS(files)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-cache")
		page.ServeHTTP(w, r)
	})
	api := func(pattern string, f http.HandlerFunc) { mux.HandleFunc(pattern, guard(f)) }

	api("GET /api/state", func(w http.ResponseWriter, r *http.Request) { reply(w, http.StatusOK, e.Snapshot()) })
	api("GET /api/metrics", e.serveMetrics)
	api("GET /api/live", e.live)
	api("POST /api/begin", func(w http.ResponseWriter, r *http.Request) {
		if b, ok := read[struct{ Entry, Variant string }](w, r); ok {
			go e.Begin(b.Entry, b.Variant)
			done(w, nil)
		}
	})
	api("POST /api/get", func(w http.ResponseWriter, r *http.Request) {
		if b, ok := read[struct{ Entry, Variant string }](w, r); ok {
			go func() {
				if _, err := e.Get(b.Entry, b.Variant); err != nil && !errors.Is(err, context.Canceled) {
					e.note("problem", "The download did not finish: %v.", err)
				}
			}()
			done(w, nil)
		}
	})
	api("POST /api/jobs/{id}/cancel", func(w http.ResponseWriter, r *http.Request) { e.CancelJob(r.PathValue("id")); done(w, nil) })
	api("POST /api/folder", func(w http.ResponseWriter, r *http.Request) { // shows the models folder in the file manager
		err := os.MkdirAll(e.Home.Models(), 0o755)
		if err == nil {
			cmd := exec.Command("xdg-open", e.Home.Models())
			if err = cmd.Start(); err == nil {
				go cmd.Wait()
			}
		}
		done(w, err)
	})
	api("POST /api/rescan", func(w http.ResponseWriter, r *http.Request) { e.Rescan(); done(w, nil) })
	api("POST /api/models/{id}/load", func(w http.ResponseWriter, r *http.Request) { done(w, e.Load(r.PathValue("id"))) })
	api("POST /api/models/{id}/unload", func(w http.ResponseWriter, r *http.Request) { done(w, e.Unload(r.PathValue("id"))) })
	api("POST /api/models/{id}/tune", func(w http.ResponseWriter, r *http.Request) { done(w, e.Tune(r.PathValue("id"), false)) })
	api("POST /api/tuning/cancel", func(w http.ResponseWriter, r *http.Request) { e.CancelTuning(); done(w, nil) })
	api("POST /api/settings", func(w http.ResponseWriter, r *http.Request) {
		if b, ok := read[Settings](w, r); ok {
			done(w, e.SaveSettings(b))
		}
	})
	api("POST /api/servers", func(w http.ResponseWriter, r *http.Request) {
		if b, ok := read[Server](w, r); ok {
			done(w, e.SaveServer(b))
		}
	})
	api("DELETE /api/servers/{id}", func(w http.ResponseWriter, r *http.Request) { done(w, e.RemoveServer(r.PathValue("id"))) })
	api("POST /api/modules", func(w http.ResponseWriter, r *http.Request) {
		if b, ok := read[Module](w, r); ok {
			id, err := e.SaveModule(b)
			if err != nil {
				done(w, err)
				return
			}
			reply(w, http.StatusOK, map[string]string{"id": id})
		}
	})
	api("DELETE /api/modules/{id}", func(w http.ResponseWriter, r *http.Request) { done(w, e.RemoveModule(r.PathValue("id"))) })
	api("POST /api/modules/{id}/connect", func(w http.ResponseWriter, r *http.Request) { done(w, e.Connect(e.ctx, r.PathValue("id"))) })
	api("POST /api/modules/{id}/disconnect", func(w http.ResponseWriter, r *http.Request) { e.Disconnect(r.PathValue("id")); done(w, nil) })
	api("POST /api/modules/{id}/key", func(w http.ResponseWriter, r *http.Request) {
		key, err := e.NewKey(r.PathValue("id"))
		if err != nil {
			done(w, err)
			return
		}
		reply(w, http.StatusOK, map[string]string{"key": key})
	})
	api("POST /api/leases/{id}/end", func(w http.ResponseWriter, r *http.Request) { e.EndLease(r.PathValue("id"), ""); done(w, nil) })
	api("POST /api/chat", func(w http.ResponseWriter, r *http.Request) {
		r.URL.Path, r.URL.RawQuery = "/v1/chat/completions", ""
		e.pass(w, r, Module{Priority: 3})
	})
	api("POST /api/quit", func(w http.ResponseWriter, r *http.Request) { done(w, nil); go quit() })
	return mux
}

// guard keeps other web sites, which the user's browser also visits, from
// controlling Saya. They can neither use this address's name nor set the header.
func guard(f http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		if host != "127.0.0.1" && host != "localhost" && host != "::1" {
			fail(w, http.StatusForbidden, "The controls only work on this computer.")
			return
		}
		if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host {
			fail(w, http.StatusForbidden, "Another web site may not control Saya.")
			return
		}
		if r.Method != http.MethodGet && r.Header.Get("X-Saya") == "" {
			fail(w, http.StatusForbidden, "The X-Saya header is missing.")
			return
		}
		f(w, r)
	}
}

// live sends a new snapshot whenever something changes.
func (e *Engine) live(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	out := http.NewResponseController(w)
	var before []byte
	tick := time.NewTicker(400 * time.Millisecond)
	defer tick.Stop()
	quiet := 0
	for {
		b, _ := json.Marshal(e.Snapshot())
		if !bytes.Equal(b, before) {
			before, quiet = b, 0
			if _, err := w.Write(slices.Concat([]byte("data: "), b, []byte("\n\n"))); err != nil {
				return
			}
			out.Flush()
		} else if quiet++; quiet > 40 {
			quiet = 0
			io.WriteString(w, ": still here\n\n")
			out.Flush()
		}
		select {
		case <-tick.C:
		case <-r.Context().Done():
			return
		case <-e.ctx.Done():
			return
		}
	}
}

// Check describes the computer for the command line.
func (e *Engine) Check() (machine.Machine, []string) {
	s := e.suitable()
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.computer, s
}

// Icon is Saya's picture for the applications menu.
func Icon() []byte {
	b, _ := uiFiles.ReadFile("ui/icon.svg")
	return b
}
