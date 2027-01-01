package saya

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"dollhouse/engine/internal/basalt"
	"dollhouse/engine/internal/fault"
	"dollhouse/engine/internal/library"
	"dollhouse/engine/internal/llama"
	"dollhouse/engine/internal/machine"
)

// Job is a download or installation the GUI can follow.
type Job struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Step   string `json:"step,omitempty"`
	Done   uint64 `json:"done"`
	Total  uint64 `json:"total"`
	Speed  uint64 `json:"speed"` // bytes per second
	cancel context.CancelFunc
	at     time.Time
	from   uint64
}

func (e *Engine) startJob(id, title string, total uint64) (context.Context, *Job, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.jobs[id] != nil {
		return nil, nil, errors.New("this is already being done")
	}
	ctx, cancel := context.WithCancel(e.ctx)
	j := &Job{ID: id, Title: title, Total: total, cancel: cancel, at: time.Now()}
	e.jobs[id] = j
	return ctx, j, nil
}

func (e *Engine) progress(j *Job, done uint64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if span := time.Since(j.at); span > time.Second {
		if done >= j.from {
			j.Speed = uint64(float64(done-j.from) / span.Seconds())
		}
		j.at, j.from = time.Now(), done
	}
	j.Done = done
}

func (e *Engine) endJob(j *Job, err error, good string) {
	j.cancel()
	e.mu.Lock()
	delete(e.jobs, j.ID)
	switch {
	case err == nil:
		e.noteLocked("ok", "%s", good)
	case errors.Is(err, context.Canceled):
		e.noteLocked("note", "%s was stopped. It carries on from there next time.", j.Title)
	default:
		e.problemLocked(fmt.Sprintf("%s failed: %v.", j.Title, err), err)
	}
	e.mu.Unlock()
}

// CancelJob stops a download.
func (e *Engine) CancelJob(id string) {
	e.mu.Lock()
	if j := e.jobs[id]; j != nil {
		j.cancel()
	}
	e.mu.Unlock()
}

// Setup installs what suits this computer: Basalt or Caldera when one of them
// fits the card, and llama.cpp for everything they cannot run. from may be a
// folder that already holds the files.
func (e *Engine) Setup(from string) error {
	c := e.choice()
	e.mu.Lock()
	computer := e.computer
	e.mu.Unlock()
	packs := c.Engine != "" && !e.Packs.Installed(c.Engine, c.Chip)
	var builds []llama.Build
	var total uint64
	suits := e.suitable()
	for _, id := range suits {
		b, ok := e.Runtime.BuildByID(id)
		switch {
		case !ok:
		case e.Runtime.Installed(id):
			// It may have stopped working since, for example when a driver library went missing.
			if _, err := e.Runtime.Devices(e.ctx, id); err != nil && e.ctx.Err() == nil {
				e.setAside(b, err)
			}
		default:
			builds = append(builds, b)
			total += b.Size()
		}
	}
	if b, ok := e.Runtime.BuildByID("cuda13"); ok && packs && c.Engine == basalt.Basalt && computer.OS.Arch == b.Arch &&
		!slices.Contains(suits, b.ID) && !e.Runtime.Installed(b.ID) {
		// Basalt takes NVIDIA's libraries from the CUDA 13 build, also when
		// llama.cpp itself uses another build here.
		builds = append(builds, b)
		total += b.Size()
	}
	if packs {
		total += e.Packs.Size(c.Engine, computer, c.Card)
	} else if len(builds) == 0 {
		return nil
	}
	ctx, j, err := e.startJob("setup", "Setting up the engine", total)
	if err != nil {
		return err
	}
	step := func(s string) {
		e.mu.Lock()
		j.Step = s
		e.mu.Unlock()
	}
	var before uint64
	var first error
	for i, b := range builds { // first, because Basalt uses NVIDIA's libraries from it
		step("Getting llama.cpp for " + b.Name)
		e.Runtime.Restore(b.ID) // set aside earlier, and worth another try
		err = e.Runtime.Install(ctx, b, from, func(n uint64) { e.progress(j, before+n) })
		if err == nil && slices.Contains(suits, b.ID) { // one only there for Basalt's libraries is not run
			if _, err = e.Runtime.Devices(ctx, b.ID); err != nil && ctx.Err() == nil { // does it run at all?
				e.Runtime.SetAside(b.ID)
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				first = ctx.Err()
				break
			}
			if i == 0 {
				first = err
			}
			// The second build is only there to be compared with the first.
			e.note("note", "%s is left out: %v.", b.Name, err)
		}
		before += b.Size()
	}
	if first != nil && ctx.Err() == nil && !carriesOn(first) && e.build() != "" {
		// The best build does not run here and was set aside, but another
		// build does: that is a working setup. A download that failed is
		// different, and the setup carries on with it next time.
		first = nil
	}
	if packs && ctx.Err() == nil {
		log := filepath.Join(e.Home.Logs(), c.Engine+".setup.log")
		err = e.Packs.Install(ctx, c.Engine, computer, c.Card, from, log, func(s string, n uint64) { step(s); e.progress(j, before+n) })
		switch {
		case ctx.Err() != nil:
			first = ctx.Err()
		case fault.Of(err) == fault.Engine:
			// Its files are in place but it does not work here, so llama.cpp takes over.
			e.setPackFault(err)
			e.problem(basalt.Name(c.Engine)+" does not run on this computer, so Saya uses llama.cpp instead.", err)
		case err != nil:
			// A download or a missing program: nothing is wrong with the engine,
			// so the setup stops here and carries on next time.
			first = err
		default:
			first = nil // the better engine works, so a missing last resort does not matter now
			e.clearPackFault()
		}
	}
	if first != nil && ctx.Err() == nil && e.packEngine() != "" {
		first = nil // Basalt or Caldera is ready, so a missing last resort does not matter now
	}
	if first == nil {
		first = e.refreshDevices(ctx)
	}
	e.keepPins()
	good := "The engine is set up."
	if n := e.packEngine(); n != "" {
		good = basalt.Name(n) + " is set up, with llama.cpp as the last resort."
	}
	e.endJob(j, first, good)
	return first
}

// setAside moves a llama.cpp build that does not run here out of the way, so
// that it is not used. The next setup tries it again without a new download.
func (e *Engine) setAside(b llama.Build, err error) {
	if e.Runtime.SetAside(b.ID) == nil {
		e.note("note", "llama.cpp for %s does not run here, so Saya does not use it for now: %v.", b.Name, err)
	}
}

// Offer is what Saya would get for this computer.
type Offer struct {
	Engine string `json:"engine"` // "basalt", "caldera", "strata" or "llama"
	library.Advice
}

// roomLocked is the memory that one card, or llama.cpp with all cards, can use.
// Built-in graphics count for llama.cpp only when there is no other card and
// memory was set aside for them in the BIOS, as on a Ryzen AI Max; those that
// share the system's memory are left out, as before.
func (e *Engine) roomLocked(card int) library.Room {
	r := library.Room{RAM: e.computer.Memory.Usable()}
	real := slices.ContainsFunc(e.computer.Cards, func(k machine.Card) bool { return k.Problem == "" && !k.Integrated })
	for i, k := range e.computer.Cards {
		if card == i || (card < 0 && k.Problem == "" && (!k.Integrated || !real && !k.Shared)) {
			r.Card += k.Memory
			r.Shared = r.Shared || k.Shared
		}
	}
	return r
}

// contextLocked is how long conversations are before anything was tuned.
func (e *Engine) contextLocked() int {
	if e.roomLocked(-1).Card < 7<<30 {
		return 8192
	}
	return 65536
}

// offerLocked picks the best version of a known model that runs well in the
// memory there is: a pack when Basalt or Caldera can run it, then Strata, then
// a GGUF file. When none runs well it says so.
func (e *Engine) offerLocked(x library.Entry) Offer {
	c, context := basalt.Choose(e.computer), e.contextLocked()
	made := false // is there a pack for this engine and card at all?
	broken := e.packFaultLocked()
	if c.Engine != "" && broken == "" {
		made = slices.ContainsFunc(x.Packs, func(v library.Variant) bool { return v.RunsOn(c.Engine, c.Chip) })
		room := e.roomLocked(c.Card)
		if v := x.Pack(c.Engine, c.Chip, room, context, e.unfitLocked(c.Engine)); v != nil {
			a := x.RatePack(*v, room, context)
			a.Why = basalt.Name(c.Engine) + " is the fastest engine for your card, and this is the best size for it. " + a.Why
			return Offer{c.Engine, a}
		}
	}
	strata, there := Offer{}, false
	if x.ID == strataFamily && !slices.Contains(e.unfitLocked("strata"), "strata") {
		strata, there = e.strataOfferLocked()
	}
	if there && strata.Fit == library.Good {
		return strata
	}
	o := Offer{"llama", x.Advise(e.roomLocked(-1), context)}
	if there && o.Fit != library.Good {
		return strata
	}
	if c.Engine != "" && broken == "" && o.Fit != library.None {
		why := " cannot run this model on your card"
		if made {
			why = " has no size of this model that fits this computer"
		}
		o.Why = basalt.Name(c.Engine) + why + ", so llama.cpp does. " + o.Why
	}
	return o
}

// Get downloads one size of a known model, with its helper files.
func (e *Engine) Get(entryID, variant string) (string, error) {
	i := slices.IndexFunc(library.Catalog(), func(x library.Entry) bool { return x.ID == entryID })
	if i < 0 {
		return "", errors.New("Saya does not know that model")
	}
	entry := library.Catalog()[i]
	if strings.HasPrefix(variant, "Strata ") {
		return e.getStrata()
	}
	repo, revision, size := entry.Repo, entry.Revision, library.Variant{}
	files := slices.Clone(entry.Extras)
	if v := slices.IndexFunc(entry.Variants, func(x library.Variant) bool { return x.Name == variant }); v >= 0 {
		size = entry.Variants[v]
		e.mu.Lock()
		a := entry.Rate(size, e.roomLocked(-1), e.contextLocked())
		e.mu.Unlock()
		if a.Fit == library.None {
			return "", errors.New("this version does not fit this computer. " + strings.TrimSuffix(a.Why, "."))
		}
	} else {
		c := e.choice()
		v := slices.IndexFunc(entry.Packs, func(x library.Variant) bool { return x.Name == variant && x.RunsOn(c.Engine, c.Chip) })
		if v < 0 {
			return "", errors.New("that size does not exist for this computer")
		}
		size, files = entry.Packs[v], nil // a pack has everything in one file
		e.mu.Lock()
		a := entry.RatePack(size, e.roomLocked(c.Card), e.contextLocked())
		e.mu.Unlock()
		if a.Fit == library.None {
			return "", errors.New("this version does not fit this computer. " + strings.TrimSuffix(a.Why, "."))
		}
		repo, revision = size.Repo, size.Revision
	}
	files = append(files, size.Files...) // the model last: it only shows up when complete
	folder := filepath.Join(e.Home.Models(), repo)
	var total, have uint64
	for _, f := range files {
		total += f.Size
		if st, err := os.Stat(filepath.Join(folder, f.Path)); err == nil && uint64(st.Size()) == f.Size {
			have += f.Size
		} else if st, err := os.Stat(filepath.Join(folder, f.Path) + ".part"); err == nil && st.Size() > 0 {
			have += min(uint64(st.Size()), f.Size) // what an earlier try left carries on
		}
	}
	e.mu.Lock()
	free := e.computer.Disk.Free
	e.mu.Unlock()
	if need := total - have; free > 0 && need+(2<<30) > free {
		err := noRoom(free, need)
		e.problem("", err)
		return "", err
	}
	ctx, j, err := e.startJob("get-"+entryID, "Getting "+entry.Name, total)
	if err != nil {
		return "", err
	}
	var before uint64
	for _, f := range files {
		dest := filepath.Join(folder, f.Path)
		if st, serr := os.Stat(dest); serr == nil && uint64(st.Size()) == f.Size {
			// A file of the right size that came another way is checked once.
			if !e.verified(dest, st) {
				e.mu.Lock()
				j.Step = "Checking " + filepath.Base(dest)
				e.mu.Unlock()
				err = checkFile(ctx, dest, f.SHA256, func(n uint64) { e.progress(j, before+n) })
				if ctx.Err() != nil {
					err = ctx.Err()
					break
				}
				if fault.Of(err) == fault.Fingerprint {
					e.note("note", "%s is not the expected file, so Saya gets it again.", filepath.Base(dest))
					os.Remove(dest)
					err = nil
				} else if err != nil {
					break
				} else {
					e.markVerified(dest)
				}
			}
			if _, serr := os.Stat(dest); serr == nil {
				before += f.Size
				continue
			}
		}
		address := "https://huggingface.co/" + repo + "/resolve/" + revision + "/" + f.Path
		if err = llama.Fetch(ctx, address, dest, f.Size, f.SHA256, func(n uint64) { e.progress(j, before+n) }); err != nil {
			break
		}
		e.markVerified(dest) // Fetch checked it
		before += f.Size
	}
	if err == nil {
		e.Rescan()
	}
	e.endJob(j, err, entry.Name+" is here.")
	if err != nil {
		return "", err
	}
	main := filepath.Join(folder, size.Files[0].Path)
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, m := range e.models {
		if m.Path == main {
			if m.Error != "" {
				return "", errors.New(m.Error)
			}
			return m.ID, nil
		}
	}
	return "", errors.New("the model was downloaded but not found")
}

// verified says whether a file was checked against its fingerprint and has not changed since.
func (e *Engine) verified(path string, st os.FileInfo) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.state.Verified[path] == stamp(st)
}

// markVerified remembers that a file has the expected fingerprint, by its size and time.
func (e *Engine) markVerified(path string) {
	st, err := os.Stat(path)
	if err != nil {
		return
	}
	e.change(func(s *State) error {
		if s.Verified == nil {
			s.Verified = map[string]string{}
		}
		s.Verified[path] = stamp(st)
		return nil
	})
}

func stamp(st os.FileInfo) string { return fmt.Sprint(st.Size(), " ", st.ModTime().UnixNano()) }

// checkFile compares a file with its fingerprint.
func checkFile(ctx context.Context, path, sha string, progress func(uint64)) error {
	f, err := os.Open(path)
	if err != nil {
		return fault.Sort(err)
	}
	defer f.Close()
	sum := sha256.New()
	buf := make([]byte, 4<<20)
	var done uint64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := f.Read(buf)
		sum.Write(buf[:n])
		done += uint64(n)
		progress(done)
		if err == io.EOF {
			break
		}
		if err != nil {
			return fault.Sort(err)
		}
	}
	if hex.EncodeToString(sum.Sum(nil)) != sha {
		return fault.Newf(fault.Fingerprint, "%s is not the expected file", filepath.Base(path))
	}
	return nil
}

// noRoom says that the drive is too full for a download.
func noRoom(free, need uint64) error {
	err := fmt.Errorf("the drive has %.0f GB free and this needs %.0f GB", float64(free)/1e9, float64(need)/1e9)
	return fault.Say(fault.Disk, fmt.Sprintf("The drive has %.0f GB free and this needs %.0f GB. Free some space, then press Try again.", float64(free)/1e9, float64(need)/1e9), err)
}

// carriesOn says whether a failed setup is worth carrying on with next time,
// because nothing is wrong with the engine or the model.
func carriesOn(err error) bool {
	switch fault.Of(err) {
	case fault.Network, fault.Disk, fault.Fingerprint, fault.Permission, fault.Tools:
		return true
	}
	return false
}

// Begin does everything a new computer needs: the engine, a model, and loading
// it. Without a variant Saya picks one. If Basalt or Caldera cannot run the
// model after all, llama.cpp gets its own version of it.
func (e *Engine) Begin(entryID, variant string) error {
	if entryID == "" || variant != "" {
		return e.begin(entryID, variant)
	}
	remember := func(id string) error {
		return e.change(func(s *State) error {
			if s.Unfinished = id; id != "" {
				s.Pending = nil // a new start makes a new plan
			}
			return nil
		})
	}
	if err := remember(entryID); err != nil {
		return err
	}
	err := e.begin(entryID, variant)
	if e.ctx.Err() == nil && !carriesOn(err) { // else Saya was closed or a download failed, and it carries on next time
		remember("")
	}
	return err
}

// askAbove is the size from which Saya asks before it downloads another
// version of a model, because the first one did not work here.
const askAbove = 20_000_000_000

// Pending is a large download that waits for the user's yes.
type Pending struct {
	Entry    string `json:"entry"`
	Name     string `json:"name"`
	Variant  string `json:"variant"`
	Engine   string `json:"engine"`
	Download uint64 `json:"download"` // bytes still to get
	Why      string `json:"why"`      // what did not work
}

// asksFirst says whether the next download is so large that the user decides,
// and then keeps the question. One that the drive has no room for is not
// asked about: that is refused anyway, with what to do about it.
func (e *Engine) asksFirst(entry library.Entry, o Offer, failed error) bool {
	left := o.Download
	repo, files := entry.Repo, []library.File(nil)
	for i, v := range append(slices.Clone(entry.Packs), entry.Variants...) {
		if pack := i < len(entry.Packs); v.Name == o.Variant && pack == (o.Engine == basalt.Basalt || o.Engine == basalt.Caldera) {
			files = v.Files
			if pack {
				repo = v.Repo
			}
			break
		}
	}
	for _, f := range files {
		p := filepath.Join(e.Home.Models(), repo, f.Path)
		for _, x := range []string{p, p + ".part"} {
			if st, err := os.Stat(x); err == nil {
				left -= min(left, f.Size, uint64(st.Size()))
				break
			}
		}
	}
	e.mu.Lock()
	free := e.computer.Disk.Free
	e.mu.Unlock()
	if left < askAbove || free > 0 && left+(2<<30) > free {
		return false
	}
	p := &Pending{Entry: entry.ID, Name: entry.Name, Variant: o.Variant, Engine: engineName(o.Engine), Download: left, Why: failed.Error()}
	e.change(func(s *State) error { s.Pending = p; return nil })
	e.problem(fmt.Sprintf("%s did not work here (%v). Saya can get %s on %s instead, %.1f GB, and waits for your answer.", entry.Name, failed, o.Variant, p.Engine, float64(left)/1e9), failed)
	return true
}

// AnswerPending gets the download that Saya asked about, or drops it. The
// question stays until the download is done, so that one that was interrupted
// can go on.
func (e *Engine) AnswerPending(yes bool) error {
	e.mu.Lock()
	p := e.state.Pending
	e.mu.Unlock()
	if p == nil {
		return errors.New("there is nothing to answer")
	}
	drop := func() error { return e.change(func(s *State) error { s.Pending = nil; return nil }) }
	if !yes {
		return drop()
	}
	err := e.begin(p.Entry, p.Variant)
	if e.ctx.Err() == nil && !carriesOn(err) && !errors.Is(err, context.Canceled) {
		drop()
	}
	return err
}

func (e *Engine) begin(entryID, variant string) error {
	if err := e.Setup(""); err != nil {
		return err
	}
	if entryID == "" {
		return nil
	}
	i := slices.IndexFunc(library.Catalog(), func(x library.Entry) bool { return x.ID == entryID })
	if i < 0 {
		return errors.New("Saya does not know that model")
	}
	entry := library.Catalog()[i]
	own := variant == ""
	var failed error // what did not work, before another download
	for {
		e.mu.Lock()
		offer := e.offerLocked(entry)
		e.mu.Unlock()
		if own {
			variant = offer.Variant
		}
		if variant == "" {
			err := errors.New(offer.Why)
			e.note("problem", "%s cannot be used: %v", entry.Name, err)
			return err
		}
		if failed != nil && own && e.asksFirst(entry, offer, failed) {
			return nil // the window asks, and the answer carries on
		}
		if failed != nil {
			e.problem(fmt.Sprintf("%s did not work here (%v). Saya now gets %s on %s instead, %.1f GB.", entry.Name, failed, variant, engineName(offer.Engine), float64(offer.Download)/1e9), failed)
		}
		id, err := e.Get(entryID, variant)
		if err != nil && (offer.Engine != "strata" || fault.Of(err) != fault.Engine) {
			return err // only Strata that does not work here is a reason to try something else
		}
		if err == nil {
			err = e.Load(id)
		}
		if err == nil || !own || offer.Engine == "llama" || e.ctx.Err() != nil || e.build() == "" {
			return err
		}
		kind := loadKind(err)
		if kind == "other" {
			return err // nothing says that another download would help
		}
		switch {
		case offer.Engine == "strata":
			e.addUnfit("strata", Unfit{File: "strata", Model: strataID, Name: "Strata", Reason: err.Error(), At: time.Now()}, lastingFailure(err))
		case kind == "engine" && e.engineFault(offer.Engine):
			e.setPackFault(err)
		default: // the file, or an engine that has loaded a model here
			for _, p := range entry.Packs {
				if p.Name == variant {
					e.addUnfit(e.choice().Engine, Unfit{File: p.Files[0].SHA256, Model: id, Name: entry.Name + " " + variant, Reason: err.Error(), At: time.Now()}, lastingFailure(err))
				}
			}
		}
		failed = err
	}
}

// SaveSettings checks and keeps the user's choices, and applies them to loaded models.
func (e *Engine) SaveSettings(s Settings) error {
	if !slices.Contains(Goals, s.Goal) {
		return errors.New("unknown goal")
	}
	if s.Mode != "" && !slices.Contains(Modes, s.Mode) {
		return errors.New("unknown mode")
	}
	if s.EngineUpdates != "" && !slices.Contains(UpdateChoices, s.EngineUpdates) {
		return errors.New("unknown choice for engine updates")
	}
	if s.Context != 0 && (s.Context < 1024 || s.Context > 1<<20) {
		return errors.New("the conversation length must be between 1,024 and 1,048,576")
	}
	s.SleepAfter = min(max(s.SleepAfter, 0), 24*60)
	folders := []string{}
	for _, f := range s.Folders {
		f = strings.TrimSpace(f)
		if rest, ok := strings.CutPrefix(f, "~/"); ok {
			h, _ := os.UserHomeDir()
			f = filepath.Join(h, rest)
		}
		if f == "" {
			continue
		}
		if st, err := os.Stat(f); err != nil || !st.IsDir() {
			return fmt.Errorf("there is no folder %s", f)
		}
		folders = append(folders, filepath.Clean(f))
	}
	s.Folders = folders
	if s.NoImages == nil {
		s.NoImages = []string{}
	}
	var old Settings
	err := e.change(func(st *State) error { old = st.Settings; st.Settings = s; return nil })
	if err != nil {
		return err
	}
	e.Rescan()
	if old.Goal != s.Goal || old.Mode != s.Mode || old.Context != s.Context || !slices.Equal(old.NoImages, s.NoImages) {
		go e.restart()
	}
	return nil
}

// restart loads the models again so that new settings count.
func (e *Engine) restart() {
	if e.takeRoom(e.ctx) != nil {
		return
	}
	var again []string
	e.mu.Lock()
	var now []*running
	for _, r := range e.running {
		if r.server == nil && r.state == "ready" {
			now = append(now, r)
		}
	}
	e.mu.Unlock()
	for _, r := range now {
		// A model that is answering is skipped, not waited for: the room is
		// held here, and waiting on each busy model in turn would keep every
		// load and lease waiting. It keeps its old settings until it is next
		// loaded. A reply that slips in after this check is still bounded.
		e.mu.Lock()
		busy := r.busy > 0
		if busy {
			e.noteLocked("note", "%s is answering, so it keeps the old settings until it is next loaded.", r.name)
		}
		e.mu.Unlock()
		if busy {
			continue
		}
		if e.evictWithin(e.ctx, r, "to use the new settings") == nil {
			again = append(again, r.id)
		}
	}
	e.giveRoom()
	for _, id := range again {
		e.Load(id)
	}
}
