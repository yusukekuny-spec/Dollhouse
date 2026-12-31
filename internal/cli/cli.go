// Package cli is the set of commands. They are the same for every engine.
package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"dollhouse/engine/internal/adapter"
	"dollhouse/engine/internal/adapter/strata"
	"dollhouse/engine/internal/choose"
	"dollhouse/engine/internal/gateway"
	"dollhouse/engine/internal/machine"
	"dollhouse/engine/internal/state"
)

const Version = "0.1.0"

const help = `engine sets up an AI engine that suits this computer.

  engine check      look at the computer and say which engine fits, changing nothing
  engine setup      check, install the best match, start it and test it
  engine status     how it is doing
  engine use        change the engine, model or settings, or go back to automatic
  engine undo       go back to the setup before the last change
  engine connect    make a key for an app or person and show the address
  engine start      start it again
  engine stop       stop it and free the graphics card

  engine tune       (comes in a later version)
  engine update     (comes in a later version)

Add --help to a command to see its options.
`

// App is the program with everything it touches, so tests can replace parts.
type App struct {
	In       io.Reader
	Out, Err io.Writer
	Source   machine.Source
	Engines  adapter.Registry
	Store    state.Store
	// Address starts or stops the shared address in the background.
	Address interface {
		Start(state.Store, state.State) error
		Stop(state.Store) error
		Running(state.Store) bool
	}
	Interactive bool
}

// Main runs the program and returns its exit code.
func Main(ctx context.Context, args []string) int {
	home, err := state.DefaultHome()
	if err != nil {
		fmt.Fprintln(os.Stderr, "engine:", err)
		return 1
	}
	st, err := os.Stdin.Stat()
	a := &App{
		In: os.Stdin, Out: os.Stdout, Err: os.Stderr, Source: machine.Live(),
		Engines: adapter.Registry{strata.New()}, Store: state.Store{Home: home}, Address: background{},
		Interactive: err == nil && st.Mode()&os.ModeCharDevice != 0,
	}
	return a.Run(ctx, args)
}

// errUsage is a mistake in the command line that has been explained already.
var errUsage = errors.New("usage")

func (a *App) Run(ctx context.Context, args []string) int {
	commands := map[string]func(context.Context, []string) error{
		"check": a.check, "setup": a.setup, "status": a.status, "use": a.use, "undo": a.undo,
		"connect": a.connect, "start": a.start, "stop": a.stop, "serve": a.serve,
		"tune": later("tune"), "update": later("update"),
	}
	if len(args) == 0 || slices.Contains([]string{"help", "--help", "-h"}, args[0]) {
		fmt.Fprint(a.Out, help)
		return 0
	}
	if args[0] == "version" || args[0] == "--version" {
		fmt.Fprintln(a.Out, "engine", Version)
		return 0
	}
	run := commands[args[0]]
	if run == nil {
		fmt.Fprintf(a.Err, "engine: there is no command %q. Run \"engine help\" to see them.\n", args[0])
		return 2
	}
	err := run(ctx, args[1:])
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
		return 0
	case errors.Is(err, errUsage):
		return 2
	case errors.Is(err, context.Canceled):
		fmt.Fprintln(a.Err, "engine: stopped before it was finished.")
		return 130
	}
	fmt.Fprintln(a.Err, "engine:", err)
	return 1
}

func later(name string) func(context.Context, []string) error {
	return func(context.Context, []string) error {
		return fmt.Errorf("%q is planned but not part of this version. Nothing was changed", name)
	}
}

func (a *App) say(f string, args ...any) { fmt.Fprintf(a.Out, f+"\n", args...) }

func (a *App) flags(name, about string) *flag.FlagSet {
	f := flag.NewFlagSet("engine "+name, flag.ContinueOnError)
	f.SetOutput(a.Err)
	f.Usage = func() {
		fmt.Fprintf(a.Err, "%s\n\nOptions:\n", about)
		f.PrintDefaults()
	}
	return f
}

// parse allows words and options in any order, and at most max words.
func parse(f *flag.FlagSet, args []string, max int) ([]string, error) {
	var words []string
	for {
		if err := f.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, err
			}
			return nil, errUsage
		}
		if f.NArg() == 0 {
			break
		}
		words, args = append(words, f.Arg(0)), f.Args()[1:]
	}
	if len(words) > max {
		fmt.Fprintf(f.Output(), "%s: %q was not expected.\n", f.Name(), words[max])
		return nil, errUsage
	}
	return words, nil
}

// settingFlags adds the common settings. They have the same names for every engine.
func settingFlags(f *flag.FlagSet, s *adapter.Settings) {
	f.StringVar(&s.Engine, "engine", s.Engine, "the engine to use; normally chosen for you")
	f.StringVar(&s.Model, "model", s.Model, "the model file to use; normally chosen for you")
	f.StringVar(&s.Goal, "goal", s.Goal, "what matters most: "+strings.Join(adapter.Goals, ", "))
	f.Func("context", "how long a conversation can be, in tokens, for example 64k", func(v string) error {
		n, err := tokens(v)
		s.Context = n
		return err
	})
	f.IntVar(&s.Users, "users", s.Users, "how many people are answered at the same time")
	f.Func("cards", "the cards to use, as shown by \"engine check\", for example nvidia:0", func(v string) error {
		s.Cards = nil
		for _, c := range strings.Split(v, ",") {
			if c = strings.TrimSpace(c); c != "" {
				s.Cards = append(s.Cards, c)
			}
		}
		return nil
	})
}

func tokens(v string) (int, error) {
	digits, thousand := strings.CutSuffix(strings.ToLower(v), "k")
	n, err := strconv.Atoi(digits)
	if err != nil || n <= 0 || n > 1<<24 {
		return 0, errors.New("write a number of tokens, for example 65536 or 64k")
	}
	if thousand {
		n *= 1024
	}
	return n, nil
}

// --- check

func (a *App) check(_ context.Context, args []string) error {
	st, err := a.Store.Load()
	if err != nil {
		return err
	}
	var s adapter.Settings
	f := a.flags("check", "Looks at the computer and says which engine fits. It changes nothing.")
	asJSON := f.Bool("json", false, "print everything as JSON")
	save := f.String("save", "", "also save what was found about the computer to this `file`")
	from := f.String("from", "", "read a computer saved with --save from this `file`, instead of this one")
	settingFlags(f, &s)
	if _, err := parse(f, args, 0); err != nil {
		return err
	}
	var m machine.Machine
	if *from != "" {
		b, err := os.ReadFile(*from)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(b, &m); err != nil || m.Schema != machine.Schema {
			return fmt.Errorf("%s is not a computer saved by this version", *from)
		}
	} else {
		m = machine.Scan(a.Source, st.Models)
	}
	if *save != "" {
		b, _ := json.MarshalIndent(m, "", "  ")
		if err := os.WriteFile(*save, append(b, '\n'), 0o644); err != nil {
			return err
		}
	}
	d, err := choose.Decide(m, a.Engines, s)
	if err != nil {
		return err
	}
	if *asJSON {
		e := json.NewEncoder(a.Out)
		e.SetIndent("", "  ")
		return e.Encode(map[string]any{"machine": m, "decision": d})
	}
	a.showMachine(m, d)
	a.showDecision(d)
	return nil
}

func (a *App) showMachine(m machine.Machine, d choose.Decision) {
	a.say("This computer")
	a.say("  System     %s, kernel %s, %s", orUnknown(m.OS.Name), orUnknown(m.OS.Kernel), m.OS.Arch)
	a.say("  Processor  %s, %d cores", orUnknown(m.CPU.Model), m.CPU.Cores)
	mem := fmt.Sprintf("%.0f GiB", machine.GiB(m.Memory.Total))
	if m.Memory.Limit > 0 {
		mem += fmt.Sprintf(", limited to %.0f GiB here", machine.GiB(m.Memory.Limit))
	}
	a.say("  Memory     %s", mem)
	a.say("  Free disk  %.0f GB at %s", float64(m.Disk.Free)/1e9, m.Disk.Path)
	if len(d.Cards) == 0 {
		a.say("  Cards      none found")
	}
	for _, v := range d.Cards {
		size := "memory unknown"
		if v.Card.Memory > 0 {
			size = fmt.Sprintf("%.0f GiB", machine.GiB(v.Card.Memory))
			if v.Card.Shared {
				size += " shared with the system"
			}
		}
		number := v.Number
		if number == "" {
			number = "not usable"
		}
		a.say("  Card       [%s] %s, %s", number, v.Card.Name, size)
		if v.Card.Problem != "" {
			a.say("             %s", v.Card.Problem)
		}
	}
	a.say("")
}

func (a *App) showDecision(d choose.Decision) {
	if d.Engine == "" {
		a.say("No engine can run here yet")
	} else {
		title := choose.Names[d.Engine] + " " + d.Config.Version
		if d.Experimental {
			title += " (experimental on this card)"
		}
		a.say("Best match: %s", title)
		a.say("  Model         %s", d.Config.Title)
		a.say("  Conversation  up to %d tokens", d.Config.Context)
		if d.Config.Users > 0 {
			a.say("  At once       %d", d.Config.Users)
		} else {
			a.say("  At once       set by the engine to fit the card")
		}
		a.say("  Download      up to %.0f GB for the model, plus the engine", float64(d.Config.Download)/1e9)
		a.say("")
		a.say("Why")
	}
	for _, w := range d.Why {
		a.say("  - %s", w)
	}
	if len(d.Warnings) > 0 {
		a.say("")
		a.say("Please note")
		for _, w := range d.Warnings {
			a.say("  - %s", w)
		}
	}
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

// --- setup, use, undo

func (a *App) setup(ctx context.Context, args []string) error {
	st, err := a.Store.Load()
	if err != nil {
		return err
	}
	var s adapter.Settings
	f := a.flags("setup", "Checks the computer, installs the best match, starts it and tests it.")
	settingFlags(f, &s)
	yes := f.Bool("yes", false, "do not ask before downloading and starting")
	plan := f.Bool("plan", false, "show what would happen and stop")
	experimental := f.Bool("experimental", false, "allow an engine that is not known to work on this card")
	from := f.String("from", "", "a `folder` or drive that holds the engine's files, for use without internet")
	models := f.String("models", "", "the `folder` for model files")
	network := f.Bool("network", false, "let other computers connect, with encryption")
	local := f.Bool("local", false, "let only this computer connect (the normal setting)")
	if _, err := parse(f, args, 0); err != nil {
		return err
	}
	if *network && *local {
		return errors.New("choose either --network or --local")
	}
	if *models != "" {
		if st.Models, err = filepath.Abs(*models); err != nil {
			return err
		}
	}
	if *from != "" {
		if *from, err = filepath.Abs(*from); err != nil {
			return err
		}
		if fi, err := os.Stat(*from); err != nil || !fi.IsDir() {
			return fmt.Errorf("the folder %s cannot be opened", *from)
		}
	}
	if *network {
		st.Listen = state.NetworkAddress
	} else if *local {
		st.Listen = state.LocalAddress
	}
	m := machine.Scan(a.Source, st.Models)
	d, err := choose.Decide(m, a.Engines, s)
	if err != nil {
		return err
	}
	a.showMachine(m, d)
	a.showDecision(d)
	if d.Engine == "" {
		return errors.New("setup stopped, because no engine can run here. Nothing was changed")
	}
	if *plan {
		a.say("\nThis was only the plan. Nothing was changed.")
		return nil
	}
	if d.Experimental && !*experimental {
		return errors.New("setup stopped, because this engine is not known to work on this card. To try it anyway, add --experimental. Nothing was changed")
	}
	if m.Disk.Free > 0 && m.Disk.Free < d.Config.Disk && emptyFolder(st.Models) {
		return errors.New("setup stopped, because there is too little free disk space. Free some, or choose another folder with --models. Nothing was changed")
	}
	if !*yes {
		if !a.Interactive {
			return errors.New("setup needs a yes before it downloads anything. Run it again with --yes. Nothing was changed")
		}
		fmt.Fprint(a.Out, "\nInstall and start this now? [y/N] ")
		line, _ := bufio.NewReader(a.In).ReadString('\n')
		if v := strings.ToLower(strings.TrimSpace(line)); v != "y" && v != "yes" {
			a.say("Nothing was changed.")
			return nil
		}
	}
	unlock, err := a.Store.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	fresh, err := a.Store.Load() // another command may have finished while this one waited for a yes
	if err != nil {
		return err
	}
	fresh.Listen, fresh.Models = st.Listen, st.Models
	return a.apply(ctx, fresh, choice(s, d, m), *from)
}

func choice(s adapter.Settings, d choose.Decision, m machine.Machine) state.Choice {
	return state.Choice{Asked: s, Config: *d.Config, Fingerprint: m.Fingerprint(), At: time.Now().UTC().Truncate(time.Second)}
}

func emptyFolder(p string) bool {
	entries, err := os.ReadDir(p)
	return err != nil || len(entries) == 0
}

func (a *App) use(ctx context.Context, args []string) error {
	unlock, err := a.Store.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	st, err := a.Store.Load()
	if err != nil {
		return err
	}
	var s adapter.Settings
	if st.Current != nil {
		s = st.Current.Asked // what is not named stays as it is
	}
	f := a.flags("use", "Changes the engine, model or settings. \"engine use auto\" goes back to the automatic choice.")
	settingFlags(f, &s)
	experimental := f.Bool("experimental", false, "allow an engine that is not known to work on this card")
	words, err := parse(f, args, 1)
	if err != nil {
		return err
	}
	if st.Current == nil {
		return errors.New("nothing is set up yet. Run: engine setup")
	}
	if len(words) == 1 {
		if words[0] != "auto" || f.NFlag() > 0 {
			return errors.New("use either \"engine use auto\" or options such as --goal. Run \"engine use --help\" to see them")
		}
		s = adapter.Settings{}
	} else if f.NFlag() == 0 {
		return errors.New("say what to change, for example: engine use --goal fast. Run \"engine use --help\" to see the options")
	}
	m := machine.Scan(a.Source, st.Models)
	d, err := choose.Decide(m, a.Engines, s)
	if err != nil {
		return err
	}
	a.showDecision(d)
	if d.Engine == "" {
		return errors.New("nothing was changed, because no engine can run with these settings")
	}
	if d.Experimental && !*experimental {
		return errors.New("this engine is not known to work on this card. To try it anyway, add --experimental. Nothing was changed")
	}
	return a.apply(ctx, st, choice(s, d, m), "")
}

// apply installs and starts a choice, tests it, and keeps it only if it works.
func (a *App) apply(ctx context.Context, st state.State, next state.Choice, from string) error {
	engine, err := a.Engines.Get(next.Config.Engine)
	if err != nil {
		return err
	}
	a.say("\nPreparing %s", engine.Info().Name)
	if err := engine.Install(ctx, a.Store.Paths(st), from, a.Out); err != nil {
		return err // the running engine was not touched
	}
	st.Use(next)
	if err := a.replace(ctx, st, from); err != nil {
		return err
	}
	if st, err = a.Store.Load(); err != nil {
		return err
	}
	a.say("\nReady. %s answered the test message (roughly %.0f tokens per second).", engine.Info().Name, st.Current.TokensPerS)
	a.say("To let an app use it, run: engine connect NAME")
	return nil
}

// replace stops what runs now and starts next.Current. The new state is saved
// only when that worked; if not, what ran before is started again.
func (a *App) replace(ctx context.Context, next state.State, from string) error {
	before, err := a.Store.Load()
	if err != nil {
		return err
	}
	wasRunning := before.Serving != nil
	if err := a.halt(ctx, &before); err != nil {
		return err
	}
	next.Serving = nil
	err = a.launch(ctx, &next, from)
	if err == nil {
		if err := a.Store.Save(next); err != nil {
			return err
		}
		if err := a.Address.Start(a.Store, next); err != nil {
			return fmt.Errorf("the engine runs, but its address for apps could not be opened: %w", err)
		}
		return nil
	}
	if !wasRunning {
		return fmt.Errorf("%w. The change was not kept", err)
	}
	a.say("\nThat did not work: %v", err)
	a.say("Going back to the setup that was running.")
	// Ctrl-C ends the new setup, but the old one should still come back.
	back, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Minute)
	defer cancel()
	if err2 := a.launch(back, &before, ""); err2 != nil {
		return fmt.Errorf("the change failed (%w), and the setup before it did not start again either (%v)", err, err2)
	}
	if err2 := a.Store.Save(before); err2 != nil {
		return err2
	}
	return fmt.Errorf("the change was not kept, and the setup before it is running again. The reason: %w", err)
}

// halt stops the running engine. From then on the shared address says that no
// model is loaded.
func (a *App) halt(ctx context.Context, st *state.State) error {
	if st.Serving == nil {
		return nil
	}
	engine, err := a.Engines.Get(st.Current.Config.Engine)
	if err != nil {
		return err
	}
	st.Serving = nil
	if err := a.Store.Save(*st); err != nil {
		return err
	}
	return engine.Stop(ctx, a.Store.Paths(*st))
}

// launch starts st.Current and tests it. If that fails, it is stopped again.
func (a *App) launch(ctx context.Context, st *state.State, from string) error {
	c := st.Current
	engine, err := a.Engines.Get(c.Config.Engine)
	if err != nil {
		return err
	}
	paths := a.Store.Paths(*st)
	a.say("Starting %s. The first start downloads and prepares the model, which can take a long time.", c.Config.Title)
	end, err := engine.Start(ctx, paths, c.Config, from, state.NewSecret(), a.Out)
	if err == nil {
		info := engine.Status(ctx, end)
		if c.TokensPerS, err = sendTest(ctx, end, info.Model); err == nil {
			st.Serving = &state.Serving{Endpoint: end, Model: info.Model, Context: info.Context, Images: info.Images}
			return nil
		}
	}
	stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()
	if err2 := engine.Stop(stop, paths); err2 != nil {
		return fmt.Errorf("%w (and stopping it failed: %v)", err, err2)
	}
	return err
}

func (a *App) undo(ctx context.Context, args []string) error {
	f := a.flags("undo", "Goes back to the setup before the last change.")
	if _, err := parse(f, args, 0); err != nil {
		return err
	}
	unlock, err := a.Store.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	st, err := a.Store.Load()
	if err != nil {
		return err
	}
	if len(st.Previous) == 0 {
		return errors.New("there is no earlier setup to go back to")
	}
	st.Undo()
	a.say("Going back to %s, conversations up to %d tokens.", st.Current.Config.Title, st.Current.Config.Context)
	if err := a.replace(ctx, st, ""); err != nil {
		return err
	}
	a.say("Done. The earlier setup is running.")
	return nil
}

// --- start, stop, status

func (a *App) start(ctx context.Context, args []string) error {
	f := a.flags("start", "Starts the engine that was set up.")
	if _, err := parse(f, args, 0); err != nil {
		return err
	}
	unlock, err := a.Store.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	st, err := a.Store.Load()
	if err != nil {
		return err
	}
	if st.Current == nil {
		return errors.New("nothing is set up yet. Run: engine setup")
	}
	engine, err := a.Engines.Get(st.Current.Config.Engine)
	if err != nil {
		return err
	}
	if st.Serving != nil && engine.Status(ctx, st.Serving.Endpoint).Running {
		a.say("%s is already running.", engine.Info().Name)
		return a.Address.Start(a.Store, st)
	}
	st.Serving = nil // after a power cut it still says it is running
	if err := a.launch(ctx, &st, ""); err != nil {
		return err
	}
	if err := a.Store.Save(st); err != nil {
		return err
	}
	a.say("Ready.")
	return a.Address.Start(a.Store, st)
}

func (a *App) stop(ctx context.Context, args []string) error {
	f := a.flags("stop", "Stops the engine and its address, and frees the graphics card.")
	if _, err := parse(f, args, 0); err != nil {
		return err
	}
	unlock, err := a.Store.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	st, err := a.Store.Load()
	if err != nil {
		return err
	}
	if st.Current == nil {
		return errors.New("nothing is set up yet, so there is nothing to stop")
	}
	engine, err := a.Engines.Get(st.Current.Config.Engine)
	if err != nil {
		return err
	}
	if err := errors.Join(a.Address.Stop(a.Store), engine.Stop(ctx, a.Store.Paths(st))); err != nil {
		return err
	}
	st.Serving = nil
	if err := a.Store.Save(st); err != nil {
		return err
	}
	a.say("Stopped.")
	return nil
}

// Report is what "engine status --json" prints.
type Report struct {
	SetUp    bool           `json:"set_up"`
	Running  bool           `json:"running"`
	Current  *state.Choice  `json:"current,omitempty"`
	Engine   adapter.Status `json:"engine"`
	Address  string         `json:"address,omitempty"`
	Keys     int            `json:"keys"`
	Problems []string       `json:"problems"`
}

func (a *App) status(ctx context.Context, args []string) error {
	f := a.flags("status", "Shows how the engine is doing.")
	asJSON := f.Bool("json", false, "print everything as JSON")
	test := f.Bool("test", false, "also send a short test message")
	if _, err := parse(f, args, 0); err != nil {
		return err
	}
	st, err := a.Store.Load()
	if err != nil {
		return err
	}
	keys, err := a.Store.Keys()
	if err != nil {
		return err
	}
	r := Report{SetUp: st.Current != nil, Current: st.Current, Keys: len(keys), Problems: []string{}}
	problem := func(f string, args ...any) { r.Problems = append(r.Problems, fmt.Sprintf(f, args...)) }
	var speed float64
	if st.Current != nil {
		engine, err := a.Engines.Get(st.Current.Config.Engine)
		if err != nil {
			return err
		}
		if st.Serving != nil {
			r.Address = baseURL(st)
			r.Engine = engine.Status(ctx, st.Serving.Endpoint)
			r.Running = r.Engine.Running
			switch {
			case !r.Running:
				problem("%s should be running but does not answer. Run: engine start", engine.Info().Name)
			case *test:
				if speed, err = sendTest(ctx, st.Serving.Endpoint, st.Serving.Model); err != nil {
					problem("%s is on, but %v. Run: engine stop, then engine start", engine.Info().Name, err)
				}
			}
			if !a.Address.Running(a.Store) {
				problem("The address for apps is closed. Run: engine start")
			}
		}
		if m := machine.Scan(a.Source, st.Models); m.Fingerprint() != st.Current.Fingerprint && !slices.Contains(m.OldFingerprints(), st.Current.Fingerprint) {
			problem("The card, driver or memory changed since this was set up. Run \"engine setup\" to choose again")
		}
	}
	if *asJSON {
		e := json.NewEncoder(a.Out)
		e.SetIndent("", "  ")
		return e.Encode(r)
	}
	if !r.SetUp {
		a.say("Nothing is set up yet. Run: engine setup")
		return nil
	}
	c := st.Current
	switch {
	case r.Running:
		a.say("%s %s is running.", choose.Names[c.Config.Engine], c.Config.Version)
	case st.Serving != nil:
		a.say("%s %s is not answering.", choose.Names[c.Config.Engine], c.Config.Version)
	default:
		a.say("%s %s is stopped.", choose.Names[c.Config.Engine], c.Config.Version)
	}
	a.say("  Model         %s", c.Config.Title)
	a.say("  Conversation  up to %d tokens", c.Config.Context)
	if speed == 0 {
		speed = c.TokensPerS
	}
	if speed > 0 {
		a.say("  Speed         roughly %.0f tokens per second in the last test", speed)
	}
	if r.Address != "" {
		a.say("  Address       %s", r.Address)
	}
	a.say("  Keys          %d", r.Keys)
	if len(r.Problems) == 0 {
		a.say("  Problems      none found")
	}
	for _, p := range r.Problems {
		a.say("  Problem       %s.", p)
	}
	return nil
}

// --- connect

func (a *App) connect(_ context.Context, args []string) error {
	f := a.flags("connect", "Makes a key for an app or person and shows how to connect.\n\n  engine connect NAME")
	list := f.Bool("list", false, "show who has a key")
	remove := f.String("remove", "", "take away the key of this `name`")
	words, err := parse(f, args, 1)
	if err != nil {
		return err
	}
	if len(words)+f.NFlag() != 1 {
		return errors.New("give one name, for example: engine connect laptop. Or use --list or --remove NAME")
	}
	unlock, err := a.Store.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	switch {
	case *list:
		keys, err := a.Store.Keys()
		if err != nil {
			return err
		}
		if len(keys) == 0 {
			a.say("Nobody has a key yet.")
		}
		for _, k := range keys {
			a.say("%-40s since %s", k.Name, k.Created.Format(time.DateOnly))
		}
		return nil
	case *remove != "":
		if err := a.Store.RemoveKey(*remove); err != nil {
			return err
		}
		a.say("The key of %q no longer works.", *remove)
		return nil
	}
	st, err := a.Store.Load()
	if err != nil {
		return err
	}
	key, err := a.Store.AddKey(words[0])
	if err != nil {
		return err
	}
	a.say("Enter these in the app, as an \"OpenAI compatible\" server:")
	a.say("  Address  %s/v1", baseURL(st))
	a.say("  Key      %s", key)
	a.say("  Model    any name works")
	a.say("The key is shown only this once.")
	if gateway.IsLocal(st.Listen) {
		a.say("Only apps on this computer can connect. To allow others, run: engine setup --network")
	} else {
		if _, _, err := gateway.Certificate(a.Store.Path("tls"), func(why string) { a.say("A new authority was made because the old one %s.", why) }); err != nil {
			return err
		}
		a.say("The other computer must first trust this file: %s", filepath.Join(a.Store.Path("tls"), gateway.AuthorityFile))
	}
	if st.Serving == nil {
		a.say("The engine is not running now. Start it with: engine start")
	}
	return nil
}
