package saya

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"dollhouse/engine/internal/adapter/strata"
	"dollhouse/engine/internal/basalt"
	"dollhouse/engine/internal/fault"
	"dollhouse/engine/internal/library"
	"dollhouse/engine/internal/llama"
	"dollhouse/engine/internal/machine"
	"dollhouse/engine/internal/pin"
)

// running is a model that is loaded or loading.
type running struct {
	id, name string
	server   *Server       // nil for a model file
	model    library.Model // the file that is loaded, another one of the family after a fallback
	recipe   llama.Recipe
	class    string // the kind of request that made it load, for guessing ahead; see spec.go
	url, key string
	serves   string // the name the server knows the model by
	stop     func()
	done     <-chan struct{}

	state    string // "loading", "ready", "leaving", "gone"
	ready    chan struct{}
	gone     chan struct{} // closed to wake waiting requests, then made anew
	unloaded chan struct{} // closed once, when the model really goes
	err      error
	cards    map[string]int // MiB on each card, by the name llama.cpp gives it
	host     int            // MiB in system memory
	squeezed bool           // it got less room than it could use
	busy     int
	reload   time.Duration // how long loading it took, for choosing what to unload; see scheduling.go
	used     time.Time
	loaded   time.Time // when it became ready
	gate     *gate
	speed    llama.Speed // of the last real reply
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
// Acquire room before mu when both are needed. Scanning and state writers
// take scanning or saveMu before mu. Release mu before waiting for a model,
// persisting state or waiting for tunes. Window sessions use door.mu.
type Engine struct {
	projectMu sync.Mutex
	mail      []envelope
	recall    []recallCheck
	Home      Home
	Runtime   llama.Runtime  // llama.cpp, the last resort
	Packs     basalt.Runtime // Basalt and Caldera, used first
	Address   string         // http://127.0.0.1:8411, set by the server
	source    machine.Source

	ctx  context.Context
	quit context.CancelFunc
	// room is held while memory is being handed out: by a load, a lease or tuning.
	room chan struct{}

	mu           sync.Mutex
	state        State
	computer     machine.Machine
	devices      []llama.Device // as seen by the first suitable build
	library      library.Library
	models       []library.Model
	running      map[string]*running
	leases       []*lease
	bases        map[cardID]int // memory other programs used on a card before the first lease
	ramBase      int            // system memory, in MiB, other programs used before the first system lease
	looked       time.Time      // when the whole computer was last looked at; see glance
	doubt        bool           // that look lost a working card, and the next one decides
	specDirty    bool           // what requests taught about guessing ahead is not on the disk yet
	specSaved    time.Time      // when it was last written; see saveSpec
	links        map[string]*link
	prefixes     map[string]*prefixTrack // stable-prefix accounting, by module and model; see prefix.go
	drew         energy                  // what the cards drew and the models wrote; see energy.go
	metrics      requestMetrics          // what the relay has served since Saya opened; see metrics.go
	warming      bool                    // a predictive load is under way; see predict.go
	warm         *warmNote               // the last predictive load try, however it went
	jobs         map[string]*Job
	tuning       *tuning
	starts       sync.WaitGroup // model startup can outlive a cancelled caller
	tunes        sync.WaitGroup // the tuning under way, with the loads after it; Close waits for it
	setups       sync.WaitGroup // setups and downloads that run by themselves; Close waits for them
	events       []Event
	strataBase   *strata.Engine
	pins         *pin.Active            // which version of each engine is in use; see updates.go
	offered      map[string]pin.Release // newer versions that Saya knows of
	checked      time.Time              // when Saya last asked for newer versions
	updated      time.Time              // when it last tried one by itself
	unfit        map[string][]Unfit     // files that did not fit in memory, until Saya closes; see State.Unfit
	carries      bool                   // this program has a ready Caldera for the card
	fair         *fair
	last         time.Time       // of the last request
	asked        time.Time       // of the last request from a module
	tuneMisses   int             // automatic tunings in a row that gave way to a request
	unknown      map[string]bool // model names programs asked for that Saya does not have
	waiting      bool            // the user was told tuning waits for memory pressure
	oldCopy      func() error    // removes an earlier Saya from the user's folders; nil when there is none
	struggling   bool            // critical stalls held: new models and promises are refused
	critStreak   int             // critical readings in a row
	critCalm     int             // calm readings in a row, while struggling
	toldDisk     time.Time       // when the user was told that something else keeps the disk busy
	ownDisk      time.Time       // when Saya itself last kept the disk busy
	toldStruggle bool            // the user was told whether allocations are refused
	wants        int             // callers waiting for the room; tuning pauses for them
	grew         time.Time       // when grow last looked
	scanning     sync.Mutex
	// saveMu serializes writes of the state file. It is taken before mu so a
	// slow disk never holds mu, and so writes land in the order states changed.
	saveMu   sync.Mutex
	readOnly bool           // made by Look: the state is never written
	journal  *journal       // logs/saya.log, nil when read-only
	inflight map[string]int // requests to models under way, by module; see inflight.go
	door     *door          // the window's and the control file's secrets

	// Bytes of request bodies held, by module and for everyone; see inflight.go.
	bodies    map[string]int64
	allBodies int64
}

// New opens Saya's folder and looks at the computer.
func New(home Home, source machine.Source) (*Engine, error) { return openEngine(home, source, false) }

// Look is New for a program that only wants to see what Saya sees, such as
// "saya check", while another Saya may be running: it makes no folders and
// never writes saya.json, not even to bring an old one up to date. A damaged
// file is read past, the same as New would, but left where it is.
func Look(home Home, source machine.Source) (*Engine, error) { return openEngine(home, source, true) }

func openEngine(home Home, source machine.Source, readOnly bool) (*Engine, error) {
	if !readOnly {
		for _, d := range []string{string(home), home.Models(), home.Engines(), home.Logs()} {
			if err := os.MkdirAll(d, 0o700); err != nil {
				return nil, err
			}
		}
		home.sweep()
	}
	st, note, why, err := home.open(!readOnly)
	if err != nil {
		return nil, err
	}
	// Older versions persisted a single missed recall prompt as a hardware failure.
	for k, list := range st.Unfit {
		st.Unfit[k] = slices.DeleteFunc(list, func(u Unfit) bool {
			return u.Reason == "it answers with nonsense on this card"
		})
	}
	pins := &pin.Active{}
	e := &Engine{Home: home, pins: pins, offered: map[string]pin.Release{}, readOnly: readOnly, Runtime: llama.Runtime{Dir: home.Engines(), Pins: pins}, source: source, state: st, room: make(chan struct{}, 1),
		running: map[string]*running{}, unfit: map[string][]Unfit{}, bases: map[cardID]int{}, links: map[string]*link{}, jobs: map[string]*Job{},
		prefixes:   map[string]*prefixTrack{},
		strataBase: strata.New(), fair: &fair{}, last: time.Now(), checked: time.Now().Add(5*time.Minute - listEvery), door: newDoor()}
	e.Packs = basalt.Runtime{Dir: home.Engines(), Libraries: e.Runtime.Folder("cuda13"), LibrariesFrom: func() string { return e.Runtime.Folder("cuda13") }, Pins: pins}
	e.usePins()
	e.ctx, e.quit = context.WithCancel(context.Background())
	if !readOnly {
		e.journal = newJournal(home.Logs())
		go e.journal.run(e.ctx)
	}
	if note != "" {
		e.addLocked(Event{At: time.Now(), Kind: "problem", Text: note, Detail: why.Error()})
	}
	if !readOnly { // Saya holds its lock, so no other Saya runs these programs
		for _, name := range home.stopLeftovers() {
			e.addLocked(Event{At: time.Now(), Kind: "note", Text: fmt.Sprintf("Saya stopped the program of %s, which an earlier Saya had left running.", name)})
		}
	}
	e.look()
	e.mu.Lock()
	if e.migrateLocked() && !e.readOnly {
		e.Home.save(e.state)
	}
	e.mu.Unlock()
	if c := basalt.Choose(e.computer); c.Engine == basalt.Caldera {
		e.carries = e.Packs.Carries(c.Chip)
		if !readOnly {
			e.Packs.Adopt(c.Engine, c.Chip)
		}
	}
	e.keepPins()
	e.Rescan()
	return e, nil
}

// Run does the work nobody asks for: ending old leases, tuning when idle.
func (e *Engine) Run() {
	e.background(func() { // carry on where the last run stopped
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
	})
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-e.ctx.Done():
			return
		case <-tick.C:
			e.glance(time.Now())
			e.housekeeping()
		}
	}
}

// background runs f, a setup or a download that nobody waits for, so that
// Close waits for it. After Close has begun, f does not run.
func (e *Engine) background(f func()) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ctx.Err() != nil {
		return
	}
	e.setups.Add(1)
	go func() {
		defer e.setups.Done()
		f()
	}()
}

// Close stops every model and module that Saya started.
func (e *Engine) Close() {
	e.CancelTuning()
	e.quit()
	// Tuning goes on after it lets go of e.tuning: it saves its report and
	// loads models again, which can start a program. Wait for it, so that no
	// program is left running and no file is written after Close. Taking mu
	// first lets a Tune that saw Saya open finish adding itself.
	e.mu.Lock()
	e.mu.Unlock()
	e.tunes.Wait()
	// Setups and downloads end soon after the cancellation; one may still be
	// writing a file or starting a model, which the next step waits for.
	e.setups.Wait()
	// No new startup can pass the context check under mu after cancellation.
	// Drain starts before collecting stop callbacks or closing the log directory.
	e.starts.Wait()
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
	e.saveSpec(time.Now(), true) // what the last answers taught
	e.journal.wait()             // the last events are in the log before Close returns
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
	e.computer, e.looked, e.doubt = m, time.Now(), false
	e.mu.Unlock()
}

// lookEvery is how often housekeeping looks at the whole computer. Its cards
// and their sizes change only with the computer, and a whole look asks
// nvidia-smi three times; in between, only what is free is read again.
const lookEvery = time.Minute

// glance is housekeeping's look at the computer. A whole look that loses a
// working card is believed only when the next one agrees, a few seconds
// later: one failed read, of nvidia-smi for example, does not hide the cards
// for a moment, which could change plans and messages. The last good list is
// kept meanwhile.
func (e *Engine) glance(now time.Time) {
	e.mu.Lock()
	old, at, doubt := e.computer, e.looked, e.doubt
	e.mu.Unlock()
	whole := doubt || now.Sub(at) >= lookEvery
	m := machine.Machine{}
	if whole {
		m = machine.Scan(e.source, e.Home.Models())
	}
	lost := whole && !doubt && lostCard(old.Cards, m.Cards)
	if !whole || lost {
		m, _ = machine.Refresh(e.source, old)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.looked != at {
		return // a whole look was made meanwhile, and it is newer
	}
	e.computer = m
	switch {
	case lost:
		e.doubt = true
	case whole:
		e.looked, e.doubt = now, false
	}
}

// lostCard says whether a working card is missing from a new list of cards,
// or no longer works there.
func lostCard(before, now []machine.Card) bool {
	for _, b := range before {
		if b.Problem == "" && !slices.ContainsFunc(now, func(c machine.Card) bool { return c.PCIAddress == b.PCIAddress && c.Problem == "" }) {
			return true
		}
	}
	return false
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
	// Hidden here, so that neither the log nor "Copy details" carries a token.
	ev.Text, ev.Detail = scrub(ev.Text), scrub(ev.Detail)
	e.journal.add(ev)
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

// change edits what is remembered and writes it down. The edit and the copy to
// write are made under mu; the disk write itself happens outside mu but under
// saveMu, so a slow disk never blocks the rest of the engine and two writes
// never interleave. saveMu is taken before mu to keep writes in order.
func (e *Engine) change(f func(s *State) error) error {
	e.saveMu.Lock()
	defer e.saveMu.Unlock()
	e.mu.Lock()
	if err := f(&e.state); err != nil {
		e.mu.Unlock()
		return err
	}
	b, err := json.MarshalIndent(e.state, "", "  ")
	e.mu.Unlock()
	if err != nil || e.readOnly {
		return err
	}
	return e.Home.write(b)
}

// persist writes the state as it is now, for callers that have already folded
// their change into e.state under mu and only need it written down.
func (e *Engine) persist() error {
	e.saveMu.Lock()
	defer e.saveMu.Unlock()
	e.mu.Lock()
	b, err := json.MarshalIndent(e.state, "", "  ")
	e.mu.Unlock()
	if err != nil || e.readOnly {
		return err
	}
	return e.Home.write(b)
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
	if c := e.choice(); e.Packs.Installed(c.Engine, c.Chip) {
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
// "saya" mean the module's own choice, then the default. So does a name that
// Saya does not have: many programs insist on a name of their own, such as
// "local" or "gpt-4o", and mean whatever runs here.
func (e *Engine) Pick(name, preferred string) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	name = strings.ToLower(strings.TrimSpace(name))
	id, err := e.usualLocked(preferred)
	if name == "" || name == "auto" || name == "saya" {
		return id, err
	}
	if match := e.namedLocked(name); len(match) > 0 {
		if slices.Contains(match, id) { // several begin with that name
			return id, nil
		}
		return match[0], nil
	}
	if err == nil && !e.unknown[name] && len(e.unknown) < 50 {
		if e.unknown == nil {
			e.unknown = map[string]bool{}
		}
		e.unknown[name] = true // said once for each name
		e.noteLocked("note", "A program asked for the model %q. Saya has none of that name, so %s answers.", name[:min(len(name), 60)], id)
	}
	return id, err
}

// usualLocked is the model for a request that names none Saya has.
func (e *Engine) usualLocked(preferred string) (string, error) {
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
		if c := basalt.Choose(e.computer); m.Pack && c.Refuses(m) == "" && e.Packs.Installed(c.Engine, c.Chip) {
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

// namedLocked is the model with this name, or else all whose names begin with it.
func (e *Engine) namedLocked(name string) []string {
	if _, _, ok := e.modelLocked(name); ok {
		return []string{name}
	}
	var match []string
	for _, m := range e.models {
		if strings.HasPrefix(m.ID, name) && m.Error == "" {
			match = append(match, m.ID)
		}
	}
	return match
}

// --- handing out memory

// takeRoom waits for the right to move memory around. Tuning that Saya started
// by itself gives way at once, tuning that the user started between two trials.
func (e *Engine) takeRoom(ctx context.Context) error {
	e.mu.Lock()
	if e.tuning != nil && e.tuning.auto {
		e.tuning.cancel()
	}
	e.wants++
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		e.wants--
		e.mu.Unlock()
	}()
	select {
	case e.room <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (e *Engine) giveRoom() { <-e.room }

// tryRoom takes the room only if it is free right now. Unlike takeRoom it
// never waits and never stops tuning: it is for work that can be put off.
func (e *Engine) tryRoom() bool {
	select {
	case e.room <- struct{}{}:
		return true
	default:
		return false
	}
}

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

// sharedLocked says whether the card at a place in e.devices uses the
// computer's own memory, as a DGX Spark or graphics built into the processor do.
func (e *Engine) sharedLocked(place int) bool {
	if place < 0 {
		return false
	}
	for i, c := range e.computer.Cards {
		if c.Shared && e.cardPlaceLocked(i) == place {
			return true
		}
	}
	return false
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
	// A name that holds no number, such as "CPU", is no card at all. A number
	// past the cards seen now goes to the last card, as before: with built-in
	// graphics beside a real card, llama.cpp calls the real card "Vulkan1"
	// while the list for packs holds it alone, as card0.
	digits := strings.TrimLeft(device, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ")
	n, err := strconv.Atoi(digits)
	if err != nil || n < 0 || len(e.devices) == 0 {
		return -1
	}
	return min(n, len(e.devices)-1)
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
	if e.sharedLocked(card) {
		return e.ramOwedLocked() // its memory is the computer's own: one pool
	}
	promised := 0
	for _, l := range e.leases {
		if e.leaseCardLocked(l) == card {
			promised += l.VRAM
		}
	}
	if promised == 0 {
		return 0
	}
	if card < 0 || card >= len(e.devices) {
		return promised // a card that is not seen now gives nothing back
	}
	d := e.devices[card]
	taken := max(0, d.Total-d.Free-e.oursLocked(card)-e.bases[idOf(d)])
	return max(0, promised-taken)
}

// ramOwedLocked is system memory promised to modules that they have not
// taken yet, in MiB, as owedLocked is for a card: what they took is already
// missing from the free memory. Graphics memory promised on a card that uses
// the computer's own memory is system memory too.
func (e *Engine) ramOwedLocked() int {
	promised := 0
	for _, l := range e.leases {
		promised += l.RAM
		if e.sharedLocked(e.leaseCardLocked(l)) {
			promised += l.VRAM
		}
	}
	if promised == 0 {
		return 0
	}
	return max(0, promised-max(0, e.ramUsedLocked()-e.ramBase))
}

// ramUsedLocked is system memory in use by everything but Saya's models, in MiB.
func (e *Engine) ramUsedLocked() int {
	used := int((e.computer.Memory.Total - min(e.computer.Memory.Available, e.computer.Memory.Total)) >> 20)
	for _, r := range e.running {
		used -= r.host
	}
	return max(0, used)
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

// cpuLeftLocked is system memory in MiB that a model on the processor may
// take: what is not spoken for, but no more than is really free, so that
// memory other programs use makes Saya unload its idle models first.
func (e *Engine) cpuLeftLocked() int {
	total := int(e.computer.Memory.Usable() >> 20)
	free := int(min(e.computer.Memory.Available, e.computer.Memory.Total)>>20) - min(systemSpare, total/4)
	return min(e.ramLeftLocked(), free)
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

// evictWait bounds how long an unload waits for a busy model to finish
// while the room is held: replies have no deadline of their own, and a long
// one would otherwise keep every load and lease waiting.
const evictWait = 30 * time.Second

// evictWithin is evict bounded by evictWait. When the bound runs out the
// model is put back as it was, and the error says it is still answering.
// The caller holds the room.
func (e *Engine) evictWithin(ctx context.Context, r *running, why string) error {
	wait, cancel := context.WithTimeout(ctx, evictWait)
	defer cancel()
	if err := e.evict(wait, r, why); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%s is still answering, so there is no room yet; try again in a moment", r.name)
	}
	return nil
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
			defer e.mu.Unlock()
			if r.state == "gone" {
				return nil // forgotten meanwhile: its memory is free, which is what was asked
			}
			select {
			case <-r.done: // its program ended while it waited
				// Forget it, but still give up: a reply to it is being written,
				// and the caller tries again once that is done.
				e.forgetLocked(r)
				e.noteLocked("problem", "%s stopped unexpectedly. It is loaded again when it is next needed.", r.name)
			default:
				r.state = "ready"
				close(r.gone)
				r.gone = make(chan struct{})
			}
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	r.stop()
	e.mu.Lock()
	e.forgetLocked(r)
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
	if err != nil {
		return err
	}
	e.release(r)
	// The model is loaded either way: a state file that cannot be written
	// only means it is not loaded again by itself after a restart.
	if serr := e.change(func(s *State) error {
		if r.server == nil {
			s.Last = id
		}
		return nil
	}); serr != nil {
		e.problem(fmt.Sprintf("%s is loaded, but Saya could not remember it for the next start: %v.", r.name, serr), serr)
	}
	return nil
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
	return e.holdWith(ctx, id, "")
}

// holdWith is hold for a request of a known kind. The kind is fixed when the
// model is created, before its load begins, so the load sees it; a model
// that is already loaded keeps what it was loaded with.
func (e *Engine) holdWith(ctx context.Context, id, class string) (*running, error) {
	for {
		e.mu.Lock()
		if err := e.ctx.Err(); err != nil {
			e.mu.Unlock()
			return nil, err
		}
		r := e.running[id]
		if r == nil {
			if e.struggling {
				e.mu.Unlock()
				return nil, errors.New("the computer is stalled too badly to load another model right now; it is taken again when the computer is calm")
			}
			m, server, ok := e.modelLocked(id)
			if !ok {
				e.mu.Unlock()
				return nil, fmt.Errorf("there is no model %q", id)
			}
			r = &running{id: id, name: m.Name, server: server, class: class, state: "loading", ready: make(chan struct{}), gone: make(chan struct{}), unloaded: make(chan struct{}), used: time.Now()}
			e.running[id] = r
			e.starts.Add(1)
			go func() {
				defer e.starts.Done()
				e.start(r, m)
			}()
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
		r.reload = time.Since(begin)
		r.used = time.Now()
		r.loaded = r.used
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
		e.ended(r)
	case <-r.unloaded:
	case <-e.ctx.Done():
	}
}

// ended forgets a ready model whose program has ended by itself, so that the
// next request loads it again. A model being unloaded is left to evict.
func (e *Engine) ended(r *running) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if r.state == "ready" && e.running[r.id] == r {
		e.forgetLocked(r)
		e.noteLocked("problem", "%s stopped unexpectedly. It is loaded again when it is next needed.", r.name)
	}
}

// forgetLocked takes a model off the list and wakes everyone waiting for it.
func (e *Engine) forgetLocked(r *running) {
	if e.running[r.id] == r {
		delete(e.running, r.id)
		e.dropPrefixesLocked(r.id) // what its engine remembered went with it
	}
	if r.state == "gone" {
		return
	}
	r.state = "gone"
	close(r.gone)
	close(r.unloaded)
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
		// last. When the engine itself failed, no other pack is worth a try; but
		// an engine that has loaded a model here runs here, and only this file
		// is set aside.
		switch kind := loadKind(err); {
		case kind == "file":
			e.markUnfit(m, err)
		case kind == "engine" && m.Pack && e.engineFault(e.choice().Engine):
			e.setPackFault(err)
		case kind == "engine":
			e.markUnfit(m, err)
		}
		if e.pin(m.ID) != "" {
			return fmt.Errorf("pinned engine failed: %w. Select Automatic in Models to allow fallback", err)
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

var errNonsense = errors.New("startup recall check failed twice")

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
	engine := e.engineOfLocked(m)
	e.mu.Unlock()
	if proven {
		return nil
	}
	ask := func(prompt string, tokens int, limit time.Duration) (llama.Reply, error) {
		ctx, cancel := context.WithTimeout(e.ctx, limit)
		defer cancel()
		return p.Ask(ctx, prompt, tokens, false)
	}
	for _, words := range []int{230, 600} {
		for attempt, code := range []string{"7491", "3862"} {
			// Use a fresh passage of the same length so the second attempt
			// exercises the same context range without replaying a greedy miss.
			prompt := "Remember this: the harbour code is " + code + ".\n\n" +
				passage(int64(words+attempt), words) + "\n\nWhat is the harbour code? Reply with only the number."
			tokens := 400
			if attempt > 0 {
				tokens = 1024
			}
			a, err := ask(prompt, tokens, answerLimit)
			if errors.Is(err, context.DeadlineExceeded) && e.ctx.Err() == nil {
				a, err = ask(prompt, tokens, answerLonger)
			}
			e.recordCheck(m.ID, engine, code, strings.TrimSpace(a.Text), words, attempt, err)
			if errors.Is(err, context.DeadlineExceeded) && e.ctx.Err() == nil {
				return errTooSlow
			}
			if err != nil {
				if e.ctx.Err() != nil || errors.Is(err, context.Canceled) || !lostEngine(err) {
					return err
				}
				// The engine runs on this computer, so a broken connection to it
				// is the engine stopping, not the internet: said as a network
				// problem, the user would be told to check their connection.
				return fault.Newf(fault.Engine, "it stopped while answering the test questions: %w", err)
			}
			e.noteWrote(a.Wrote) // the question was answered; its tokens are part of the run
			if says(a.Text, code) {
				break
			}
			reason := "the final answer did not contain the requested code"
			if strings.TrimSpace(a.Text) == "" {
				reason = "the engine returned no final answer"
			}
			if attempt > 0 {
				return fmt.Errorf("%w (%d-word passage): %s. Choose Try again to repeat the check", errNonsense, words, reason)
			}
			e.note("note", "%s: %s on the %d-word check. Retrying with a new passage.", m.Name, reason, words)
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
	if pin := e.pin(m.ID); pin != "" && (recipe.Build != pin || !e.installed(pin)) {
		return recipe, nil, errors.New("the pinned build is unavailable. Select Automatic in Models")
	}
	if recipe.Build == "" {
		if m.Pack {
			return recipe, nil, fmt.Errorf("%s is not set up yet", engineName(e.choice().Engine))
		}
		return recipe, nil, errors.New("llama.cpp is not set up yet")
	}
	e.specOn(&recipe, m, r.id, r.class)
	proc, err := e.launch(e.ctx, m, recipe, r)
	if err != nil && tuned && e.ctx.Err() == nil {
		// The safe settings carry no guessing ahead on purpose: if guessing
		// was what kept the tuned settings from starting, trying it again
		// here would only fail the same way.
		e.note("problem", "%s did not start with its tuned settings (%v). Trying the safe ones.", m.Name, err)
		recipe = e.plain(m)
		proc, err = e.launch(e.ctx, m, recipe, r)
	}
	if err != nil && guesses(recipe) && e.ctx.Err() == nil {
		// A request's kind can add a helper for guessing ahead, which takes
		// memory and must suit the model: a load that fails with it is tried
		// once without it.
		e.note("problem", "%s did not start while guessing ahead (%v). Trying without it.", m.Name, err)
		recipe.Draft, recipe.DraftN = "", 0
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

// lostEngine says whether an error is a broken connection to an engine on
// this computer: refused, reset, or cut off in the middle of a reply. Any
// other error keeps the kind it already has.
func lostEngine(err error) bool {
	if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" && op.Addr != nil {
		host, _, err := net.SplitHostPort(op.Addr.String())
		if ip := net.ParseIP(host); err == nil && (host == "localhost" || ip != nil && ip.IsLoopback()) {
			return true
		}
	}
	return false
}

// guesses says whether a recipe names a way to guess ahead, such as a helper model.
func guesses(r llama.Recipe) bool {
	return r.Draft != "" && r.Draft != "off" && r.Draft != llama.DraftOwn
}

// needMiB is the memory a model takes when it loads with a recipe: its
// weights and a tenth more, the engine's own room, and the helper model for
// guessing ahead when one is loaded beside a GGUF file.
func needMiB(m library.Model, rec llama.Recipe) int {
	need := int(m.Info.Weights()>>20)*11/10 + 1024
	if rec.Draft == "dflash2" && m.Draft != "" && !m.Pack {
		if st, err := os.Stat(m.Draft); err == nil {
			need += int(st.Size() >> 20)
		}
	}
	return need
}

// launch makes room and starts a model once. The caller holds the room.
func (e *Engine) launch(ctx context.Context, m library.Model, recipe llama.Recipe, r *running) (*llama.Process, error) {
	need := needMiB(m, recipe)
	for {
		if err := e.refreshCards(ctx, m.Pack || m.Runner != ""); err != nil {
			return nil, err
		}
		e.mu.Lock()
		left := e.cpuLeftLocked()
		if len(e.devices) > 0 {
			left = -cardSpare
			for i, d := range e.devices {
				left += d.Free - e.owedLocked(i)
			}
		}
		other := e.idleLocked(m.ID, -1, false)
		if left >= need || other == nil {
			if r != nil {
				r.squeezed = left < need && len(e.devices) > 0 && e.cardsHoldLocked(need)
			}
			e.mu.Unlock()
			break
		}
		e.mu.Unlock()
		// Bounded: the room is held, and a request that slipped in after
		// the idle check could keep this model busy for a long time.
		if err := e.evictWithin(ctx, other, "to make room for "+m.Name); err != nil {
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
		if card >= len(e.computer.Cards) {
			return 0, int(e.computer.Memory.Available >> 20)
		}
		return int(e.computer.Cards[card].Free >> 20), int(e.computer.Memory.Available >> 20)
	}
	c := e.choice()
	if c.Engine != recipe.Build {
		return nil, fmt.Errorf("%s does not fit this computer", engineName(recipe.Build))
	}
	card, reserve, name, err := func() (machine.Card, int, string, error) {
		e.mu.Lock()
		defer e.mu.Unlock()
		if c.Card < 0 || c.Card >= len(e.computer.Cards) {
			return machine.Card{}, 0, "", errors.New("the graphics card is not seen any more")
		}
		card, place := e.computer.Cards[c.Card], e.cardPlaceLocked(c.Card)
		reserve, name := 0, "card"
		if place >= 0 && place < len(e.devices) {
			reserve, name = e.owedLocked(place), e.devices[place].ID
		}
		return card, reserve, name, nil
	}()
	if err != nil {
		return nil, err
	}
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
		if place := e.placeLocked(d.ID); len(e.devices) > 0 && place >= 0 {
			reserve = e.owedLocked(place)
		}
		out = append(out, llama.Share{Device: d.ID, Reserve: reserve})
	}
	return out, nil
}

// goalFor is the goal the settings work toward: the user's own goal, unless
// the mode works toward another one.
func goalFor(s Settings) string {
	if p := policyFor(s.Mode); p.goal != "" {
		return p.goal
	}
	return s.Goal
}

// goalLocked is goalFor for the settings of now. The caller holds the lock.
func (e *Engine) goalLocked() string {
	return goalFor(e.state.Settings)
}

// plain is the starting recipe, before anything was measured, for the
// settings of now.
func (e *Engine) plain(m library.Model) llama.Recipe {
	e.mu.Lock()
	s := e.state.Settings
	e.mu.Unlock()
	return e.plainWith(m, s)
}

// plainWith is the starting recipe for the settings given. Tuning builds its
// start from the settings of its start, not from whatever the settings become
// by the time it measures: see Tune.
func (e *Engine) plainWith(m library.Model, s Settings) llama.Recipe {
	build := e.build()
	if m.Pack {
		build = e.packEngine()
	} else if m.Runner != "" {
		build = m.Runner
	} else if pin := e.pin(m.ID); pin != "" && slices.Contains(e.suitable(), pin) && e.Runtime.Installed(pin) {
		build = pin
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	p := policyFor(s.Mode)
	goal := goalFor(s)
	big := len(e.devices) > 0 && e.devices[0].Total >= 7000
	if p.long {
		big = true // quality keeps conversations long even on a small card
	}
	r := llama.Recipe{Build: build}
	r.Context, r.Slots = goalSize(goal, big)
	if s.Context > 0 {
		r.Context = s.Context
	}
	if p.slots > 0 && p.slots < r.Slots {
		r.Slots = p.slots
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
	return "answers/" + e.fileOfLocked(m) + "/" + e.provenOnLocked(e.engineOfLocked(m))
}

// provenOnLocked is the end of a passed check's name: the engine and its
// version, the card it runs on, the card's driver and the kernel.
func (e *Engine) provenOnLocked(engine string) string {
	var card machine.Card
	if c := basalt.Choose(e.computer); engine == "strata" {
		card, _ = strataCard(e.computer)
	} else if engine != "" && engine == c.Engine && c.Card >= 0 {
		card = e.computer.Cards[c.Card]
	}
	return strings.Join([]string{engine + "-" + e.engineVersion(engine), card.PCIID, card.Name, card.Arch, card.Driver, e.computer.OS.Kernel}, "/")
}

// loadedHereLocked says whether an engine has loaded a model here and passed
// its answer check, with this version, card, driver and kernel. Such an engine
// runs on this computer, so when it later stops while one model starts, that
// model is at fault, not the engine.
func (e *Engine) loadedHereLocked(engine string) bool {
	if engine == "" {
		return false
	}
	on := "/" + e.provenOnLocked(engine)
	for key, ok := range e.state.Proven {
		if ok && strings.HasPrefix(key, "answers/") && strings.HasSuffix(key, on) {
			return true
		}
	}
	return false
}

// engineFault says whether a start that failed with an engine fault counts
// against the engine itself: only while it has never loaded a model here.
func (e *Engine) engineFault(engine string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return !e.loadedHereLocked(engine)
}

// migrateLocked moves what was kept under this computer's old fingerprint to
// its new one, so that a change in how the fingerprint is made loses nothing.
func (e *Engine) migrateLocked() bool {
	now, moved := e.computer.Fingerprint(), false
	for _, old := range e.computer.OldFingerprints() {
		if old == now {
			continue
		}
		inside := func(key string) (string, bool) {
			if !strings.Contains(key, "/"+old+"/") {
				return "", false
			}
			return strings.Replace(key, "/"+old+"/", "/"+now+"/", 1), true
		}
		prefix := func(key string) (string, bool) {
			rest, ok := strings.CutPrefix(key, old+"/")
			return now + "/" + rest, ok
		}
		moved = rekey(e.state.Tuned, inside) || moved
		moved = rekey(e.state.Unfit, prefix) || moved
		moved = rekey(e.state.PackFault, prefix) || moved
	}
	return moved
}

// rekey moves the entries that rename gives a new key. The keys are listed
// first and moved after, because keys added to a map while ranging over it
// may or may not be visited. An entry already kept under the new key is the
// newer one, so it stays and the old entry is only dropped.
func rekey[V any](m map[string]V, rename func(string) (string, bool)) bool {
	moved := false
	for _, key := range slices.Collect(maps.Keys(m)) {
		to, ok := rename(key)
		if !ok || to == key {
			continue
		}
		if _, had := m[to]; !had {
			m[to] = m[key]
		}
		delete(m, key)
		moved = true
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
	version := e.Runtime.Version()
	if m.Pack {
		version = e.Packs.Version(basalt.Choose(e.computer).Engine)
	} else if m.Runner != "" {
		version = m.Runner + e.strata().Info().Version
	}
	// The mode is part of the key because it changes the recipe, so a new mode
	// tunes again. An unset mode is left out rather than written as an empty
	// part, so a record kept before modes existed still matches the auto mode.
	parts := []string{m.ID, fmt.Sprint(m.Info.Size), e.computer.Fingerprint(), e.state.Settings.Goal}
	if mode := e.state.Settings.Mode; mode != "" {
		parts = append(parts, mode)
	}
	return strings.Join(append(parts, version), "/")
}

// recipe is the tuned one when there is one, with the user's own choices on top.
func (e *Engine) recipe(m library.Model) (r llama.Recipe, tuned bool) {
	r = e.plain(m)
	e.mu.Lock()
	rec, ok := e.state.Tuned[e.tuneKeyLocked(m)]
	e.mu.Unlock()
	if pin := e.pin(m.ID); ok && (pin == "" || rec.Best.Build == pin) && e.installed(rec.Best.Build) {
		best := rec.Best
		best.Context, best.Slots, best.Images = r.Context, r.Slots, r.Images
		if best.Draft == "" && len(rec.Trials) > 0 {
			// A tuning that ran to the end lists its trials, and it tried every
			// way this file can guess ahead: an empty choice means it kept none.
			// A record from a tuning that stopped early lists none and decided
			// nothing. The file keeps the empty value, so older Saya reads it too.
			best.Draft = llama.DraftOwn
		}
		return best, true
	}
	return r, false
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

// autoTuneQuiet is how long nobody must have asked anything before tuning
// starts by itself, after 0, 1, 2 and 3 or more tunings that gave way.
var autoTuneQuiet = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour}

// moduleQuiet is how long after a module's last request Saya does not tune by itself.
const moduleQuiet = 5 * time.Minute

// ownDisk is how long after Saya's own disk work a busy disk still counts as
// its doing: the kernel's ten second average needs that long to fall.
const ownDisk = time.Minute

// housekeeping runs every few seconds.
func (e *Engine) housekeeping() {
	now := time.Now()
	e.saveSpec(now, false)         // what the answers taught, at most every 30 seconds
	st := stallsNow(pressureNow()) // reading the kernel's files must not hold the lock
	cards := powerReading()        // nor reading the cards' sensors
	watts := 0.0
	for _, c := range cards {
		watts += c.PowerW
	}
	e.drewNow(now, watts)
	stalled := st.Memory
	var over []string
	e.mu.Lock()
	for _, l := range e.leases {
		if !l.Until.IsZero() && now.After(l.Until) {
			over = append(over, l.ID)
		}
	}
	var sleepy string
	s := e.state.Settings
	if p := policyFor(s.Mode); p.sleep != 0 {
		s.SleepAfter = p.sleep // the mode decides; negative never unloads
	}
	for _, r := range e.running {
		if s.SleepAfter > 0 && r.state == "ready" && r.busy == 0 && now.Sub(r.used) > time.Duration(s.SleepAfter)*time.Minute {
			sleepy = r.id
		}
	}
	grow := false
	for _, r := range e.running {
		grow = grow || (r.squeezed && r.busy == 0 && r.state == "ready" && now.Sub(e.grew) > 10*time.Minute)
	}
	// A critical computer gets a streak: the same number of readings in a row
	// turns the refusal on and turns it off again, so the engine does not
	// flicker at the edge of the limit. Recovery is gradual: the calm has to
	// hold before requests are taken again.
	if st.Critical {
		e.critCalm, e.critStreak = 0, e.critStreak+1
	} else {
		e.critStreak, e.critCalm = 0, e.critCalm+1
	}
	if e.critStreak >= pressureLimits.CritTicks {
		e.struggling = true
		e.critCalm = 0
	} else if e.struggling && e.critCalm >= pressureLimits.CritTicks {
		e.struggling = false
	}
	struggle := e.struggling
	tune := ""
	stop := e.tuning != nil && e.tuning.auto && stalled
	quiet := autoTuneQuiet[min(e.tuneMisses, len(autoTuneQuiet)-1)]
	idle := !stalled && !st.Excessive && e.tuning == nil && e.wants == 0 && !e.warming && len(e.leases) == 0 && now.Sub(e.last) > quiet && now.Sub(e.asked) > moduleQuiet && len(e.jobs) == 0
	if s.AutoTune && idle {
		for _, r := range e.running {
			if r.server != nil || r.state != "ready" || r.busy > 0 || r.squeezed {
				continue
			}
			if m := r.model; !m.Info.Embedding && m.Runner == "" && m.ID == r.id {
				if e.tuneDueLocked(m, now) {
					tune = r.id
				}
			}
		}
	}
	// Tell the user once when waiting for a calm computer begins and ends.
	if note := s.AutoTune && stalled != e.waiting; note {
		e.waiting = stalled
		if stalled {
			e.noteLocked("note", "The computer is stalled waiting for memory, so tuning waits until it is calm again.")
		} else {
			e.noteLocked("note", "The computer is calm again, so tuning can start.")
		}
	}
	// Loading a model or a download keeps the disk busy, and the kernel's
	// numbers stay high for a while after it. That is not worth a warning.
	// Tuning loads the model again for every step, so it says so once.
	// Any other stall is told at most once an hour.
	own := e.tuning != nil || e.warming || len(e.jobs) > 0
	for _, r := range e.running {
		own = own || r.state == "loading" || now.Sub(r.loaded) < ownDisk
	}
	if own {
		e.ownDisk = now
	}
	switch t := e.tuning; {
	case !st.Disk:
	case t != nil && !t.toldDisk:
		t.toldDisk = true
		what := "tries different settings"
		if t.update {
			what = "tests the new version"
		}
		e.noteLocked("note", "The disk is busy because Saya loads the model again and again while it %s. This is normal.", what)
	case now.Sub(e.toldDisk) > time.Hour && now.Sub(e.ownDisk) >= ownDisk:
		e.toldDisk = now
		e.noteLocked("note", "The disk is very busy, but not because Saya is loading a model. Models may load or answer more slowly until it is calm.")
	}
	if struggle != e.toldStruggle {
		e.toldStruggle = struggle
		if struggle {
			e.noteLocked("problem", "The computer is stalled so badly that Saya refuses new models and memory promises until it is calm again.")
		} else {
			e.noteLocked("note", "The computer is calm enough again, so Saya is taking requests.")
		}
	}
	// While programs wait for memory, concurrency comes down: one idle model
	// goes per pass, the one used longest ago, so that replies never hurry.
	// The only model stays: the next question would just load it again.
	var free string
	if st.Short {
		loaded := 0
		for _, r := range e.running {
			if r.state == "ready" || r.state == "loading" {
				loaded++
			}
			if r.state == "ready" && r.busy == 0 && (e.tuning == nil || e.tuning.model != r.id) {
				if free == "" || r.used.Before(e.running[free].used) {
					free = r.id
				}
			}
		}
		if loaded < 2 {
			free = ""
		}
	}
	e.mu.Unlock()
	for _, id := range over {
		e.EndLease(id, "")
	}
	if grow && len(over) == 0 && !struggle { // ending a lease grows models already
		e.mu.Lock()
		e.grew = now
		e.mu.Unlock()
		go e.grow()
	}
	if stop {
		e.CancelTuning() // a computer struggling for memory is not measured on
	}
	if tune != "" {
		e.Tune(tune, true)
	} else {
		id, why := free, "because programs are waiting for memory and Saya keeps fewer models loaded"
		if id == "" {
			id, why = sleepy, "because nobody used it for a while"
		}
		// The room is only tried, never waited for: a load holds it through its
		// test questions, which can take many minutes, and this loop also ends
		// leases and watches memory pressure. A busy room means the next pass
		// tries again.
		if id != "" && e.tryRoom() {
			e.mu.Lock()
			r, idle := e.running[id], false
			if r != nil {
				idle = r.busy == 0 // hold and release change busy under this lock
			}
			e.mu.Unlock()
			if idle {
				// A reply that slips in can keep the model busy for a long
				// time, and replies have no deadline of their own, so the
				// wait is bounded as in Unload. This runs on the engine's
				// own loop, which must not freeze: when the bound runs out
				// evict puts the model back and the next pass tries again.
				e.evictWithin(e.ctx, r, why)
			}
			e.giveRoom()
		}
	}
	e.updateTick(now, idle)
	e.warmTick(now) // the computer is calm: load ahead what was used last, if it fits
	e.checkLinks()
}
