package saya

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"dollhouse/engine/internal/llama"
)

// longestLeaseWait is how long, in seconds, a module may wait for a promise
// of memory: long enough for a reply to finish, short enough that a module
// asking cannot keep models from loading for long.
const longestLeaseWait = 300

// lease is memory promised to a module.
type lease struct {
	ID     string    `json:"id"`
	Module string    `json:"module"`
	Card   int       `json:"card"` // position in Engine.devices when it was made, -1 for none
	VRAM   int       `json:"vram"`
	RAM    int       `json:"ram"`
	Until  time.Time `json:"until"` // zero: until it is given back
	on     cardID    // the card it is on, which a new list of cards finds again
}

// cardID tells a card from the others whatever its position in the list:
// the list can come back shorter or in another order, after a driver
// problem for example.
type cardID struct {
	ID, Name string
	Total    int
}

func idOf(d llama.Device) cardID { return cardID{d.ID, d.Name, d.Total} }

// leaseCardLocked is where a promise's card is in the list now, or -1 when
// it is on no card or its card is not seen any more.
func (e *Engine) leaseCardLocked(l *lease) int {
	if l.on == (cardID{}) {
		return l.Card // made with no card, or by hand in a test
	}
	return slices.IndexFunc(e.devices, func(d llama.Device) bool { return idOf(d) == l.on })
}

// Lease promises memory to a module, unloading or shrinking models if it must.
// It waits for replies that are being written, until ctx ends.
func (e *Engine) Lease(ctx context.Context, module string, vram, ram int, ttl time.Duration) (*lease, error) {
	return e.lease(ctx, module, vram, ram, ttl, false)
}

// ModuleLease is Lease when a module asks for itself. A module holds one such
// promise at a time, and never more memory than its tab allows, counting the
// memory Saya holds for it while it is connected.
func (e *Engine) ModuleLease(ctx context.Context, module string, vram, ram int, ttl time.Duration) (*lease, error) {
	return e.lease(ctx, module, vram, ram, ttl, true)
}

func (e *Engine) lease(ctx context.Context, module string, vram, ram int, ttl time.Duration, capped bool) (*lease, error) {
	if vram < 0 || ram < 0 || vram+ram == 0 {
		return nil, errors.New("say how much memory is needed, in MiB")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	e.mu.Lock()
	struggling := e.struggling
	e.mu.Unlock()
	if struggling {
		return nil, errors.New("the computer is stalled too badly to promise more memory right now; it is taken again when the computer is calm")
	}
	// A module that may not borrow this much is told so at once, before it
	// takes the room: waiting for the room stops automatic tuning. The check
	// is made again once the room is held.
	if capped {
		if err := e.mayLease(module, vram, ram); err != nil {
			return nil, err
		}
	}
	// The room also keeps two requests from passing the check below together.
	// It is given back while the lease waits for a model to finish a reply,
	// and taken again after; held says whether it is held now.
	held := false
	take := func() error {
		if err := e.takeRoom(ctx); err != nil {
			return errors.New("Saya is busy tuning or loading; try again soon")
		}
		held = true
		if capped {
			return e.mayLease(module, vram, ram)
		}
		return nil
	}
	defer func() {
		if held {
			e.giveRoom()
		}
	}()
	if err := take(); err != nil {
		return nil, err
	}
	if vram > 0 {
		if err := e.refreshDevices(ctx); err != nil {
			return nil, err
		}
	}
	card, total := e.pickCard(vram)
	switch {
	case vram > 0 && card == nil:
		return nil, fmt.Errorf("no graphics card here has %d MiB of memory to give", vram)
	case ram > total-min(systemSpare, total/4):
		return nil, fmt.Errorf("this computer does not have %d MiB of system memory to give", ram)
	}
	e.mu.Lock()
	keep := e.state.Settings.KeepRunning // read now: the deferred function must not wait for e.mu
	e.mu.Unlock()
	var moved []string
	defer func() { // bring back what had to go, now smaller
		if keep && len(moved) > 0 {
			go e.Load(moved[len(moved)-1])
		}
	}()
	for fresh := true; ; fresh = false {
		if vram > 0 && !fresh { // the cards were read just above the first time
			if err := e.refreshDevices(ctx); err != nil {
				return nil, err
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		e.mu.Lock()
		if vram > 0 && e.findCardLocked(card) < 0 {
			e.mu.Unlock()
			return nil, fmt.Errorf("the graphics card %s is not seen any more; try again in a moment", card.Name)
		}
		plan := e.planLeaseLocked(vram, ram)
		var victim *running
		var waitOn *llama.Device
		if plan != nil && len(plan.victims) > 0 {
			victim = plan.victims[0]
			if plan.card >= 0 && plan.card < len(e.devices) {
				d := e.devices[plan.card]
				waitOn = &d
			}
		}
		if err := ctx.Err(); err != nil {
			e.mu.Unlock()
			return nil, err
		}
		switch {
		case plan == nil:
			e.mu.Unlock()
			return nil, fmt.Errorf("there is not enough free memory: other programs or modules are using it")
		case victim == nil:
			l := &lease{ID: newID(), Module: module, Card: plan.card, VRAM: vram, RAM: ram}
			if ttl > 0 {
				l.Until = time.Now().Add(ttl)
			}
			e.promiseLocked(l)
			e.noteLocked("ok", "%s now has %s.", e.whoLocked(module), describe(vram, ram))
			e.mu.Unlock()
			// A copy goes back: the kept lease is changed under e.mu by renewals,
			// and callers read the returned one without the lock.
			cp := *l
			return &cp, nil
		}
		busy := victim.busy > 0
		e.mu.Unlock()
		if busy {
			// A model that is writing a reply is waited for with the room
			// given back, so that other loads go on meanwhile, and it is not
			// marked as leaving, so that it keeps taking requests until the
			// lease can really have its memory. The plan is made again after.
			e.giveRoom()
			held = false
			if err := e.untilIdle(ctx, victim); err != nil {
				return nil, fmt.Errorf("%s is still busy; try again when it is done", victim.name)
			}
			if err := take(); err != nil {
				return nil, err
			}
			continue
		}
		before, freed := e.freeOn(waitOn, victim)
		// Bounded as everywhere else: a reply that slips in after the check
		// above could keep the model busy while the room is held.
		if err := e.evictWithin(ctx, victim, "to make room for "+e.who(module)); err != nil {
			return nil, fmt.Errorf("%s is still busy; try again when it is done", victim.name)
		}
		moved = append(moved, victim.id)
		// The card may report the freed memory a moment late. Wait for it, so
		// that a second model is not unloaded for nothing.
		for end := time.Now().Add(2 * time.Second); freed > 0 && time.Now().Before(end); {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(200 * time.Millisecond):
			}
			if e.refreshDevices(ctx) != nil {
				break
			}
			if now, _ := e.freeOn(waitOn, nil); now >= before+freed*9/10 {
				break
			}
		}
	}
}

// promiseLocked keeps a promise. The first one on a card, and the first of
// system memory, note what other programs use there now, so that what the
// module takes later is told from what it has yet to take. Graphics memory
// on a card that uses the computer's own memory is system memory.
func (e *Engine) promiseLocked(l *lease) {
	if l.VRAM > 0 && l.Card >= 0 && l.Card < len(e.devices) {
		d := e.devices[l.Card]
		l.on = idOf(d)
		if !slices.ContainsFunc(e.leases, func(x *lease) bool { return x.VRAM > 0 && e.leaseCardLocked(x) == l.Card }) {
			e.bases[l.on] = max(0, d.Total-d.Free-e.oursLocked(l.Card))
		}
	}
	system := func(x *lease) bool { return x.RAM > 0 || x.VRAM > 0 && e.sharedLocked(e.leaseCardLocked(x)) }
	if system(l) && !slices.ContainsFunc(e.leases, system) {
		e.ramBase = e.ramUsedLocked()
	}
	e.leases = append(e.leases, l)
}

// untilIdle waits until a model is not writing a reply, or is unloaded, or ctx ends.
func (e *Engine) untilIdle(ctx context.Context, r *running) error {
	for {
		e.mu.Lock()
		idle := r.busy == 0 || r.state != "ready"
		e.mu.Unlock()
		if idle {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (e *Engine) mayLease(module string, vram, ram int) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	m, _ := e.moduleLocked(module)
	if m.VRAM+m.RAM == 0 {
		return fmt.Errorf("%s may not borrow memory yet. Set how much it may use on its tab in Saya", m.Name)
	}
	usedV, usedR := 0, 0
	for _, l := range e.leases {
		if l.Module != module {
			continue
		}
		if !l.Until.IsZero() {
			return fmt.Errorf("%s already has memory from Saya. Renew it or give it back before asking again", m.Name)
		}
		usedV, usedR = usedV+l.VRAM, usedR+l.RAM // held for it while it is connected
	}
	if usedV+vram > m.VRAM || usedR+ram > m.RAM {
		limit := describe(m.VRAM, m.RAM)
		if limit == "" {
			limit = "no memory"
		}
		if usedV+usedR > 0 {
			return fmt.Errorf("%s may use %s, as set on its tab, and Saya already holds %s of that for it while it is connected", m.Name, limit, describe(usedV, usedR))
		}
		return fmt.Errorf("%s may use %s, as set on its tab. Ask for less, or allow more there", m.Name, limit)
	}
	return nil
}

// freeOn is the free memory on a card, and what a model takes on it.
func (e *Engine) freeOn(d *llama.Device, r *running) (free, takes int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	card := e.findCardLocked(d)
	if card < 0 {
		return 0, 0
	}
	if r != nil {
		for name, mib := range r.cards {
			if e.placeLocked(name) == card {
				takes += mib
			}
		}
	}
	return e.devices[card].Free, takes
}

// pickCard chooses the card with the most memory to give, and says how much
// system memory there is in MiB.
func (e *Engine) pickCard(vram int) (*llama.Device, int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	card := -1
	if vram > 0 {
		for i, d := range e.devices {
			if d.Total-cardSpare >= vram && (card < 0 || d.Free-e.owedLocked(i) > e.devices[card].Free-e.owedLocked(card)) {
				card = i
			}
		}
	}
	total := int(e.computer.Memory.Usable() >> 20)
	if card < 0 {
		return nil, total
	}
	d := e.devices[card]
	return &d, total
}

// findCardLocked is the position of a card in the list as it is now. The list
// can come back shorter or in another order, after a driver problem for example.
func (e *Engine) findCardLocked(d *llama.Device) int {
	if d == nil {
		return -1
	}
	return slices.IndexFunc(e.devices, func(x llama.Device) bool { return x.ID == d.ID && x.Name == d.Name && x.Total == d.Total })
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

// RenewLease moves the end of a promise. The memory Saya holds for a
// connected module has no end and keeps none: it lasts until Disconnect.
func (e *Engine) RenewLease(id, module string, ttl time.Duration) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, l := range e.leases {
		if l.ID == id && l.Module == module {
			if l.Until.IsZero() {
				return errors.New("Saya holds this memory for the module while it is connected, so it needs no renewing")
			}
			l.Until = time.Now().Add(ttl)
			return nil
		}
	}
	return errNoLease
}

var errNoLease = errors.New("This promise does not exist any more.")

// grow reloads an idle model that had to make do with little memory, once it
// would get all it can use, and no module is promised memory on its cards.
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
	var r *running
	if e.refreshDevices(e.ctx) == nil {
		e.mu.Lock()
		for _, x := range e.running {
			if x.squeezed && x.busy == 0 && x.state == "ready" && e.roomToGrowLocked(x) {
				r = x
			}
		}
		e.mu.Unlock()
	}
	e.mu.Lock()
	e.grew = time.Now()
	e.mu.Unlock()
	if r != nil {
		// The room is held while this waits, and a reply that slips in can
		// keep the model busy for a long time, so the wait is bounded as in
		// Unload; when it runs out the squeezed model stays as it is and the
		// next pressure pass tries again.
		if e.evictWithin(e.ctx, r, "so it can use the memory that became free") == nil {
			again = r.id
		}
	}
	e.giveRoom()
	if again != "" {
		e.Load(again)
	}
}

// cardsHoldLocked says whether the cards together could hold a model that
// needs this much, were they empty.
func (e *Engine) cardsHoldLocked(need int) bool {
	total := -cardSpare
	for _, d := range e.devices {
		total += d.Total
	}
	return total >= need
}

// roomToGrowLocked says whether a squeezed model would now get all the memory
// it can use, with no module promised memory on the cards it is on.
func (e *Engine) roomToGrowLocked(r *running) bool {
	mine := 0
	for name, mib := range r.cards {
		card := e.placeLocked(name)
		if mib > 0 && card >= 0 && slices.ContainsFunc(e.leases, func(l *lease) bool { return e.leaseCardLocked(l) == card }) {
			return false
		}
		mine += mib
	}
	left := -cardSpare
	for i, d := range e.devices {
		left += d.Free - e.owedLocked(i)
	}
	return len(e.devices) > 0 && left+mine >= needMiB(r.model, r.recipe)
}
