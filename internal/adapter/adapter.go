// Package adapter is the one shape every AI engine is given.
//
// The commands only know this interface. An adapter turns the common settings
// into its engine's own options, so nothing above it changes when an engine is added.
package adapter

import (
	"context"
	"fmt"
	"io"

	"dollhouse/engine/internal/machine"
)

// Goals, in the words the user picks from.
const (
	Balanced = "balanced"
	Fast     = "fast"
	Long     = "long"
	Many     = "many"
)

var Goals = []string{Balanced, Fast, Long, Many}

// Settings have the same names for every engine. An empty value means "you choose".
type Settings struct {
	Engine  string   `json:"engine,omitempty"`
	Model   string   `json:"model,omitempty"`
	Goal    string   `json:"goal,omitempty"`
	Context int      `json:"context,omitempty"` // conversation length in tokens
	Users   int      `json:"users,omitempty"`   // people answered at the same time
	Cards   []string `json:"cards,omitempty"`   // card numbers as shown by the check, e.g. "nvidia:0"
}

// Info describes an engine.
type Info struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Licence string `json:"licence"`
	Website string `json:"website"`
}

// Support is an adapter's answer to "can you run on this card?".
type Support struct {
	Blockers []string `json:"blockers,omitempty"` // must be fixed first
	Warnings []string `json:"warnings,omitempty"`
}

func (s Support) OK() bool { return len(s.Blockers) == 0 }

// Config is what the common settings became for one engine on one computer.
type Config struct {
	Engine   string   `json:"engine"`
	Version  string   `json:"version"`
	Model    string   `json:"model"`   // the engine's own name for the model file
	Title    string   `json:"title"`   // for people
	Context  int      `json:"context"` // tokens
	Users    int      `json:"users"`   // 0: the engine decides
	Vendor   string   `json:"vendor"`
	Cards    []int    `json:"cards"`           // the maker's card numbers
	Download uint64   `json:"download"`        // bytes, at most
	Disk     uint64   `json:"disk"`            // free bytes a first install needs
	RAM      float64  `json:"ram_gib"`         // system memory it needs beside the card; 0 when they share it
	Drive    bool     `json:"drive,omitempty"` // part of the model would be read from the drive for every word
	Reasons  []string `json:"reasons,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
}

// Paths are the folders an engine may use.
type Paths struct {
	Engines string // programs
	Models  string // model files
	State   string // the engine's own settings and logs
}

// Endpoint is where a running engine listens. It is on this computer only.
type Endpoint struct {
	URL string `json:"url"`
	Key string `json:"key"`
}

// Status is what an engine says about itself.
type Status struct {
	Running bool   `json:"running"` // its server answers
	Loaded  bool   `json:"loaded"`  // the model is in memory
	Model   string `json:"model,omitempty"`
	Context int    `json:"context,omitempty"`
	Images  bool   `json:"images,omitempty"`
}

// Engine is one AI engine.
type Engine interface {
	Info() Info
	// Supports says whether this engine's ready-made files run on the card here.
	Supports(m machine.Machine, c machine.Card) Support
	// Configure turns the common settings into this engine's own.
	Configure(m machine.Machine, cards []machine.Card, s Settings) (Config, error)
	Installed(p Paths) bool
	// Install puts the engine's program in p. from is a folder or drive that
	// holds the files, or empty to download them.
	Install(ctx context.Context, p Paths, from string, log io.Writer) error
	// Start loads the model and returns once the engine answers. It may download the model.
	Start(ctx context.Context, p Paths, c Config, from, key string, log io.Writer) (Endpoint, error)
	Stop(ctx context.Context, p Paths) error
	Status(ctx context.Context, e Endpoint) Status
}

// Registry is the engines this build can really run, in no special order.
type Registry []Engine

func (r Registry) Get(id string) (Engine, error) {
	for _, e := range r {
		if e.Info().ID == id {
			return e, nil
		}
	}
	return nil, fmt.Errorf("the engine %q is not part of this version", id)
}
