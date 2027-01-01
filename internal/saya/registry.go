package saya

import (
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Only the owner window can approve advertised capabilities and senders.
type manifest struct {
	Offers []string `json:"offers"`
	From   []string `json:"from"`
}

type envelope struct {
	ID         string    `json:"id"`
	From       string    `json:"from"`
	To         string    `json:"to"`
	Capability string    `json:"capability"`
	Text       string    `json:"text"`
	Expires    time.Time `json:"expires"`
}

var capabilityName = regexp.MustCompile("^[a-z][a-z0-9._-]{0,63}$")

func (e *Engine) registry(w http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" {
		e.mu.Lock()
		out := make(map[string]manifest)
		for k, v := range e.state.Registry {
			out[k] = v
		}
		e.mu.Unlock()
		reply(w, 200, out)
		return
	}
	b, ok := read[struct {
		ID           string
		Offers, From []string
	}](w, r)
	if !ok {
		return
	}
	if len(b.Offers) > 32 || len(b.From) > 128 {
		fail(w, 400, "Use at most 32 capabilities and 128 senders.")
		return
	}
	for _, name := range b.Offers {
		if !capabilityName.MatchString(name) {
			fail(w, 400, "Use lowercase capability names such as godot.scene with up to 64 characters.")
			return
		}
	}
	done(w, e.change(func(s *State) error {
		if _, ok := e.moduleLocked(b.ID); !ok {
			return errors.New("unknown module")
		}
		for _, id := range b.From {
			if _, ok := e.moduleLocked(id); !ok || id == b.ID {
				return errors.New("invalid sender")
			}
		}
		if s.Registry == nil {
			s.Registry = map[string]manifest{}
		}
		prior := s.Registry[b.ID]
		if len(prior.From) > 0 && len(b.From) > 0 {
			for _, name := range b.Offers {
				if !slices.Contains(prior.Offers, name) {
					return errors.New("clear existing senders before adding capabilities")
				}
			}
		}
		s.Registry[b.ID] = manifest{b.Offers, b.From}
		e.pruneMailLocked(time.Now())
		return nil
	}))
}

func (e *Engine) pruneMailLocked(now time.Time) {
	e.mail = slices.DeleteFunc(e.mail, func(x envelope) bool {
		m := e.state.Registry[x.To]
		return !now.Before(x.Expires) || !slices.Contains(m.From, x.From) || !slices.Contains(m.Offers, x.Capability)
	})
}

// Never relay HTTP, run a command or interpret a message as an instruction.
func (e *Engine) exchange(w http.ResponseWriter, r *http.Request, m Module) {
	var b envelope
	if r.Method == "POST" {
		var ok bool
		b, ok = read[envelope](w, r)
		if !ok {
			return
		}
		if len(b.Text) > 16384 || strings.TrimSpace(b.Text) == "" || len(b.To) > 256 {
			fail(w, 400, "Send a nonempty message up to 16 KiB.")
			return
		}
	}
	e.mu.Lock()
	l := e.links[m.ID]
	current, ok := e.moduleLocked(m.ID)
	hash := hashKey(secret(r))
	if !ok || (hash != current.KeyHash && (l == nil || l.key != hash)) {
		e.mu.Unlock()
		fail(w, 403, "The module key changed.")
		return
	}
	now := time.Now()
	e.pruneMailLocked(now)
	switch {
	case r.URL.Path == "/saya/v1/capabilities":
		out := map[string][]string{}
		for id, v := range e.state.Registry {
			if id == m.ID || slices.Contains(v.From, m.ID) {
				out[id] = v.Offers
			}
		}
		e.mu.Unlock()
		reply(w, 200, out)
	case r.Method == "POST":
		v := e.state.Registry[b.To]
		if !slices.Contains(v.From, m.ID) || !slices.Contains(v.Offers, b.Capability) {
			e.mu.Unlock()
			fail(w, 403, "This route is not approved.")
			return
		}
		count := 0
		for _, x := range e.mail {
			if x.From == m.ID {
				count++
			}
		}
		if count >= 32 || len(e.mail) >= 256 {
			e.mu.Unlock()
			fail(w, 429, "Mailbox full.")
			return
		}
		b.ID, b.From, b.Expires = newID(), m.ID, now.Add(15*time.Minute)
		e.mail = append(e.mail, b)
		e.mu.Unlock()
		reply(w, 202, b)
	case r.Method == "DELETE":
		before := len(e.mail)
		e.mail = slices.DeleteFunc(e.mail, func(x envelope) bool { return x.To == m.ID && x.ID == r.PathValue("id") })
		found := before != len(e.mail)
		e.mu.Unlock()
		if !found {
			fail(w, 404, "Message not found.")
			return
		}
		done(w, nil)
	default:
		out := []envelope{}
		for _, x := range e.mail {
			if x.To == m.ID {
				out = append(out, x)
			}
		}
		e.mu.Unlock()
		reply(w, 200, out)
	}
}
