package choose

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"dollhouse/engine/internal/adapter"
	"dollhouse/engine/internal/machine"
)

// Names of all planned engines, also the ones this version cannot run yet.
var Names = map[string]string{
	"strata": "Strata", "basalt": "Basalt", "avalon": "Avalon",
	"radiance": "Radiance", "rustingstrata": "RustingStrata",
}

// Option is one engine considered for one card.
type Option struct {
	Engine   string   `json:"engine"`
	Name     string   `json:"name"`
	Level    Level    `json:"level"`
	Note     string   `json:"note,omitempty"`
	Included bool     `json:"included"` // this version can run it
	Blockers []string `json:"blockers,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
}

func (o Option) usable() bool { return o.Included && len(o.Blockers) == 0 }

// CardView is a card with what was concluded about it.
type CardView struct {
	Number  string       `json:"number"` // "nvidia:0", what --cards takes; empty when unusable
	Card    machine.Card `json:"card"`
	Family  string       `json:"family"`
	Label   string       `json:"label"`
	Options []Option     `json:"options"`
}

// Decision is the choice for one computer.
type Decision struct {
	Cards []CardView `json:"cards"`
	// Engine is empty when nothing can run here; Why then says what to do.
	Engine       string          `json:"engine"`
	Experimental bool            `json:"experimental"`
	Config       *adapter.Config `json:"config,omitempty"`
	Why          []string        `json:"why"`
	Warnings     []string        `json:"warnings,omitempty"`
}

// Decide picks the engine, cards and settings. An error means the user asked
// for something that cannot be done; "nothing fits here" is not an error.
func Decide(m machine.Machine, reg adapter.Registry, s adapter.Settings) (Decision, error) {
	d := Decision{Warnings: slices.Clone(m.Warnings)}
	for _, c := range m.Cards {
		d.Cards = append(d.Cards, view(m, reg, c))
	}
	if s.Goal != "" && !slices.Contains(adapter.Goals, s.Goal) {
		return d, fmt.Errorf("the goal %q is unknown; choose %s", s.Goal, strings.Join(adapter.Goals, ", "))
	}
	if s.Engine != "" {
		if Names[s.Engine] == "" {
			return d, fmt.Errorf("the engine %q is unknown", s.Engine)
		}
		if _, err := reg.Get(s.Engine); err != nil {
			return d, fmt.Errorf("%s is planned but not part of this version yet", Names[s.Engine])
		}
	}

	pool := d.Cards
	if len(s.Cards) > 0 {
		var err error
		if pool, err = named(d.Cards, s.Cards); err != nil {
			return d, err
		}
	}
	best, option := bestCard(pool, s.Engine)
	if best == nil {
		d.Why = whyNothing(pool)
		return d, nil
	}
	cards := []machine.Card{best.Card}
	if len(s.Cards) > 0 {
		cards = nil
		for _, v := range pool {
			i := slices.IndexFunc(v.Options, func(o Option) bool { return o.Engine == option.Engine && o.usable() })
			if i < 0 {
				return d, fmt.Errorf("%s cannot use %s (%s)", option.Name, v.Number, v.Card.Name)
			}
			if v.Options[i].Level == Experimental {
				option.Level, option.Note = Experimental, v.Options[i].Note
			}
			cards = append(cards, v.Card)
		}
	}

	engine, err := reg.Get(option.Engine)
	if err != nil {
		return d, err
	}
	config, err := engine.Configure(m, cards, s)
	if err != nil {
		return d, err
	}
	d.Engine, d.Config, d.Experimental = option.Engine, &config, option.Level == Experimental
	d.Why = why(*best, option, s.Engine != "")
	d.Why = append(d.Why, config.Reasons...)
	if option.Note != "" {
		d.Warnings = append(d.Warnings, option.Note)
	}
	d.Warnings = append(d.Warnings, option.Warnings...)
	d.Warnings = append(d.Warnings, config.Warnings...)
	if idle := usableCount(d.Cards) - len(cards); idle > 0 && len(s.Cards) == 0 {
		d.Warnings = append(d.Warnings, fmt.Sprintf("%d more usable card(s) will stay idle. Running one copy per card is a later stage.", idle))
	}
	return d, nil
}

func view(m machine.Machine, reg adapter.Registry, c machine.Card) CardView {
	f := FamilyOf(c)
	v := CardView{Card: c, Family: f.ID, Label: f.Label}
	if c.Index >= 0 {
		v.Number = fmt.Sprintf("%s:%d", c.Vendor, c.Index)
	}
	for _, cand := range f.Candidates {
		o := Option{Engine: cand.Engine, Name: Names[cand.Engine], Level: cand.Level, Note: cand.Note}
		if e, err := reg.Get(cand.Engine); err == nil {
			o.Included = true
			s := e.Supports(m, c)
			o.Blockers, o.Warnings = s.Blockers, s.Warnings
		}
		if c.Problem != "" {
			o.Blockers = append([]string{c.Problem}, o.Blockers...)
		}
		v.Options = append(v.Options, o)
	}
	return v
}

func named(all []CardView, want []string) ([]CardView, error) {
	var out []CardView
	for _, w := range want {
		i := slices.IndexFunc(all, func(v CardView) bool { return v.Number != "" && v.Number == w })
		if i < 0 {
			var have []string
			for _, v := range all {
				if v.Number != "" {
					have = append(have, v.Number)
				}
			}
			if len(have) == 0 {
				return nil, fmt.Errorf("there is no card %q; no usable card was found", w)
			}
			return nil, fmt.Errorf("there is no card %q; this computer has %s", w, strings.Join(have, ", "))
		}
		if slices.ContainsFunc(out, func(v CardView) bool { return v.Number == w }) {
			return nil, fmt.Errorf("the card %s is named twice", w)
		}
		if len(out) > 0 && out[0].Card.Vendor != all[i].Card.Vendor {
			return nil, fmt.Errorf("cards from different makers cannot work on one model together")
		}
		out = append(out, all[i])
	}
	return out, nil
}

// bestCard prefers a card with reported runs, then a card with its own memory,
// then the one with the most memory.
func bestCard(pool []CardView, engine string) (*CardView, Option) {
	type pick struct {
		view   *CardView
		option Option
	}
	var picks []pick
	for i := range pool {
		for _, o := range pool[i].Options {
			if o.usable() && (engine == "" || o.Engine == engine) {
				picks = append(picks, pick{&pool[i], o})
				break
			}
		}
	}
	if len(picks) == 0 {
		return nil, Option{}
	}
	rank := func(b bool) int {
		if b {
			return 0
		}
		return 1
	}
	best := slices.MinFunc(picks, func(a, b pick) int {
		return cmp.Or(
			cmp.Compare(rank(a.option.Level == Reported), rank(b.option.Level == Reported)),
			cmp.Compare(rank(!a.view.Card.Shared), rank(!b.view.Card.Shared)),
			cmp.Compare(b.view.Card.Memory, a.view.Card.Memory),
		)
	})
	return best.view, best.option
}

func usableCount(cards []CardView) int {
	n := 0
	for _, v := range cards {
		if slices.ContainsFunc(v.Options, Option.usable) {
			n++
		}
	}
	return n
}

func why(v CardView, picked Option, asked bool) []string {
	out := []string{fmt.Sprintf("The card is %s (%s).", v.Card.Name, v.Label)}
	if asked {
		return append(out, "You chose "+picked.Name+".")
	}
	var better []string
	for _, o := range v.Options {
		if o.Engine == picked.Engine {
			break
		}
		if !o.Included {
			better = append(better, o.Name)
		}
	}
	if len(better) > 0 {
		return append(out, fmt.Sprintf("%s would be tried first on this card, but this version does not include it yet. %s is next.",
			strings.Join(better, " and "), picked.Name))
	}
	return append(out, picked.Name+" is the first choice for this card.")
}

func whyNothing(pool []CardView) []string {
	if len(pool) == 0 {
		return []string{"No graphics card from NVIDIA, AMD or Intel was found. This version needs one."}
	}
	var out []string
	add := func(s string) {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	for _, v := range pool {
		reason := ""
		var planned []string
		for _, o := range v.Options {
			if o.Included && len(o.Blockers) > 0 {
				reason = strings.Join(o.Blockers, " ")
			}
			if !o.Included {
				planned = append(planned, o.Name)
			}
		}
		switch {
		case reason != "":
		case v.Card.Problem != "":
			reason = v.Card.Problem
		case len(planned) > 0:
			reason = "The engines for it (" + strings.Join(planned, ", ") + ") are not part of this version yet."
		default:
			reason = "None of the planned engines is known to run on it (" + v.Label + ")."
		}
		add(v.Card.Name + ": " + reason)
	}
	return out
}
