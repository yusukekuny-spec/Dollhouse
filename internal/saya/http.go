package saya

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"dollhouse/engine/internal/basalt"
	"dollhouse/engine/internal/benchmark"
	"dollhouse/engine/internal/library"
	"dollhouse/engine/internal/llama"
	"dollhouse/engine/internal/machine"
)

//go:embed ui
var uiFiles embed.FS

const largestRequest = 64 << 20

// longestLease is in seconds. A module that needs memory longer renews it, so
// memory comes back by itself when a module stops without saying so.
const longestLease = 15 * 60

// Snapshot is everything the GUI shows.
type Snapshot struct {
	Version string `json:"version"`
	Address string `json:"address"`
	Folder  string `json:"folder"`
	Ready   bool   `json:"ready"`
	// OldCopy is true while an earlier, downloaded Saya is still in the menu.
	OldCopy bool `json:"old_copy,omitempty"`
	// Beginning is true while the first model is being set up.
	Beginning bool          `json:"beginning"`
	Builds    []buildView   `json:"builds"`
	Computer  computerView  `json:"computer"`
	Models    []modelView   `json:"models"`
	Catalog   []catalogView `json:"catalog"`
	Modules   []moduleView  `json:"modules"`
	Leases    []lease       `json:"leases"`
	Settings  Settings      `json:"settings"`
	Energy    energyView    `json:"energy"`
	// Warm is the last predictive load try: what was loaded ahead of a
	// request, and how it went; see predict.go. Nil until one was tried.
	Warm     *warmNote   `json:"warm,omitempty"`
	Jobs     []Job       `json:"jobs"`
	Tuning   *tuningView `json:"tuning"`
	Events   []Event     `json:"events"`
	Warnings []string    `json:"warnings"`
	// Engines are the engines that are set up, with their versions.
	Engines []engineView `json:"engines"`
	// Pending is a large second download that waits for the user's yes.
	Pending *Pending `json:"pending,omitempty"`
	// Unfit is what failed on this computer and is not tried again until the
	// user asks with POST /api/unfit/clear.
	Unfit []unfitView `json:"unfit"`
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

	// Fix is what the user can do about the problem: "groups", "amdgpu" or "nvidia".
	Fix        string `json:"fix,omitempty"`
	Integrated bool   `json:"integrated,omitempty"` // built into the processor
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
	Pin string `json:"pin,omitempty"`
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
	MoE      *moeView      `json:"moe,omitempty"` // only for a model with experts
}

// moeView is what Saya can honestly say about a model with experts. The
// pinned engines do not report which expert answered which word, so expert
// frequency is not tracked and not claimed, and no engine is forked for it;
// what is here is the model's own shape and where its memory sits right now.
// The tuning step "keeping busy experts on the card" is what CacheFit reports.
type moeView struct {
	Experts   int  `json:"experts"`    // how many experts the model has
	ExpertMiB int  `json:"expert_mib"` // what the experts weigh, in MiB
	CacheFit  bool `json:"cache_fit"`  // the loaded or tuned settings keep busy experts on the card
	HostMiB   int  `json:"host_mib"`   // what lives in system memory now, when loaded
	CardMiB   int  `json:"card_mib"`   // what lives on the cards now, when loaded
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
	Update  bool      `json:"update"` // it tests a new engine version
	Step    string    `json:"step"`
	Trials  []Trial   `json:"trials"`
	Planned int       `json:"planned"`
	Started time.Time `json:"started"`
}

// Version of Saya.
const Version = "0.11.1"

var catalog = library.Catalog()

// Snapshot collects what the GUI shows.
func (e *Engine) Snapshot() Snapshot {
	suitable := e.suitable()
	e.mu.Lock()
	defer e.mu.Unlock()
	s := Snapshot{Version: Version, Address: e.Address, Folder: string(e.Home), Beginning: e.state.Unfinished != "", Settings: e.state.Settings,
		Energy: e.energyViewLocked(), Warm: e.warm, OldCopy: e.oldCopy != nil && !e.state.KeepOldCopy,
		Models: []modelView{}, Modules: []moduleView{}, Leases: []lease{}, Jobs: []Job{}, Builds: []buildView{}, Catalog: []catalogView{},
		Events: append([]Event{}, e.events...), Warnings: append([]string{}, e.computer.Warnings...), Unfit: e.unfitViewsLocked(), Engines: e.engineViewsLocked(), Pending: e.state.Pending}
	choice := basalt.Choose(e.computer)
	if choice.Engine != "" {
		in := e.Packs.Installed(choice.Engine, choice.Chip)
		s.Ready = in
		s.Builds = append(s.Builds, buildView{choice.Engine, basalt.Name(choice.Engine), e.Packs.Size(choice.Engine, e.computer, choice.Card), in, true, choice.Engine == basalt.Caldera && !e.carries, e.packFaultLocked()})
	} else {
		s.Builds = append(s.Builds, buildView{Name: "Basalt or Caldera", Main: true, Why: choice.Why})
	}
	for _, id := range suitable {
		b, _ := e.Runtime.BuildByID(id)
		in := e.Runtime.Installed(id)
		s.Ready = s.Ready || in
		s.Builds = append(s.Builds, buildView{ID: id, Name: "llama.cpp (" + b.Name + ")", Size: b.Size(), Installed: in})
	}
	c := e.computer
	s.Computer = computerView{Processor: c.CPU.Model, Cores: c.CPU.Cores, Memory: int(c.Memory.Usable() >> 20), Available: int(c.Memory.Available >> 20), DiskFree: c.Disk.Free, Cards: []cardView{}}
	var card uint64
	for _, k := range c.Cards {
		v := cardView{Name: k.Name, Total: int(k.Memory >> 20), Free: int(k.Free >> 20), Problem: k.Problem, Fix: cardFix(k), Integrated: k.Integrated, Place: -1}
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
		x := *l
		x.Card = e.leaseCardLocked(l) // where its card is in the list now
		s.Leases = append(s.Leases, x)
		s.Computer.Leased += l.RAM
		if x.Card >= 0 && x.Card < len(usable) {
			usable[x.Card].Leased += l.VRAM
		}
	}
	add := func(m library.Model, server *Server) {
		v := modelView{Pin: e.state.Pins[m.ID], Model: m, Kind: "gguf", Engine: "llama.cpp", Server: server}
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
		if m.Info.Experts > 0 {
			v.MoE = &moeView{Experts: m.Info.Experts, ExpertMiB: int(m.Info.ExpertBytes >> 20)}
			if r := e.running[m.ID]; r != nil {
				v.MoE.CacheFit, v.MoE.HostMiB = r.recipe.MoECache, r.host
				for _, n := range r.cards {
					v.MoE.CardMiB += n
				}
			} else if rec, ok := e.state.Tuned[e.tuneKeyLocked(m)]; ok {
				v.MoE.CacheFit = rec.Best.MoECache
			}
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
		s.Tuning = &tuningView{t.model, t.name, t.auto, t.update, t.step, append([]Trial{}, t.trials...), t.planned, t.started}
	}
	return s
}

// --- answering

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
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

// ForModules is the part modules on other computers may use, on the network
// port. Every request needs a key.
func (e *Engine) ForModules() http.Handler { return e.forModules(true) }

// callerIP is the address a request came from, or nil on this computer's own port.
func callerIP(r *http.Request, network bool) net.IP {
	if !network {
		return nil
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if ip := net.ParseIP(host); ip != nil {
		return ip
	}
	return net.IP{} // equal to no address a module can give
}

func (e *Engine) forModules(network bool) http.Handler {
	mux := http.NewServeMux()
	with := func(f func(http.ResponseWriter, *http.Request, Module)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			m, ok := e.Owner(secret(r))
			if !ok {
				w.Header().Set("WWW-Authenticate", "Bearer")
				fail(w, http.StatusUnauthorized, "This key is missing or not valid. Make one in Saya, on the module's tab.")
				return
			}
			e.hello(m.ID, "", callerIP(r, network))
			f(w, r, m)
		}
	}
	for _, p := range passed {
		mux.HandleFunc("POST "+p, with(func(w http.ResponseWriter, r *http.Request, m Module) {
			// Before the body is read, so that the limit also bounds the memory bodies take.
			if !e.takeSlot(m.ID) {
				w.Header().Set("Retry-After", "1")
				fail(w, http.StatusTooManyRequests, "This module has too many requests under way. Wait for one to finish, then try again.")
				return
			}
			defer e.giveSlot(m.ID)
			e.pass(w, r, m)
		}))
	}
	for _, route := range []string{"GET /saya/v1/capabilities", "POST /saya/v1/messages", "GET /saya/v1/messages", "DELETE /saya/v1/messages/{id}"} {
		mux.HandleFunc(route, with(e.exchange))
	}
	mux.HandleFunc("POST /saya/v1/tasks", with(e.taskAPI))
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
			// Another module's name and role are the user's business, not
			// this key's: only its id and whether it is there are shown.
			if x.ID == m.ID {
				modules = append(modules, module{x.ID, x.Name, x.Role, x.Link.State})
			} else {
				modules = append(modules, module{ID: x.ID, State: x.Link.State})
			}
		}
		reply(w, http.StatusOK, map[string]any{"you": m.ID, "tuning": s.Tuning != nil, "cards": s.Computer.Cards, "models": models, "modules": modules})
	}))
	mux.HandleFunc("POST /saya/v1/hello", with(func(w http.ResponseWriter, r *http.Request, m Module) {
		if b, ok := read[struct{ URL string }](w, r); ok {
			done(w, e.hello(m.ID, b.URL, callerIP(r, network)))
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
		ctx, cancel := context.WithTimeout(r.Context(), time.Duration(min(b.Wait, longestLeaseWait))*time.Second)
		defer cancel()
		l, err := e.ModuleLease(ctx, m.ID, b.VRAM, b.RAM, time.Duration(min(b.Seconds, longestLease))*time.Second)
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
		if err := e.RenewLease(r.PathValue("id"), m.ID, time.Duration(min(b.Seconds, longestLease))*time.Second); errors.Is(err, errNoLease) {
			fail(w, http.StatusNotFound, err.Error())
		} else {
			done(w, err)
		}
	}))
	mux.HandleFunc("DELETE /saya/v1/lease/{id}", with(func(w http.ResponseWriter, r *http.Request, m Module) {
		if !e.EndLease(r.PathValue("id"), m.ID) {
			fail(w, http.StatusNotFound, "This promise does not exist any more.")
			return
		}
		done(w, nil)
	}))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		fail(w, http.StatusNotFound, "This address does not exist here.")
	})
	return mux
}

var managedEngine = &http.Transport{DialContext: llama.DialEngine, MaxIdleConnsPerHost: 16, IdleConnTimeout: time.Minute}

// Never share an idle connection between a configured external server and a
// managed process, even when their URLs happen to match.
func engineTransport(run *running) *http.Transport {
	if run.server == nil {
		return managedEngine
	}
	return straight
}

// Other AI programs listen on 127.0.0.1 too, so they get the same check that
// the port belongs to this account, in a pool of their own.
var straight = &http.Transport{Proxy: nil, DialContext: llama.DialEngine, MaxIdleConnsPerHost: 16, IdleConnTimeout: time.Minute}

// pass sends a request to a model, loading it first if needed, in fair turns.
func (e *Engine) pass(w http.ResponseWriter, r *http.Request, m Module) {
	// What the request metrics count: how long the whole request took, how
	// long it waited for its turn, and when a streamed answer first had a
	// byte to show. A phase a request never reached stays negative and is
	// not counted. See metrics.go.
	started := time.Now()
	wait, first := time.Duration(-1), time.Duration(-1)
	success := false
	defer func() { e.recordRequest(time.Since(started), wait, first, success) }()
	who := m.ID
	// Read once and looked at in place, never copied whole; see inflight.go.
	body, held, ok := e.readBody(w, r, who)
	if !ok {
		return
	}
	defer e.giveBytes(who, held)
	fields, models := topFields(body)
	if fields == nil {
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
	class := classifyWorkload(fields) // what kind of request this is; see spec.go
	stable := stablePrefix(fields)    // the part that stays the same; see prefix.go
	e.mu.Lock()
	l := e.linkLocked(who)
	l.Requests++
	l.Active++
	l.lastModel = id // what to warm ahead when the computer goes quiet; see predict.go
	e.last = time.Now()
	if who != "" {
		e.asked = e.last
	}
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		l.Active--
		l.Seen = time.Now()
		e.mu.Unlock()
	}()
	if why := e.turnAway(); why != "" {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		fail(w, http.StatusServiceUnavailable, why)
		return
	}
	queued := time.Now()
	run, err := e.holdClass(r.Context(), id, class)
	wait = time.Since(queued)
	if err != nil {
		if r.Context().Err() == nil {
			w.Header().Set("Retry-After", "10")
			fail(w, http.StatusServiceUnavailable, err.Error())
		}
		return
	}
	defer e.release(run)
	err = run.gate.enter(r.Context(), who)
	wait = time.Since(queued)
	if err != nil {
		return // the module hung up while waiting
	}
	// The beginning is counted only for a request that truly reaches the
	// engine: one turned away or hung up never had it read.
	e.notePrefix(who, id, stable)
	begin := time.Now()
	defer func() { run.gate.leave(who, time.Since(begin).Seconds(), max(m.Priority, 1)) }()

	serves := run.serves // some engines refuse a name they do not know, such as "auto"
	if run.server != nil {
		serves = run.server.Model
	}
	if serves != "" {
		body = withModel(body, models, serves)
		fields, _ = splitObject(body)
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
	resp, err := engineTransport(run).RoundTrip(req)
	if err != nil {
		select {
		case <-run.done: // its program has ended: the next request loads it again
			e.ended(run)
		default:
		}
		if r.Context().Err() == nil {
			fail(w, http.StatusBadGateway, "The model stopped while answering. Try again; it is loaded again if needed.")
		}
		return
	}
	// A request that asked for a settled shape is answered in full and checked
	// before it goes on; see structured.go. Only the chat endpoint answers in
	// the choices[0].message shape passShape reads, so the check is the chat
	// endpoint's alone; the other endpoints keep their own answer forms.
	// Everything else, and every streamed answer, passes through word by word.
	if r.URL.Path == "/v1/chat/completions" && shapeWatched(fields) {
		// The shape path answers in full and writes the checked answer in one
		// go: it is not a stream, so no first-byte time is claimed for it.
		success = e.passShape(w, r, run, l, id, fields, resp)
		return
	}
	defer resp.Body.Close()
	for _, h := range []string{"Content-Type", "Cache-Control"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.Header().Set("X-Saya-Model", id)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(resp.StatusCode)
	// A streamed answer is one whose first byte is worth counting: the caller
	// asked for a stream, or the engine answered in one. A whole answer at
	// once has no first byte to speak of before the rest.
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
			// The answer finished well when the body ended cleanly and the
			// engine did not refuse; a read that broke mid-answer did not.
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
	// Guessing ahead, counted when the engine says how its guesses did.
	// Different engines spell the counters differently; the loose forms
	// catch them all. Nothing is learned when an engine says nothing.
	drafted  = regexp.MustCompile(`"(?:n_)?draft(?:ed)?":\s*(\d+)`)
	accepted = regexp.MustCompile(`"(?:n_)?accept(?:ed)?":\s*(\d+)`)
)

// lastCount says what the engine reported last, and whether it reported it
// at all: a counter the engine did not name is not a counter that read zero.
func lastCount(x *regexp.Regexp, b []byte) (float64, bool) {
	all := x.FindAllSubmatch(b, -1)
	if len(all) == 0 {
		return 0, false
	}
	v, _ := strconv.ParseFloat(string(all[len(all)-1][1]), 64)
	return v, true
}

// wroteTokensIn says how many tokens one whole answer wrote, when the engine
// said. An answer that is dropped without being delivered — the first of a
// shape miss that the asking again fixed, or the asking again that missed
// too — still wrote, and the cards still drew for it, so the energy view
// counts it. See energy.go.
func wroteTokensIn(b []byte) int64 {
	n, _ := lastCount(wrote, b)
	return int64(n)
}

// learn takes the speed out of the end of an answer. Nothing else is kept.
func (e *Engine) learn(r *running, l *link, tail []byte) {
	n, _ := lastCount(wrote, tail)
	e.mu.Lock()
	l.Tokens += int(n)
	e.drew.tokens += int64(n) // for the energy view; see energy.go
	if n >= 8 {
		read, _ := lastCount(readSpeed, tail)
		write, _ := lastCount(writeSpeed, tail)
		r.speed = llama.Speed{Read: read, Write: write}
	}
	e.mu.Unlock()
	// What was learned about guessing ahead is kept after the lock is let
	// go, because keeping writes the state. It counts only when the engine
	// says how many guesses were made and accepted — an engine that names
	// neither has not said the guesses were poor — and only for a request
	// whose kind is known.
	if r.class != "" {
		if d, told := lastCount(drafted, tail); told && int(d) >= specLearnMin {
			if a, told := lastCount(accepted, tail); told {
				e.rememberSpec(r.id, r.class, float64(int(a))/float64(int(d)))
			}
		}
	}
}

// --- the GUI

// ForUser is the GUI and its controls, for this computer only, plus everything modules may use.
func (e *Engine) ForUser(quit func()) http.Handler {
	mux := http.NewServeMux()
	modules := e.forModules(false)
	mux.Handle("/v1/", modules)
	mux.Handle("/saya/", modules)
	files, _ := fs.Sub(uiFiles, "ui")
	page := http.FileServerFS(files)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; frame-ancestors 'none'; form-action 'none'; base-uri 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-cache")
		page.ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /open", e.openWindow)
	mux.HandleFunc("POST /control/window", e.control(func(w http.ResponseWriter, r *http.Request) {
		if e.ctx.Err() != nil { // a window now would only see Saya stop
			fail(w, http.StatusServiceUnavailable, "Saya is stopping.")
			return
		}
		reply(w, http.StatusOK, map[string]string{"address": e.WindowAddress(), "version": Version})
	}))
	mux.HandleFunc("POST /control/quit", e.control(func(w http.ResponseWriter, r *http.Request) { done(w, nil); go quit() }))
	api := func(pattern string, f http.HandlerFunc) { mux.HandleFunc(pattern, e.guard(f)) }

	api("POST /api/workshop/{action}", e.workshop)
	api("POST /api/tasks", func(w http.ResponseWriter, r *http.Request) { e.taskAPI(w, r, Module{}) })
	api("GET /api/projects", e.projects)
	api("GET /api/projects/{id}", e.projects)
	api("POST /api/projects", e.projects)
	api("POST /api/projects/{id}/files", e.addSource)
	api("GET /api/projects/{id}/files/{file}", e.showSource)
	api("POST /api/projects/{id}/folder", e.openSources)
	api("GET /api/registry", e.registry)
	api("POST /api/registry", e.registry)
	api("POST /api/engine", e.pinEngine)
	api("GET /api/checks", func(w http.ResponseWriter, r *http.Request) { reply(w, 200, e.checks()) })
	api("POST /api/report", e.report)
	api("POST /api/report/folder", e.reportFolder)
	api("GET /api/state", func(w http.ResponseWriter, r *http.Request) { reply(w, http.StatusOK, e.Snapshot()) })
	api("GET /api/metrics", e.serveMetrics)
	api("GET /api/live", e.live)
	api("POST /api/begin", func(w http.ResponseWriter, r *http.Request) {
		if b, ok := read[struct{ Entry, Variant string }](w, r); ok {
			e.background(func() { e.Begin(b.Entry, b.Variant) })
			done(w, nil)
		}
	})
	api("POST /api/pending", func(w http.ResponseWriter, r *http.Request) {
		b, ok := read[struct{ Yes bool }](w, r)
		switch {
		case !ok:
		case !b.Yes:
			done(w, e.AnswerPending(false))
		default:
			e.background(func() { e.AnswerPending(true) })
			done(w, nil)
		}
	})
	api("POST /api/oldcopy", func(w http.ResponseWriter, r *http.Request) {
		if b, ok := read[struct{ Remove bool }](w, r); ok {
			done(w, e.AnswerOldCopy(b.Remove))
		}
	})
	api("POST /api/get", func(w http.ResponseWriter, r *http.Request) {
		if b, ok := read[struct{ Entry, Variant string }](w, r); ok {
			e.background(func() {
				if _, err := e.Get(b.Entry, b.Variant); err != nil && !errors.Is(err, context.Canceled) {
					e.note("problem", "The download did not finish: %v.", err)
				}
			})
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
	api("GET /api/plan", func(w http.ResponseWriter, r *http.Request) { reply(w, http.StatusOK, e.Plan()) })
	api("POST /api/models/{id}/load", func(w http.ResponseWriter, r *http.Request) { done(w, e.Load(r.PathValue("id"))) })
	api("POST /api/models/{id}/unload", func(w http.ResponseWriter, r *http.Request) { done(w, e.Unload(r.PathValue("id"))) })
	api("POST /api/models/{id}/tune", func(w http.ResponseWriter, r *http.Request) { done(w, e.Tune(r.PathValue("id"), false)) })
	api("POST /api/tuning/cancel", func(w http.ResponseWriter, r *http.Request) { e.CancelTuning(); done(w, nil) })
	api("POST /api/engines/{action}", func(w http.ResponseWriter, r *http.Request) {
		b, ok := read[struct{ ID string }](w, r)
		if !ok {
			return
		}
		switch r.PathValue("action") {
		case "check":
			done(w, e.CheckEngines(r.Context()))
		case "update": // it takes a while; the window shows how far it is
			e.background(func() { e.UpdateEngine(b.ID, false) })
			done(w, nil)
		case "undo":
			done(w, e.UndoEngine(b.ID))
		default:
			fail(w, http.StatusNotFound, "Saya does not know that.")
		}
	})
	api("GET /api/profiles", func(w http.ResponseWriter, r *http.Request) {
		list, err := e.Profiles()
		if err != nil {
			done(w, err)
			return
		}
		reply(w, http.StatusOK, list)
	})
	api("GET /api/profiles/{name}", func(w http.ResponseWriter, r *http.Request) {
		p, err := e.LoadProfile(r.PathValue("name"))
		if err != nil {
			done(w, err)
			return
		}
		reply(w, http.StatusOK, p)
	})
	api("GET /api/profiles/{name}/markdown", func(w http.ResponseWriter, r *http.Request) {
		p, err := e.LoadProfile(r.PathValue("name"))
		if err != nil {
			done(w, err)
			return
		}
		name := r.PathValue("name")
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name+".md"))
		io.WriteString(w, benchmark.Markdown(p))
	})
	api("DELETE /api/profiles/{name}", func(w http.ResponseWriter, r *http.Request) { done(w, e.DeleteProfile(r.PathValue("name"))) })
	api("POST /api/match", func(w http.ResponseWriter, r *http.Request) {
		if b, ok := read[struct {
			Model  string   `json:"model"`
			Builds []string `json:"builds"`
		}](w, r); ok {
			res, err := e.Match(r.Context(), b.Builds, b.Model)
			if err != nil {
				done(w, err)
				return
			}
			reply(w, http.StatusOK, res)
		}
	})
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
	api("POST /api/unfit/clear", func(w http.ResponseWriter, r *http.Request) {
		if b, ok := read[struct{ Model string }](w, r); ok {
			done(w, e.ClearUnfit(b.Model))
		}
	})
	api("POST /api/quit", func(w http.ResponseWriter, r *http.Request) { done(w, nil); go quit() })
	return mux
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
