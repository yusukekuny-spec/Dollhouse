package saya

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"dollhouse/engine/internal/llama"
)

// link is what is going on with a module right now.
type link struct {
	State    string    `json:"state"` // "connecting", "connected", "problem", "" for off
	Problem  string    `json:"problem,omitempty"`
	Seen     time.Time `json:"seen"` // last sign of life
	Requests int       `json:"requests"`
	Tokens   int       `json:"tokens"`
	Active   int       `json:"active"` // requests being answered or waiting
	// How often this module's conversations could reuse what the engine
	// already remembered of their beginning; see prefix.go. The engine does
	// the caching; these counts say how often it could.
	PrefixHits   int   `json:"prefix_hits"`
	PrefixMisses int   `json:"prefix_misses"`
	PrefixBytes  int64 `json:"prefix_bytes"`
	// How often an answer asked for a settled shape kept it, was asked
	// again and kept it, or missed twice; see structured.go. Streaming
	// answers are not counted: they cannot be asked again.
	ShapeOK    int    `json:"shape_ok"`
	ShapeFixed int    `json:"shape_fixed"`
	ShapeMiss  int    `json:"shape_miss"`
	key        string // hash of the key given to the program Saya started
	// Address is where the module said it answers, in its hello. Saya uses it
	// only when the user set no address on the module's tab.
	Address string `json:"address,omitempty"`
	lease   string
	stop    func()
	done    <-chan struct{}
	missed  int
	// lastModel is the model this module's last request went to, for
	// warming ahead when the computer goes quiet; see predict.go.
	lastModel string
	try       int                // counts Connects and Disconnects, so a late Connect knows it was called off
	cancel    context.CancelFunc // ends the Connect under way
}

func newID() string {
	b := make([]byte, 6)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (e *Engine) module(id string) (Module, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.moduleLocked(id)
}

func (e *Engine) moduleLocked(id string) (Module, bool) {
	for _, m := range e.state.Modules {
		if m.ID == id {
			return m, true
		}
	}
	return Module{}, false
}

func (e *Engine) linkLocked(id string) *link {
	if e.links[id] == nil {
		e.links[id] = &link{}
	}
	return e.links[id]
}

// Owner finds the module a key belongs to.
func (e *Engine) Owner(key string) (Module, bool) {
	if key == "" {
		return Module{}, false
	}
	h := hashKey(key)
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, m := range e.state.Modules {
		l := e.links[m.ID]
		if m.KeyHash == h || (l != nil && l.key == h) {
			return m, true
		}
	}
	return Module{}, false
}

// NewKey makes a key for a module that is started by the user. It is shown once.
func (e *Engine) NewKey(id string) (string, error) {
	key, hash := newKey()
	return key, e.change(func(s *State) error {
		for i := range s.Modules {
			if s.Modules[i].ID == id {
				s.Modules[i].KeyHash = hash
				return nil
			}
		}
		return errors.New("there is no such module")
	})
}

// SaveModule adds a module or changes one.
func (e *Engine) SaveModule(m Module) (string, error) {
	m.Name = strings.TrimSpace(m.Name)
	if m.Name == "" {
		return "", errors.New("give the module a name")
	}
	if m.VRAM < 0 || m.RAM < 0 {
		return "", errors.New("memory cannot be less than nothing")
	}
	if m.URL != "" {
		if _, err := webAddress(m.URL); err != nil {
			return "", err
		}
	}
	m.Priority = min(max(m.Priority, 1), 3)
	var err error
	if m.Env, err = checkEnvNames(m.Env); err != nil {
		return "", err
	}
	err = e.change(func(s *State) error {
		if m.ID == "" {
			if m.ID = makeID(m.Name); m.ID == "" {
				m.ID = "module-" + newID()
			}
			if m.ID == "saya" || slices.ContainsFunc(s.Modules, func(x Module) bool { return x.ID == m.ID }) {
				return fmt.Errorf("there is already a module called %s", m.Name)
			}
			if m.Color == "" {
				m.Color = "#7a7f94"
			}
			m.KeyHash = ""
			s.Modules = append(s.Modules, m)
			return nil
		}
		for i, x := range s.Modules {
			if x.ID == m.ID {
				m.KeyHash = x.KeyHash
				if m.Color == "" {
					m.Color = x.Color
				}
				s.Modules[i] = m
				return nil
			}
		}
		return errors.New("there is no such module")
	})
	return m.ID, err
}

// RemoveModule forgets a module. The program itself is not touched. What the
// module left in the gates of loaded models and in the prefix counts goes
// with it, so a module added again under the same name starts clean.
func (e *Engine) RemoveModule(id string) error {
	e.Disconnect(id)
	return e.change(func(s *State) error {
		s.Modules = slices.DeleteFunc(s.Modules, func(m Module) bool { return m.ID == id })
		delete(e.links, id)
		delete(s.Registry, id)
		for k, v := range s.Registry {
			v.From = slices.DeleteFunc(slices.Clone(v.From), func(x string) bool { return x == id })
			s.Registry[k] = v
		}
		e.pruneMailLocked(time.Now())
		for _, r := range e.running {
			if r.gate != nil {
				r.gate.forget(id)
			}
		}
		for k := range e.prefixes {
			if who, _, ok := strings.Cut(k, "\x00"); ok && who == id {
				delete(e.prefixes, k)
			}
		}
		return nil
	})
}

func webAddress(s string) (*url.URL, error) {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("%q is not a web address such as http://127.0.0.1:8188", s)
	}
	return u, nil
}

// Connect makes room for a module, starts it and waits until it answers.
// Disconnect calls it off at any point.
func (e *Engine) Connect(ctx context.Context, id string) error {
	m, ok := e.module(id)
	if !ok {
		return fmt.Errorf("there is no module %q", id)
	}
	if m.Command == "" && m.URL == "" {
		return fmt.Errorf("%s has no program yet. Fill in how it is started, or start it yourself with a key", m.Name)
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	e.mu.Lock()
	l := e.linkLocked(id)
	if l.State == "connecting" || l.State == "connected" {
		e.mu.Unlock()
		return nil
	}
	l.try++
	try := l.try
	l.State, l.Problem, l.missed, l.Address, l.cancel = "connecting", "", 0, "", cancel
	e.mu.Unlock()

	err := e.bring(ctx, m, l, try)
	e.mu.Lock()
	current := l.try == try
	if current {
		l.cancel = nil
	}
	if err == nil && current {
		l.State, l.Seen = "connected", time.Now()
		e.noteLocked("ok", "%s is connected.", m.Name)
	}
	e.mu.Unlock()
	if !current { // the user disconnected it meanwhile; Disconnect or bring gave everything back
		return errors.New(m.Name + " was disconnected")
	}
	if err != nil {
		e.drop(l)
		e.mu.Lock()
		l.State, l.Problem = "problem", err.Error()
		e.noteLocked("problem", "%s could not connect: %v.", m.Name, err)
		e.mu.Unlock()
	}
	return err
}

// errCalledOff is when Disconnect came while bring was under way.
var errCalledOff = errors.New("it was disconnected")

func (e *Engine) bring(ctx context.Context, m Module, l *link, try int) error {
	begin := time.Now()
	if m.VRAM+m.RAM > 0 {
		promise, err := e.Lease(ctx, m.ID, m.VRAM, m.RAM, 0)
		if err != nil {
			return err
		}
		e.mu.Lock()
		current := l.try == try
		if current {
			l.lease = promise.ID
		}
		e.mu.Unlock()
		if !current {
			e.EndLease(promise.ID, "")
			return errCalledOff
		}
	}
	var done <-chan struct{}
	if m.Command != "" {
		key, hash := newKey()
		cmd := shell(m.Command, m.Folder)
		cmd.Env = childEnv(m.Env, "SAYA_URL="+e.Address, "SAYA_KEY="+key, "SAYA_MODULE="+m.ID,
			"OPENAI_BASE_URL="+e.Address+"/v1", "OPENAI_API_KEY="+key)
		stop, d, err := e.spawn(cmd, m.ID)
		if err != nil {
			return fmt.Errorf("its program did not start: %w", err)
		}
		done = d
		e.mu.Lock()
		current := l.try == try
		if current {
			l.key, l.stop, l.done = hash, stop, d
		}
		e.mu.Unlock()
		if !current {
			stop()
			return errCalledOff
		}
	}
	for {
		e.mu.Lock()
		// It said hello, with or without an address of its own. A request
		// with its key counts as a hello too.
		heard := l.Address != "" || l.Seen.After(begin)
		e.mu.Unlock()
		if heard || (m.URL != "" && answers(ctx, m.URL)) {
			return nil
		}
		select {
		case <-done:
			return errors.New("its program ended: " + lastLine(e.logFile(m.ID)))
		case <-ctx.Done():
			if e.calledOff(l, try) {
				return errCalledOff
			}
			return errors.New("it did not answer in time")
		case <-time.After(400 * time.Millisecond):
		}
	}
}

func (e *Engine) calledOff(l *link, try int) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return l.try != try
}

func (e *Engine) logFile(id string) string { return filepath.Join(e.Home.Logs(), id+".program.log") }

func shell(command, folder string) *exec.Cmd {
	cmd := exec.Command("/bin/sh", "-c", command)
	cmd.Dir = folder
	if folder == "" {
		cmd.Dir, _ = os.UserHomeDir()
	} else if rest, ok := strings.CutPrefix(folder, "~/"); ok {
		h, _ := os.UserHomeDir()
		cmd.Dir = filepath.Join(h, rest)
	}
	return cmd
}

// spawn starts a program that belongs to Saya and ends with it.
func (e *Engine) spawn(cmd *exec.Cmd, name string) (stop func(), done <-chan struct{}, err error) {
	log, copied, err := programLog(e.logFile(name))
	if err != nil {
		return nil, nil, err
	}
	defer log.Close()
	cmd.Stdout, cmd.Stderr = log, log
	if err := llama.StartTied(cmd); err != nil {
		return nil, nil, err
	}
	d := make(chan struct{})
	go func() { cmd.Wait(); landed(copied); close(d) }()
	pid := cmd.Process.Pid
	// The next Saya stops this group if this one ends without doing so (see leftover.go).
	g, err := e.Home.recordGroup(name, pid)
	if err != nil {
		e.note("note", "Saya could not write down the program of %s, so if Saya is killed, it may keep running: %v.", name, err)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			syscall.Kill(-pid, syscall.SIGTERM) // the whole group: the shell and what it started
			select {
			case <-d:
			case <-time.After(10 * time.Second):
			}
			// Once the shell has been collected, the group's number is
			// Saya's only while what the shell started still runs.
			if g.pgid == 0 || len(g.members()) > 0 {
				syscall.Kill(-pid, syscall.SIGKILL)
			}
			<-d
			e.Home.forgetGroup(name, pid)
		})
	}, d, nil
}

// lastLine is the last line a program wrote, read from the end of its log, or
// of the old copy when the log has just become .1.
func lastLine(file string) string {
	last := tailLine(file)
	if last == "" {
		last = tailLine(file + ".1")
	}
	if last == "" {
		return "it said nothing"
	}
	if len(last) > 300 {
		last = last[:300]
	}
	return last
}

// tailLine reads only the last 64 KiB of file.
func tailLine(file string) string {
	f, err := os.Open(file)
	if err != nil {
		return ""
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return ""
	}
	from := max(fi.Size()-64<<10, 0)
	b := make([]byte, fi.Size()-from)
	n, _ := f.ReadAt(b, from)
	lines := strings.Split(strings.TrimSpace(string(b[:n])), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// local never follows a redirect: the address a module gave was checked by
// mayAnswerAt, and a redirect would send Saya anywhere else. A redirect still
// counts as an answer.
var local = &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// answers says whether anything replies at an address. Any reply will do.
func answers(ctx context.Context, address string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return false
	}
	resp, err := local.Do(req)
	if err != nil {
		return false
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	resp.Body.Close()
	return resp.StatusCode < 500
}

// Disconnect stops the program Saya started and takes the memory back, also
// while it is still connecting.
func (e *Engine) Disconnect(id string) {
	e.mu.Lock()
	// The leases to end are the ones held now: a Connect made while the
	// program below is being stopped gets new ones, which must stay.
	held := e.leaseIDsLocked(id)
	defer e.endLeases(id, held)
	l := e.links[id]
	if l == nil || l.State == "" {
		e.mu.Unlock()
		return
	}
	was := l.State
	l.try++
	if l.cancel != nil {
		l.cancel()
		l.cancel = nil
	}
	l.State, l.Problem = "", ""
	e.mu.Unlock()
	e.drop(l)
	if was == "connected" {
		e.note("note", "%s is disconnected.", e.who(id))
	}
}

// endLeasesOf gives back all memory a module holds.
func (e *Engine) endLeasesOf(id string) {
	e.mu.Lock()
	ids := e.leaseIDsLocked(id)
	e.mu.Unlock()
	e.endLeases(id, ids)
}

// leaseIDsLocked lists the leases a module holds now.
func (e *Engine) leaseIDsLocked(id string) []string {
	var ids []string
	for _, x := range e.leases {
		if x.Module == id {
			ids = append(ids, x.ID)
		}
	}
	return ids
}

// endLeases gives back the leases named, and no others.
func (e *Engine) endLeases(id string, ids []string) {
	for _, x := range ids {
		e.EndLease(x, id)
	}
}

func (e *Engine) drop(l *link) {
	e.mu.Lock()
	stop, promise := l.stop, l.lease
	l.stop, l.lease, l.key, l.Address, l.done = nil, "", "", "", nil
	e.mu.Unlock()
	if stop != nil {
		stop()
	}
	if promise != "" {
		e.EndLease(promise, "")
	}
}

// Hello is a module on this computer telling Saya that it is there, and
// perhaps where it answers.
func (e *Engine) Hello(id, address string) error { return e.hello(id, address, nil) }

// hello is Hello from a module that connected on this computer's own port
// (from is nil) or on the network port (from is the caller's address).
func (e *Engine) hello(id, address string, from net.IP) error {
	if address != "" {
		if err := e.mayAnswerAt(id, address, from); err != nil {
			return err
		}
	}
	e.mu.Lock()
	l := e.linkLocked(id)
	l.Seen = time.Now()
	if m, _ := e.moduleLocked(id); address != "" && m.URL == "" {
		l.Address = address
	}
	if l.State == "" || l.State == "problem" {
		l.State, l.Problem = "connected", ""
		e.noteLocked("ok", "%s is connected.", e.whoLocked(id))
	}
	e.mu.Unlock()
	return nil
}

// mayAnswerAt says whether Saya may use the address a module gave in its
// hello. Saya sends requests there, so a module must not be able to point
// Saya at other programs, other computers or Saya itself.
func (e *Engine) mayAnswerAt(id, address string, from net.IP) error {
	u, err := webAddress(address)
	if err != nil {
		return err
	}
	m, _ := e.module(id)
	if m.URL != "" {
		if strings.TrimSuffix(address, "/") == strings.TrimSuffix(m.URL, "/") {
			return nil
		}
		return fmt.Errorf("Saya uses the address set on %s's tab, %s. Change it there if it is wrong", m.Name, m.URL)
	}
	host, port := u.Hostname(), u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	ip := net.ParseIP(host)
	if host == "localhost" && from == nil {
		ip = net.IPv6loopback
	}
	switch {
	case ip == nil:
		return fmt.Errorf("give the address as numbers, such as http://127.0.0.1:8188, not as the name %q", host)
	case ip.IsUnspecified():
		return fmt.Errorf("%s is not an address Saya can send requests to", host)
	case from == nil && !ip.IsLoopback():
		return errors.New("a module that connects on this computer can only answer on this computer, at an address such as http://127.0.0.1:8188")
	case from != nil && !ip.Equal(from):
		return fmt.Errorf("a module on another computer can only answer at its own address, %s", from)
	}
	if self(ip) && slices.Contains(e.ownPorts(), port) {
		return errors.New("that is Saya's own address")
	}
	return nil
}

// ownPorts are the ports Saya listens on: its own and the one for the network.
func (e *Engine) ownPorts() []string {
	u, err := url.Parse(e.Address)
	if err != nil || u.Port() == "" {
		return nil
	}
	p, _ := strconv.Atoi(u.Port())
	return []string{u.Port(), strconv.Itoa(p + 1)}
}

// self is true for this computer's own addresses.
func self(ip net.IP) bool {
	if ip.IsLoopback() || ip.IsUnspecified() {
		return true
	}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) {
			return true
		}
	}
	return false
}

// checkLinks notices modules that went away. Modules with an address are
// asked all at once, so slow ones do not hold up the rest.
func (e *Engine) checkLinks() {
	type item struct {
		id, address string
		l           *link
		answered    bool
	}
	var look []*item
	var silent []string
	e.mu.Lock()
	for id, l := range e.links {
		if l.State != "connected" {
			continue
		}
		m, _ := e.moduleLocked(id)
		address := m.URL // the user's own choice comes first
		if address == "" {
			address = l.Address
		}
		if ended(l.done) {
			look = append(look, &item{id: id, l: l})
		} else if address != "" {
			look = append(look, &item{id: id, address: address, l: l})
		} else if time.Since(l.Seen) > 2*time.Minute { // it only has a key: its requests and hellos are the sign
			l.State = ""
			silent = append(silent, id)
			e.noteLocked("note", "%s has not been heard from for two minutes.", e.whoLocked(id))
		}
	}
	e.mu.Unlock()
	for _, id := range silent {
		e.endLeasesOf(id)
	}
	ctx, cancel := context.WithTimeout(e.ctx, 2*time.Second)
	var wg sync.WaitGroup
	for _, i := range look {
		if i.address != "" {
			wg.Add(1)
			go func() { defer wg.Done(); i.answered = answers(ctx, i.address) }()
		}
	}
	wg.Wait()
	cancel()
	for _, i := range look {
		if i.answered {
			e.mu.Lock()
			i.l.missed, i.l.Seen = 0, time.Now()
			e.mu.Unlock()
			continue
		}
		e.mu.Lock()
		i.l.missed++
		gone := i.address == "" || (i.l.missed >= 3 && i.l.Active == 0)
		var held []string
		if gone {
			i.l.State, i.l.Problem = "problem", "It stopped answering."
			e.noteLocked("problem", "%s stopped answering.", e.whoLocked(i.id))
			held = e.leaseIDsLocked(i.id) // as in Disconnect: only what it holds now
		}
		e.mu.Unlock()
		if gone {
			e.drop(i.l)
			e.endLeases(i.id, held)
		}
	}
}

func ended(done <-chan struct{}) bool {
	if done == nil {
		return false
	}
	select {
	case <-done:
		return true
	default:
		return false
	}
}

// --- other AI programs

// SaveServer adds or changes an AI program other than llama.cpp.
func (e *Engine) SaveServer(s Server) error {
	s.Name, s.Command = strings.TrimSpace(s.Name), strings.TrimSpace(s.Command)
	if s.Name == "" || s.Command == "" {
		return errors.New("give it a name and the command that starts it")
	}
	if !strings.Contains(s.Command, "{port}") {
		return errors.New("the command must contain {port}, so that Saya can choose where it listens")
	}
	if s.Health == "" {
		s.Health = "/health"
	}
	if !strings.HasPrefix(s.Health, "/") {
		return errors.New("the ready path must start with /")
	}
	var err error
	if s.Env, err = checkEnvNames(s.Env); err != nil {
		return err
	}
	return e.change(func(st *State) error {
		if s.ID == "" {
			s.ID = makeID(s.Name)
			if _, _, taken := e.modelLocked(s.ID); taken || s.ID == "" {
				return errors.New("there is already a model with that name")
			}
			st.Servers = append(st.Servers, s)
			return nil
		}
		for i := range st.Servers {
			if st.Servers[i].ID == s.ID {
				st.Servers[i] = s
				return nil
			}
		}
		return errors.New("there is no such program")
	})
}

// RemoveServer forgets an AI program after stopping it.
func (e *Engine) RemoveServer(id string) error {
	if err := e.Unload(id); err != nil {
		return err
	}
	return e.change(func(s *State) error {
		s.Servers = slices.DeleteFunc(s.Servers, func(x Server) bool { return x.ID == id })
		return nil
	})
}

// startServer starts one. The caller holds the room.
func (e *Engine) startServer(r *running) error {
	s := *r.server
	if s.VRAM > 0 {
		if err := e.refreshDevices(e.ctx); err != nil {
			return err
		}
	}
	for { // the same idea as for a model, but it cannot be made smaller
		e.mu.Lock()
		fits := s.RAM == 0 || e.ramLeftLocked() >= s.RAM
		if s.VRAM > 0 {
			if len(e.devices) == 0 {
				e.mu.Unlock()
				return errors.New("it needs a graphics card and there is none")
			}
			fits = fits && e.devices[0].Free-e.owedLocked(0)-cardSpare >= s.VRAM
		}
		other := e.idleLocked(r.id, -1, true)
		e.mu.Unlock()
		if fits {
			break
		}
		if other == nil {
			return errors.New("there is not enough free memory for it")
		}
		// Bounded, because the room is held while a busy model finishes.
		if err := e.evictWithin(e.ctx, other, "to make room for "+r.name); err != nil {
			return err
		}
		if s.VRAM > 0 {
			if err := e.refreshDevices(e.ctx); err != nil {
				return err
			}
		}
	}
	port, err := llama.FreePort()
	if err != nil {
		return err
	}
	cmd := shell(strings.ReplaceAll(s.Command, "{port}", strconv.Itoa(port)), "")
	cmd.Env = childEnv(s.Env, "PORT="+strconv.Itoa(port))
	stop, done, err := e.spawn(cmd, r.id)
	if err != nil {
		return err
	}
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	late := time.After(10 * time.Minute)
	for !answers(e.ctx, base+s.Health) {
		select {
		case <-done:
			return errors.New("its program ended: " + lastLine(e.logFile(r.id)))
		case <-late:
			stop()
			return errors.New("it did not answer within ten minutes")
		case <-e.ctx.Done():
			stop()
			return e.ctx.Err()
		case <-time.After(400 * time.Millisecond):
		}
	}
	// Whatever answered must be on a socket of this account, not another's
	// that took the port first; every request is checked the same way.
	conn, err := llama.DialEngine(e.ctx, "tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		stop()
		return fmt.Errorf("its port could not be checked: %w", err)
	}
	conn.Close()
	e.mu.Lock()
	r.url, r.stop, r.done, r.host = base, stop, done, s.RAM
	r.cards = map[string]int{}
	if s.VRAM > 0 && len(e.devices) > 0 { // the list may have come back empty meanwhile
		r.cards[e.devices[0].ID] = s.VRAM
	}
	r.gate = newGate(e.fair, 4)
	e.mu.Unlock()
	return nil
}
