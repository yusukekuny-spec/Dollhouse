package saya

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"dollhouse/engine/internal/benchmark"
	"dollhouse/engine/internal/library"
)

// The profiles are saved measurements, kept in Saya's folder so that today's
// computer can be compared with next month's. A tuning that finishes keeps a
// report of what it measured by itself; reports of bench programs can be kept
// under names of their own.

// store is where saved reports live, made when it is first used.
func (e *Engine) store() (*benchmark.Store, error) {
	return benchmark.NewStore(e.Home.Benchmarks())
}

// Profiles lists the saved measurements, newest first.
func (e *Engine) Profiles() ([]benchmark.Saved, error) {
	s, err := e.store()
	if err != nil {
		return nil, err
	}
	return s.List()
}

// SaveProfile keeps a report under a name.
func (e *Engine) SaveProfile(name string, r benchmark.Report) error {
	s, err := e.store()
	if err != nil {
		return err
	}
	return s.Save(name, r)
}

// LoadProfile reads back a report kept under a name.
func (e *Engine) LoadProfile(name string) (benchmark.Report, error) {
	s, err := e.store()
	if err != nil {
		return benchmark.Report{}, err
	}
	return s.Load(name)
}

// DeleteProfile removes the report kept under a name.
func (e *Engine) DeleteProfile(name string) error {
	s, err := e.store()
	if err != nil {
		return err
	}
	return s.Delete(name)
}

// exportTuning keeps what one tuning measured as a report, so that its
// trials survive a restart like any other measurement.
func (e *Engine) exportTuning(m library.Model, rec Record) error {
	s, err := e.store()
	if err != nil {
		return err
	}
	return s.Save(profileName(m, rec.At), tuneReport(m, rec))
}

// profileName is the name a tuning report is kept under: the model's name,
// made safe for a file name, and when the tuning finished.
func profileName(m library.Model, at time.Time) string {
	id := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			return r
		}
		return '-'
	}, m.ID)
	if len(id) > 40 {
		id = id[:40]
	}
	id = strings.TrimRight(id, "-.")
	if id == "" {
		id = "model"
	}
	return fmt.Sprintf("tune-%s-%s", id, at.Format("20060102-150405"))
}

// tuneReport turns what one tuning measured into the shape every report has,
// so that its trials can be kept and read like any other measurement. The
// whole record stays in Detail: nothing measured is thrown away.
func tuneReport(m library.Model, rec Record) benchmark.Report {
	r := benchmark.Report{
		At:     rec.At,
		Source: "tuning",
		Model:  m.Name,
		Engine: rec.Best.Build,
	}
	for _, tr := range rec.Trials {
		r.Summary = append(r.Summary, benchmark.Summary{
			Test:         tr.Label,
			Kind:         benchmark.Decode,
			TokensPerSec: tr.Speed.Write,
		})
	}
	if b, err := json.Marshal(rec); err == nil {
		r.Detail = b
	}
	return r
}
