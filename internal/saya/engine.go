package saya

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"dollhouse/engine/internal/adapter/strata"
	"dollhouse/engine/internal/basalt"
	"dollhouse/engine/internal/fault"
	"dollhouse/engine/internal/library"
	"dollhouse/engine/internal/llama"
	"dollhouse/engine/internal/machine"
)

// running is a model that is loaded or loading.
type running struct {
	id, name string
	server   *Server       // nil for a model file
	model    library.Model // the file that is loaded, another one of the family after a fallback
	recipe   llama.Recipe
	url, key string
	serves   string // the name the server knows the model by
	stop     func()
	done     <-chan struct{}

	state    string // "loading", "ready", "leaving"
	ready    chan struct{}
	gone     chan struct{}
	err      error
	cards    map[string]int // MiB on each card, by the name llama.cpp gives it
	host     int            // MiB in system memory
	squeezed bool           // it got less room than it could use
	busy     int
	used     time.Time
	gate     *gate
	speed    llama.Speed // of the last real reply
}

// lease is memory promised to a module.
type lease struct {
	ID     string    `json:"id"`
	Module string    `json:"module"`
	Card   int       `json:"card"` // position in Engine.devices, -1 for none
	VRAM   int       `json:"vram"`
	RAM    int       `json:"ram"`
	Until  time.Time `json:"until"` // zero: until it is given back
}

// Event is one line of the activity list.
type Event struct {
	At   time.Time `json:"at"`
	Kind string    `json:"kind"` // "ok", "note", "problem"
	Text string    `json:"text"` // one plain sentence for the user
	// Cause sorts a problem: "network", "disk", "fingerprint", "permission",
	// "tools" or "engine", empty when it is not known.
	Cause  string `json:"cause,omitempty"`
	Detail string `json:"detail,omitempty"` // the error itself, for the technical details
}

// Engine is Saya.
type Engine struct {
	Home    Home
	Runtime llama.Runtime  // llama.cpp, the last resort
	Packs   basalt.Runtime // Basalt and Caldera, used first
	Address string         // http://127.0.0.1:8411, set by the server
	source  machine.Source

	ctx  context.Context
	quit context.CancelFunc
	// room is held while memory is being handed out: by a load, a lease or tuning.
	room chan struct{}

	mu         sync.Mutex
	state      State
	computer   machine.Machine
	devices    []llama.Device // as seen by the first suitable build
	library    library.Library
	models     []library.Model
	running    map[string]*running
	leases     []*lease
	bases      map[int]int // memory other programs used on a card before the first lease
	links      map[string]*link
	jobs       map[string]*Job
	tuning     *tuning
	events     []Event
	strataBase *strata.Engine
	unfit      map[string][]Unfit // files that did not fit in memory, until Saya closes; see State.Unfit
	carries    bool               // this program has a ready Caldera for the card
	fair       *fair
	last       time.Time // of the last request
	scanning   sync.Mutex
}

// New opens Saya's folder and looks at the computer.
func New(home Home, source machine.Source) (*Engine, error) {
	for _, d := range []string{string(home), home.Models(), home.Engines(), home.Logs()} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	st, err := home.load()
	if err != nil {
		return nil, err
	}
	e := &Engine{Home: home, Runtime: llama.Runtime{Dir: home.Engines()}, source: source, state: st, room: make(chan struct{}, 1),
		running: map[string]*running{}, unfit: map[string][]Unfit{}, bases: map[int]int{}, links: map[string]*link{}, jobs: map[string]*Job{},
		strataBase: strata.New(), fair: &fair{used: map[string]float64{}}, last: time.Now()}
	e.Packs = basalt.Runtime{Dir: home.Engines(), Libraries: e.Runtime.Folder("cuda13")}
	e.ctx, e.quit = context.WithCancel(context.Background())
	e.look()
	e.mu.Lock()
	if e.migrateLocked() {
		e.Home.save(e.state)
	}
	e.mu.Unlock()
	if c := basalt.Choose(e.computer); c.Engine == basalt.Caldera {
		e.carries = e.Packs.Carries(c.Chip)
	}
	e.Rescan()
	return e, nil
}

// Run does the work nobody asks for: ending old leases, tuning when idle.
func (e *Engine) Run() {
	go func() { // carry on where the last run stopped
		if e.strataHere() {
			e.stopStrata(e.strata()) // one that a crashed Saya left behind would keep the card's memory
		}
		e.mu.Lock()
		unfinished := e.state.Unfinished
		e.mu.Unlock()
		if unfinished != "" {
			e.Begin(unfinished, "")
			return
		}
		if id := e.lastModel(); id != "" && e.Ready() {
			if err := e.Load(id); err != nil {
				e.problem(fmt.Sprintf("%s could not be loaded again: %v.", id, err), err)
			}
		}
	}()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-e.ctx.Done():
			return
		case <-tick.C:
			e.look()
			e.housekeeping()
		}
	}
}

// Close stops every model and module that Saya started.
func (e *Engine) Close() {
	e.CancelTuning()
	e.quit()
	e.mu.Lock()
	var stops []func()
	for _, r := range e.running {
		if r.stop != nil {
			stops = append(stops, r.stop)
		}
	}
	for _, l := range e.links {
		if l.stop != nil {
			stops = append(stops, l.stop)
		}
	}
	e.mu.Unlock()
	var wg sync.WaitGroup
	for _, s := range stops {
		wg.Add(1)
		go func() { defer wg.Done(); s() }()
	}
	wg.Wait()
}

func (e *Engine) lastModel() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.state.Last
}

// look reads the computer's cards and memory again.
func (e *Engine) look() {
	m := machine.Scan(e.source, e.Home.Models())
	e.mu.Lock()
	e.computer = m
	e.mu.Unlock()
}

// Rescan lists the model files again.
func (e *Engine) Rescan() {
	e.scanning.Lock()
	defer e.scanning.Unlock()
	e.mu.Lock()
	dirs := append([]string{e.Home.Models()}, e.state.Settings.Folders...)
	e.mu.Unlock()
	models := e.library.Scan(dirs)
	if m, ok := e.strataModel(); ok {
		models = append(models, m)
	}
	e.mu.Lock()
	e.models = models
	e.mu.Unlock()
}

func (e *Engine) note(kind, format string, a ...any) {
	e.mu.Lock()
	e.noteLocked(kind, format, a...)
	e.mu.Unlock()
}

func (e *Engine) noteLocked(kind, format string, a ...any) {
	e.addLocked(Event{At: time.Now(), Kind: kind, Text: fmt.Sprintf(format, a...)})
}

func (e *Engine) addLocked(ev Event) {
	e.events = append(e.events, ev)
	if len(e.events) > 200 {
		e.events = e.events[len(e.events)-200:]
	}
}

func (e *Engine) problem(text string, err error) {
	e.mu.Lock()
	e.problemLocked(text, err)
	e.mu.Unlock()
}

// problemLocked adds a problem with its cause. When the cause is one the user
// can do something about, text gives way to a plain sentence that says what,
// and the error itself goes to the details.
func (e *Engine) problemLocked(text string, err error) {
	ev := Event{At: time.Now(), Kind: "problem", Text: text, Cause: string(fault.Of(err)), Detail: err.Error()}
	if say := plainText(err); say != "" {
		ev.Text = say
	}
	e.addLocked(ev)
}

// plainText is what the user is told for a cause, or empty when only the caller knows what to say.
func plainText(err error) string {
	c := fault.Of(err)
	if c == fault.Engine {
		return ""
	}
	if say := fault.PlainOf(err); say != "" {
		return say
	}
	return map[fault.Cause]string{
		fault.Network:     "Saya could not reach the internet. Check the connection, then press Try again. Nothing is lost: the download carries on where it stopped.",
		fault.Disk:        "The drive is full. Free some space, then press Try again. Nothing is lost: the download carries on where it stopped.",
		fault.Fingerprint: "A downloaded file was not the expected one, so Saya threw it away. Press Try again to download it once more.",
		fault.Permission:  "Saya is not allowed to use a file or a device that it needs. The details say which one.",
		fault.Tools:       "A program that Saya needs for the setup is missing. Install it, then press Try again.",
	}[c]
}

// change edits what is remembered and writes it down.
func (e *Engine) change(f func(s *State) error) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := f(&e.state); err != nil {
		return err
	}
	return e.Home.save(e.state)
}

// Ready says whether at least one engine is installed.
func (e *Engine) Ready() bool { return e.packEngine() != "" || e.build() != "" }

// choice is the engine out of Basalt and Caldera that fits this computer.
func (e *Engine) choice() basalt.Choice {
	e.mu.Lock()
	defer e.mu.Unlock()
	return basalt.Choose(e.computer)
}

// packEngine is Basalt or Caldera when it is installed and fits, or empty.
func (e *Engine) packEngine() string {
	if c := e.choice(); e.Packs.Installed(c.Engine) {
		return c.Engine
	}
	return ""
}

func (e *Engine) installed(build string) bool {
	return (build == "strata" && e.strata().Installed(e.strataPaths())) || e.Runtime.Installed(build) || (build != "" && build == e.packEngine())
}

// engineName is what people call the engine behind a recipe.
func engineName(build string) string {
	if build == "strata" {
		return "Strata"
	}
	if n := basalt.Name(build); n != "" {
		return n
	}
	return "llama.cpp"
}

func (e *Engine) suitable() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return llama.Suitable(e.computer)
}

// build is the best installed build.
func (e *Engine) build() string {
	for _, b := range e.suitable() {
		if e.Runtime.Installed(b) {
			return b
		}
	}
	return ""
}

func (e *Engine) model(id string) (library.Model, *Server, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.modelLocked(id)
}

func (e *Engine) modelLocked(id string) (library.Model, *Server, bool) {
	for _, m := range e.models {
		if m.ID == id && m.Error == "" {
			return m, nil, true
		}
	}
	for _, s := range e.state.Servers {
		if s.ID == id {
			return library.Model{ID: s.ID, Name: s.Name}, &s, true
		}
	}
	return library.Model{}, nil, false
}

// Pick turns the name in a request into a model. An empty name, "auto" and
// "saya" mean the module's own choice, then the default.
func (e *Engine) Pick(name, preferred string) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" || name == "auto" || name == "saya" {
		for _, id := range []string{preferred, e.state.Settings.Default} {
			if _, _, ok := e.modelLocked(id); ok {
				return id, nil
			}
		}
		var newest *running
		for _, r := range e.running {
			if r.server == nil && (newest == nil || r.used.After(newest.used)) {
				newest = r
			}
		}
		if newest != nil {
			return newest.id, nil
		}
		if _, _, ok := e.modelLocked(e.state.Last); ok {
			return e.state.Last, nil
		}
		first := ""
		for _, m := range e.models { // a pack is faster, when there is an engine for it
			if m.Error != "" || m.Info.Embedding || e.unfitWhyLocked(m) != "" {
				continue
			}
			if c := basalt.Choose(e.computer); m.Pack && c.Refuses(m) == "" && e.Packs.Installed(c.Engine) {
				return m.ID, nil
			}
			if m.Runner != "" {
				return m.ID, nil
			}
			if first == "" && !m.Pack {
				first = m.ID
			}
		}
		if first != "" {
			return first, nil
		}
		return "", errors.New("Saya has no model yet. Open Saya and get one first")
	}
	if _, _, ok := e.modelLocked(name); ok {
		return name, nil
	}
	var have, match []string
	for _, m := range e.models {
		if have = append(have, m.ID); strings.HasPrefix(m.ID, name) && m.Error == "" {
			match = append(match, m.ID)
		}
	}
	for _, s := range e.state.Servers {
		have = append(have, s.ID)
	}
	if len(match) == 1 {
		return match[0], nil
	}
	return "", fmt.Errorf("there is no model %q; Saya has: %s", name, strings.Join(have, ", "))
}

// --- handing out memory

// takeRoom waits for the right to move memory around. Tuning that Saya started
// by itself gives way at once.
func (e *Engine) takeRoom(ctx context.Context) error {
	e.mu.Lock()
	if e.tuning != nil && e.tuning.auto {
		e.tuning.cancel()
	}
	e.mu.Unlock()
	select {
	case e.room <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (e *Engine) giveRoom() { <-e.room }

// refreshDevices looks at the cards and their free memory, as llama.cpp sees them.
func (e *Engine) refreshDevices(ctx context.Context) error { return e.refreshCards(ctx, false) }

// refreshCards looks at the cards and their free memory. A pack, or a model
// that Strata keeps, never needs llama.cpp, so then the computer's own check is
// used. That way a llama.cpp that cannot start does not stop Basalt or Caldera.
func (e *Engine) refreshCards(ctx context.Context, pack bool) error {
	if !pack {
		if b := e.build(); b != "" {
			devs, err := e.Runtime.Devices(ctx, b)
			if err == nil {
				e.mu.Lock()
				e.devices = realCards(devs, e.computer)
				e.mu.Unlock()
				return nil
			}
			if e.packEngine() == "" {
				return err
			}
		} else if e.packEngine() == "" {
			return errors.New("Saya is not set up yet")
		}
	}
	e.look()
	e.mu.Lock()
	defer e.mu.Unlock()
	e.devices = nil
	for i, c := range e.computer.Cards {
		if e.cardPlaceLocked(i) >= 0 {
			e.devices = append(e.devices, llama.Device{ID: fmt.Sprintf("card%d", len(e.devices)), Name: c.Name, Total: int(c.Memory >> 20), Free: int(c.Free >> 20)})
		}
	}
	return nil
}

// realCards leaves out graphics built into the processor when there is a real card,
// because they would only slow it down.
func realCards(devs []llama.Device, m machine.Machine) []llama.Device {
	var sizes []int
	integrated := false
	for _, c := range m.Cards {
		if c.Integrated {
			integrated = true
		} else if c.Problem == "" {
			sizes = append(sizes, int(c.Memory>>20))
		}
	}
	if !integrated || len(sizes) == 0 || len(devs) <= len(sizes) {
		return devs
	}
	var out []llama.Device
	left := slices.Clone(devs)
	for _, size := range sizes {
		if len(left) == 0 {
			break
		}
		best := 0
		for i := range left {
			if abs(left[i].Total-size) < abs(left[best].Total-size) {
				best = i
			}
		}
		out = append(out, left[best])
		left = slices.Delete(left, best, best+1)
	}
	return out
}

// cardPlaceLocked turns a position in the computer's list of cards into one in
// Engine.devices, which leaves out cards that cannot be used.
func (e *Engine) cardPlaceLocked(card int) int {
	real := slices.ContainsFunc(e.computer.Cards, func(c machine.Card) bool { return c.Problem == "" && !c.Integrated })
	n := 0
	for i, c := range e.computer.Cards {
		if c.Problem != "" || (c.Integrated && real) {
			continue
		}
		if i == card {
			return n
		}
		n++
	}
	return -1
}

func abs(n int) int { return max(n, -n) }

// place finds a card by the name another build gives it. Builds name cards
// differently ("CUDA0", "Vulkan0") but count them in the same order.
func (e *Engine) placeLocked(device string) int {
	for i, d := range e.devices {
		if d.ID == device {
			return i
		}
	}
	digits := strings.TrimLeft(device, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ")
	n := 0
	fmt.Sscanf(digits, "%d", &n)
	return min(n, max(len(e.devices)-1, 0))
}

// oursLocked is what loaded models take on a card.
func (e *Engine) oursLocked(card int) int {
	n := 0
	for _, r := range e.running {
		for name, mib := range r.cards {
			if e.placeLocked(name) == card {
				n += mib
			}
		}
	}
	return n
}

// owedLocked is memory that was promised to modules on a card but that they have not
// taken yet. What they did take is already missing from the free memory.
func (e *Engine) owedLocked(card int) int {
	promised := 0
	for _, l := range e.leases {
		if l.Card == card {
			promised += l.VRAM
		}
	}
	if promised == 0 {
		return 0
	}
	d := e.devices[card]
	taken := max(0, d.Total-d.Free-e.oursLocked(card)-e.bases[card])
	return max(0, promised-taken)
}

const (
	cardSpare   = 512  // MiB always left on a card
	systemSpare = 4096 // MiB of system memory left for everything else
)

// ramLeftLocked is system memory in MiB that is not spoken for. Model files
// count in full, because Linux reports them as free even while they are in use.
func (e *Engine) ramLeftLocked() int {
	total := int(e.computer.Memory.Usable() >> 20)
	left := total - min(systemSpare, total/4)
	for _, r := range e.running {
		left -= r.host
	}
	for _, l := range e.leases {
		left -= l.RAM
	}
	return left
}

// idleLocked picks the loaded model that was used longest ago. With waiting set, models that
// are answering count too.
func (e *Engine) idleLocked(except string, onCard int, waiting bool) *running {
	var best *running
	for _, r := range e.running {
		if r.id == except || r.state != "ready" || (r.busy > 0 && !waiting) {
			continue
		}
		if onCard >= 0 {
			has := false
			for name, n := range r.cards {
				has = has || (n > 0 && e.placeLocked(name) == onCard)
			}
			if !has {
				continue
			}
		}
		if best == nil || cmp.Compare(r.busy, best.busy) < 0 || (r.busy == best.busy && r.used.Before(best.used)) {
			best = r
		}
	}
	return best
}

// evict unloads a model after the replies it is writing are finished.
// The caller holds the room.
func (e *Engine) evict(ctx context.Context, r *running, why string) error {
	e.mu.Lock()
	if r.state != "ready" {
		e.mu.Unlock()
		return nil
	}
	r.state = "leaving" // new requests now wait
	e.mu.Unlock()
	for {
		e.mu.Lock()
		busy := r.busy
		e.mu.Unlock()
		if busy == 0 {
			break
		}
		select {
		case <-ctx.Done():
			e.mu.Lock()
			r.state = "ready"
			close(r.gone)
			r.gone = make(chan struct{})
			e.mu.Unlock()
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	r.stop()
	e.mu.Lock()
	if e.running[r.id] == r {
		delete(e.running, r.id)
	}
	close(r.gone)
	if why != "" {
		e.noteLocked("note", "%s was unloaded %s.", r.name, why)
	}
	e.mu.Unlock()
	return nil
}

// --- loading

// Load makes a model ready and returns when it is.
func (e *Engine) Load(id string) error {
	r, err := e.hold(e.ctx, id)
	if err == nil {
		e.release(r)
		err = e.change(func(s *State) error {
			if r.server == nil {
				s.Last = id
			}
			return nil
		})
	}
	return err
}

// Unload frees a model's memory.
func (e *Engine) Unload(id string) error {
	if err := e.takeRoom(e.ctx); err != nil {
		return err
	}
	defer e.giveRoom()
	e.mu.Lock()
	r := e.running[id]
	e.mu.Unlock()
	if r == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(e.ctx, 2*time.Minute)
	defer cancel()
	if err := e.evict(ctx, r, "because you asked"); err != nil {
		return errors.New("it is still answering; try again in a moment")
	}
	return e.change(func(s *State) error {
		if s.Last == id {
			s.Last = ""
		}
		return nil
	})
}

// hold returns a loaded model and keeps it loaded until release.
func (e *Engine) hold(ctx context.Context, id string) (*running, error) {
	for {
		e.mu.Lock()
		r := e.running[id]
		if r == nil {
			m, server, ok := e.modelLocked(id)
			if !ok {
				e.mu.Unlock()
				return nil, fmt.Errorf("there is no model %q", id)
			}
			r = &running{id: id, name: m.Name, server: server, state: "loading", ready: make(chan struct{}), gone: make(chan struct{}), used: time.Now()}
			e.running[id] = r
			go e.start(r, m)
		}
		state, ready, gone := r.state, r.ready, r.gone
		if state == "ready" {
			r.busy++
			e.mu.Unlock()
			return r, nil
		}
		e.mu.Unlock()
		wait := gone
		if state == "loading" {
			wait = ready
		}
		select {
		case <-wait:
			if state == "loading" && r.err != nil {
				return nil, r.err
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (e *Engine) release(r *running) {
	e.mu.Lock()
	r.busy--
	r.used = time.Now()
	e.last = r.used
	e.mu.Unlock()
}

// start does the loading that hold waits for.
func (e *Engine) start(r *running, m library.Model) {
	begin := time.Now()
	err := e.takeRoom(e.ctx)
	if err == nil {
		if r.server != nil {
			err = e.startServer(r)
		} else {
			err = e.startModel(r, m)
		}
		e.giveRoom()
	}
	e.mu.Lock()
	r.err = err
	if err != nil {
		delete(e.running, r.id)
		e.problemLocked(fmt.Sprintf("%s could not be loaded: %v.", r.name, err), err)
	} else {
		r.state = "ready"
		r.used = time.Now()
		small := ""
		if r.squeezed {
			small = " with less graphics memory than it could use"
		}
		on := ""
		if r.server == nil {
			on = " on " + engineName(r.recipe.Build)
		}
		e.noteLocked("ok", "%s is ready%s%s. Loading took %.0f seconds.", r.name, on, small, time.Since(begin).Seconds())
		go e.watch(r)
	}
	close(r.ready)
	e.mu.Unlock()
}

// watch notices when a model's program ends by itself.
func (e *Engine) watch(r *running) {
	select {
	case <-r.done:
	case <-r.gone:
		return
	case <-e.ctx.Done():
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if r.state == "ready" && e.running[r.id] == r {
		r.state = "leaving"
		delete(e.running, r.id)
		close(r.gone)
		e.noteLocked("problem", "%s stopped unexpectedly. It is loaded again when it is next needed.", r.name)
	}
}

func (e *Engine) startModel(r *running, m library.Model) error {
	if err := e.refreshCards(e.ctx, m.Pack || m.Runner != ""); err != nil {
		return err
	}
	var recipe llama.Recipe
	var proc *llama.Process
	e.mu.Lock()
	why := e.unfitWhyLocked(m)
	e.mu.Unlock()
	err := fmt.Errorf("it did not work here before (%s)", why)
	if why == "" {
		recipe, proc, err = e.startFile(r, m)
	}
	failed := []string{m.ID}
	for err != nil && (m.Pack || m.Runner != "") && e.ctx.Err() == nil {
		// Another pack of the same model comes next, and llama.cpp with a GGUF file
		// last. When the engine itself failed, no other pack is worth a try.
		switch kind := loadKind(err); {
		case kind == "file":
			e.markUnfit(m, err)
		case kind == "engine" && m.Pack:
			e.setPackFault(err)
		case kind == "engine":
			e.markUnfit(m, err)
		}
		other, ok := e.standIn(m, failed)
		if !ok {
			return fmt.Errorf("%w. llama.cpp can take over if you also get this model as a GGUF file", err)
		}
		e.problem(fmt.Sprintf("%s cannot be used (%v). %s takes over.", m.Name, err, other.Name), err)
		m, failed = other, append(failed, other.ID)
		recipe, proc, err = e.startFile(r, m)
	}
	if err != nil {
		return err
	}
	cards, host := proc.Usage()
	e.mu.Lock()
	r.serves = proc.Serves
	if r.serves == "" {
		r.serves = m.ID
	}
	r.model, r.recipe, r.url, r.key, r.stop, r.done, r.cards = m, recipe, proc.URL, proc.Key, proc.Stop, proc.Done(), cards
	r.host = min(host, int(m.Info.Weights()>>20)+2048)
	r.gate = newGate(e.fair, recipe.Slots)
	e.mu.Unlock()
	return nil
}

// standIn finds another file of the same model, a pack before a GGUF file.
func (e *Engine) standIn(m library.Model, failed []string) (library.Model, bool) {
	llama := e.build() != ""
	e.mu.Lock()
	defer e.mu.Unlock()
	c := basalt.Choose(e.computer)
	kind := func(x library.Model) int { // the order they are tried in
		switch {
		case x.Pack:
			return 0
		case x.Runner != "":
			return 1
		}
		return 2
	}
	for next := range 3 {
		for _, x := range e.models {
			if m.Family == "" || x.Family != m.Family || kind(x) != next || x.Error != "" || slices.Contains(failed, x.ID) {
				continue
			}
			if e.unfitWhyLocked(x) != "" {
				continue
			}
			if (next == 0 && c.Refuses(x) == "" && e.packFaultLocked() == "") || next == 1 || (next == 2 && llama) {
				return x, true
			}
		}
	}
	return library.Model{}, false
}

var errNonsense = errors.New("it answers with nonsense on this card")

// loadKind sorts a failed load. "file": another file of the model may work,
// because this one gave wrong answers or did not fit. "engine": the engine
// itself stopped, so only another engine helps. "other": neither is known.
func loadKind(err error) string {
	switch {
	case errors.Is(err, errNonsense), errors.Is(err, llama.ErrNoMemory):
		return "file"
	case fault.Of(err) == fault.Engine:
		return "engine"
	}
	return "other"
}

// How long a test question may take. The first answer on a card can be slow
// while the engine warms up, so a question that runs out of time is asked once
// more with the longer limit. These are variables for tests.
var (
	answerLimit  = 3 * time.Minute
	answerLonger = 10 * time.Minute
)

var errTooSlow = errors.New("it is too slow to answer the test questions")

// sane asks a freshly loaded pack two questions of a few hundred words, once
// for each pack and computer. Krater's makers report that on Radeon cards the
// NVFP4 packs can break down for prompts of 255 to 1,023 tokens. Only a wrong
// answer says that the file does not work here; a slow one does not.
func (e *Engine) sane(m library.Model, p *llama.Process) error {
	e.mu.Lock()
	key := e.provenKeyLocked(m)
	proven := e.state.Proven[key]
	e.mu.Unlock()
	if proven {
		return nil
	}
	ask := func(prompt string, limit time.Duration) (llama.Reply, error) {
		ctx, cancel := context.WithTimeout(e.ctx, limit)
		defer cancel()
		return p.Ask(ctx, prompt, 400, false)
	}
	for _, words := range []int{230, 600} {
		prompt := "Remember this: the harbour code is 7491.\n\n" + passage(int64(words), words) + "\n\nWhat is the harbour code? Reply with only the number."
		a, err := ask(prompt, answerLimit)
		if errors.Is(err, context.DeadlineExceeded) && e.ctx.Err() == nil {
			a, err = ask(prompt, answerLonger)
		}
		if errors.Is(err, context.DeadlineExceeded) && e.ctx.Err() == nil {
			return errTooSlow
		}
		if err != nil {
			return err
		}
		if !strings.Contains(a.Text, "7491") {
			return errNonsense
		}
	}
	return e.change(func(s *State) error { s.Proven[key] = true; return nil })
}

// startFile starts one model file, with simpler settings when the best ones fail.
func (e *Engine) startFile(r *running, m library.Model) (llama.Recipe, *llama.Process, error) {
	if m.Pack {
		if why := e.choice().Refuses(m); why != "" {
			return llama.Recipe{}, nil, errors.New(strings.TrimSuffix(why, "."))
		}
	}
	recipe, tuned := e.recipe(m)
	if recipe.Build == "" {
		if m.Pack {
			return recipe, nil, fmt.Errorf("%s is not set up yet", engineName(e.choice().Engine))
		}
		return recipe, nil, errors.New("llama.cpp is not set up yet")
	}
	proc, err := e.launch(e.ctx, m, recipe, r)
	if err != nil && tuned && e.ctx.Err() == nil {
		e.note("problem", "%s did not start with its tuned settings (%v). Trying the safe ones.", m.Name, err)
		recipe = e.plain(m)
		proc, err = e.launch(e.ctx, m, recipe, r)
	}
	if err != nil && recipe.Context > 8192 && e.ctx.Err() == nil {
		first := err
		recipe.Context = max(8192, recipe.Context/4)
		recipe.Slots = 1
		if proc, err = e.launch(e.ctx, m, recipe, r); err == nil {
			e.note("note", "%s only fits with shorter conversations (%d tokens).", m.Name, recipe.Context)
		} else {
			err = first
		}
	}
	if err == nil && (m.Pack || m.Runner != "") {
		if err = e.sane(m, proc); err != nil {
			proc.Stop()
		}
	}
	return recipe, proc, err
}

// launch makes room and starts a model once. The caller holds the room.
func (e *Engine) launch(ctx context.Context, m library.Model, recipe llama.Recipe, r *running) (*llama.Process, error) {
	need := int(m.Info.Weights()>>20)*11/10 + 1024
	for {
		if err := e.refreshCards(ctx, m.Pack || m.Runner != ""); err != nil {
			return nil, err
		}
		e.mu.Lock()
		left := e.ramLeftLocked()
		if len(e.devices) > 0 {
			left = -cardSpare
			for i, d := range e.devices {
				left += d.Free - e.owedLocked(i)
			}
		}
		other := e.idleLocked(m.ID, -1, false)
		if left >= need || other == nil {
			if r != nil {
				r.squeezed = left < need && len(e.devices) > 0 && (len(e.leases) > 0 || len(e.running) > 1)
			}
			e.mu.Unlock()
			break
		}
		e.mu.Unlock()
		if err := e.evict(ctx, other, "to make room for "+m.Name); err != nil {
			return nil, err
		}
	}
	return e.run(ctx, m, recipe, filepath.Join(e.Home.Logs(), m.ID+".log"))
}

// run starts a model on the engine its recipe names.
func (e *Engine) run(ctx context.Context, m library.Model, recipe llama.Recipe, log string) (*llama.Process, error) {
	if m.Runner == "strata" {
		return e.runStrata(ctx, recipe, log)
	}
	if !m.Pack {
		shares, err := e.shares(ctx, recipe.Build)
		if err != nil {
			return nil, err
		}
		return e.Runtime.Start(ctx, m, recipe, shares, log)
	}
	// These engines do not say what they take, so it is measured from outside.
	free := func(card int) (int, int) {
		e.look()
		e.mu.Lock()
		defer e.mu.Unlock()
		return int(e.computer.Cards[card].Free >> 20), int(e.computer.Memory.Available >> 20)
	}
	c := e.choice()
	if c.Engine != recipe.Build {
		return nil, fmt.Errorf("%s does not fit this computer", engineName(recipe.Build))
	}
	e.mu.Lock()
	card, place := e.computer.Cards[c.Card], e.cardPlaceLocked(c.Card)
	reserve, name := 0, "card"
	if place >= 0 && place < len(e.devices) {
		reserve, name = e.owedLocked(place), e.devices[place].ID
	}
	e.mu.Unlock()
	cardBefore, ramBefore := free(c.Card)
	p, err := e.Packs.Start(ctx, m, recipe, card, reserve, log)
	if err != nil {
		return nil, err
	}
	cardAfter, ramAfter := free(c.Card)
	p.SetUsage(map[string]int{name: max(0, cardBefore-cardAfter)}, max(2048, ramBefore-ramAfter))
	return p, nil
}

// shares lists the cards for a build and what is promised to modules on each.
func (e *Engine) shares(ctx context.Context, build string) ([]llama.Share, error) {
	devs, err := e.Runtime.Devices(ctx, build)
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []llama.Share
	for _, d := range realCards(devs, e.computer) {
		reserve := 0
		if len(e.devices) > 0 {
			reserve = e.owedLocked(e.placeLocked(d.ID))
		}
		out = append(out, llama.Share{Device: d.ID, Reserve: reserve})
	}
	return out, nil
}

// plain is the starting recipe, before anything was measured.
func (e *Engine) plain(m library.Model) llama.Recipe {
	build := e.build()
	if m.Pack {
		build = e.packEngine()
	} else if m.Runner != "" {
		build = m.Runner
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.state.Settings
	r := llama.Recipe{Build: build}
	r.Context, r.Slots = goalSize(s.Goal, len(e.devices) > 0 && e.devices[0].Total >= 7000)
	if s.Context > 0 {
		r.Context = s.Context
	}
	if m.Info.ContextMax > 0 {
		r.Context = min(r.Context, m.Info.ContextMax)
	}
	r.Images = m.Images != "" && !slices.Contains(s.NoImages, m.ID)
	return r
}

// provenKeyLocked names a passed answer check. Wrong answers come from the
// file, the engine, the card and its driver, or the kernel, and not from the goal.
func (e *Engine) provenKeyLocked(m library.Model) string {
	engine := e.engineOfLocked(m)
	var card machine.Card
	if c := basalt.Choose(e.computer); m.Pack && c.Card >= 0 {
		card = e.computer.Cards[c.Card]
	} else if m.Runner == "strata" {
		card, _ = strataCard(e.computer)
	}
	return strings.Join([]string{"answers", e.fileOfLocked(m), engine + "-" + e.engineVersion(engine), card.PCIID, card.Name, card.Arch, card.Driver, e.computer.OS.Kernel}, "/")
}

// migrateLocked moves what was kept under this computer's old fingerprint to
// its new one, so that a change in how the fingerprint is made loses nothing.
func (e *Engine) migrateLocked() bool {
	now, moved := e.computer.Fingerprint(), false
	for _, old := range e.computer.OldFingerprints() {
		if old == now {
			continue
		}
		for key, rec := range e.state.Tuned {
			if strings.Contains(key, "/"+old+"/") {
				delete(e.state.Tuned, key)
				e.state.Tuned[strings.Replace(key, "/"+old+"/", "/"+now+"/", 1)] = rec
				moved = true
			}
		}
		for key, list := range e.state.Unfit {
			if rest, ok := strings.CutPrefix(key, old+"/"); ok {
				delete(e.state.Unfit, key)
				e.state.Unfit[now+"/"+rest] = list
				moved = true
			}
		}
		for key, why := range e.state.PackFault {
			if rest, ok := strings.CutPrefix(key, old+"/"); ok {
				delete(e.state.PackFault, key)
				e.state.PackFault[now+"/"+rest] = why
				moved = true
			}
		}
	}
	return moved
}

// goalSize is the conversation length and the number of users for a goal,
// before anything was tuned. big is a card of 7 GB or more.
func goalSize(goal string, big bool) (context, slots int) {
	type size struct{ context, slots int }
	table := map[string]size{"balanced": {65536, 2}, "fast": {16384, 1}, "long": {262144, 1}, "many": {131072, 8}}
	if !big {
		table = map[string]size{"balanced": {8192, 1}, "fast": {4096, 1}, "long": {32768, 1}, "many": {16384, 4}}
	}
	t := table[goal]
	return t.context, t.slots
}

// tuneKey names a tuning result. It changes when the computer, the model file,
// the goal or the engine changes, and then the model is tuned again.
func (e *Engine) tuneKeyLocked(m library.Model) string {
	version := llama.Version
	if m.Pack {
		version = basalt.Version(basalt.Choose(e.computer).Engine)
	} else if m.Runner != "" {
		version = m.Runner + e.strata().Info().Version
	}
	return strings.Join([]string{m.ID, fmt.Sprint(m.Info.Size), e.computer.Fingerprint(), e.state.Settings.Goal, version}, "/")
}

// recipe is the tuned one when there is one, with the user's own choices on top.
func (e *Engine) recipe(m library.Model) (r llama.Recipe, tuned bool) {
	r = e.plain(m)
	e.mu.Lock()
	rec, ok := e.state.Tuned[e.tuneKeyLocked(m)]
	e.mu.Unlock()
	if ok && e.installed(rec.Best.Build) {
		best := rec.Best
		best.Context, best.Slots, best.Images = r.Context, r.Slots, r.Images
		return best, true
	}
	return r, false
}

// --- promises to modules

// Lease promises memory to a module, unloading or shrinking models if it must.
// It waits for replies that are being written, until ctx ends.
func (e *Engine) Lease(ctx context.Context, module string, vram, ram int, ttl time.Duration) (*lease, error) {
	if vram < 0 || ram < 0 || vram+ram == 0 {
		return nil, errors.New("say how much memory is needed, in MiB")
	}
	if err := e.takeRoom(ctx); err != nil {
		return nil, errors.New("Saya is busy tuning or loading; try again soon")
	}
	defer e.giveRoom()
	if vram > 0 {
		if err := e.refreshDevices(ctx); err != nil {
			return nil, err
		}
	}
	card := -1
	e.mu.Lock()
	if vram > 0 {
		for i, d := range e.devices {
			if d.Total-cardSpare >= vram && (card < 0 || d.Free-e.owedLocked(i) > e.devices[card].Free-e.owedLocked(card)) {
				card = i
			}
		}
	}
	total := int(e.computer.Memory.Usable() >> 20)
	e.mu.Unlock()
	switch {
	case vram > 0 && card < 0:
		return nil, fmt.Errorf("no graphics card here has %d MiB of memory to give", vram)
	case ram > total-min(systemSpare, total/4):
		return nil, fmt.Errorf("this computer does not have %d MiB of system memory to give", ram)
	}
	var moved []string
	defer func() { // bring back what had to go, now smaller
		e.mu.Lock()
		keep := e.state.Settings.KeepRunning
		e.mu.Unlock()
		if keep && len(moved) > 0 {
			go e.Load(moved[len(moved)-1])
		}
	}()
	for {
		if vram > 0 {
			if err := e.refreshDevices(ctx); err != nil {
				return nil, err
			}
		}
		e.mu.Lock()
		cardOK := vram == 0 || e.devices[card].Free-e.owedLocked(card)-cardSpare >= vram
		ramOK := ram == 0 || e.ramLeftLocked() >= ram
		if cardOK && ramOK {
			l := &lease{ID: newID(), Module: module, Card: card, VRAM: vram, RAM: ram}
			if ttl > 0 {
				l.Until = time.Now().Add(ttl)
			}
			if vram > 0 && !slices.ContainsFunc(e.leases, func(x *lease) bool { return x.Card == card }) {
				e.bases[card] = max(0, e.devices[card].Total-e.devices[card].Free-e.oursLocked(card))
			}
			e.leases = append(e.leases, l)
			e.noteLocked("ok", "%s now has %s.", e.whoLocked(module), describe(vram, ram))
			e.mu.Unlock()
			return l, nil
		}
		where := -1
		if !cardOK {
			where = card
		}
		r := e.idleLocked("", where, true)
		e.mu.Unlock()
		if r == nil {
			return nil, fmt.Errorf("there is not enough free memory: other programs or modules are using it")
		}
		if err := e.evict(ctx, r, "to make room for "+e.who(module)); err != nil {
			return nil, fmt.Errorf("%s is still busy; try again when it is done", r.name)
		}
		moved = append(moved, r.id)
	}
}

func describe(vram, ram int) string {
	var s []string
	if vram > 0 {
		s = append(s, fmt.Sprintf("%.1f GB of graphics memory", float64(vram)/1024))
	}
	if ram > 0 {
		s = append(s, fmt.Sprintf("%.1f GB of system memory", float64(ram)/1024))
	}
	return strings.Join(s, " and ")
}

// EndLease takes a promise back. An empty module matches any.
func (e *Engine) EndLease(id, module string) bool {
	e.mu.Lock()
	i := slices.IndexFunc(e.leases, func(l *lease) bool { return l.ID == id && (module == "" || l.Module == module) })
	if i < 0 {
		e.mu.Unlock()
		return false
	}
	l := e.leases[i]
	e.leases = slices.Delete(e.leases, i, i+1)
	e.noteLocked("note", "%s gave back %s.", e.whoLocked(l.Module), describe(l.VRAM, l.RAM))
	e.mu.Unlock()
	go e.grow()
	return true
}

// RenewLease moves the end of a promise.
func (e *Engine) RenewLease(id, module string, ttl time.Duration) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, l := range e.leases {
		if l.ID == id && l.Module == module {
			l.Until = time.Now().Add(ttl)
			return true
		}
	}
	return false
}

// grow reloads idle models that had to make do with little memory.
func (e *Engine) grow() {
	select { // the program that had the memory may need a moment to let go of it
	case <-time.After(2 * time.Second):
	case <-e.ctx.Done():
		return
	}
	if e.takeRoom(e.ctx) != nil {
		return
	}
	var again string
	e.mu.Lock()
	var r *running
	for _, x := range e.running {
		if x.squeezed && x.busy == 0 && x.state == "ready" && len(e.leases) == 0 {
			r = x
		}
	}
	e.mu.Unlock()
	if r != nil && e.evict(e.ctx, r, "so it can use the memory that became free") == nil {
		again = r.id
	}
	e.giveRoom()
	if again != "" {
		e.Load(again)
	}
}

func (e *Engine) who(module string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.whoLocked(module)
}

func (e *Engine) whoLocked(module string) string {
	for _, m := range e.state.Modules {
		if m.ID == module {
			return m.Name
		}
	}
	return "You"
}

// housekeeping runs every few seconds.
func (e *Engine) housekeeping() {
	now := time.Now()
	var over []string
	e.mu.Lock()
	for _, l := range e.leases {
		if !l.Until.IsZero() && now.After(l.Until) {
			over = append(over, l.ID)
		}
	}
	var sleepy string
	s := e.state.Settings
	for _, r := range e.running {
		if s.SleepAfter > 0 && r.state == "ready" && r.busy == 0 && now.Sub(r.used) > time.Duration(s.SleepAfter)*time.Minute {
			sleepy = r.id
		}
	}
	tune := ""
	if s.AutoTune && e.tuning == nil && len(e.leases) == 0 && now.Sub(e.last) > time.Minute && len(e.jobs) == 0 {
		for _, r := range e.running {
			if r.server != nil || r.state != "ready" || r.busy > 0 || r.squeezed {
				continue
			}
			if m := r.model; !m.Info.Embedding && m.Runner == "" && m.ID == r.id {
				if _, done := e.state.Tuned[e.tuneKeyLocked(m)]; !done {
					tune = r.id
				}
			}
		}
	}
	e.mu.Unlock()
	for _, id := range over {
		e.EndLease(id, "")
	}
	if tune != "" {
		e.Tune(tune, true)
	} else if sleepy != "" && e.takeRoom(e.ctx) == nil {
		e.mu.Lock()
		r := e.running[sleepy]
		e.mu.Unlock()
		if r != nil && r.busy == 0 {
			e.evict(e.ctx, r, "because nobody used it for a while")
		}
		e.giveRoom()
	}
	e.checkLinks()
}
