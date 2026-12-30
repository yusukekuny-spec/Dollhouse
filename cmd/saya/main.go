// Command saya starts the engine and opens its window.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"dollhouse/engine/internal/basalt"
	"dollhouse/engine/internal/gateway"
	"dollhouse/engine/internal/llama"
	"dollhouse/engine/internal/machine"
	"dollhouse/engine/internal/saya"
)

const help = `Saya runs AI models as fast as this computer can, and shares it with your modules.

  saya             start Saya and open its window
  saya serve       start Saya without a window
  saya check       show what Saya sees on this computer
  saya install     add Saya to the applications menu without starting it
  saya version     show which Saya this is

Options for "saya" and "saya serve":
  --port N         use port N instead of 8411
  --network        also let modules on other computers connect, encrypted, on the
                   next port (8412 by default)
  --listen IP      bind --network to one local IP instead of all interfaces
  --from FOLDER    use staged llama.cpp downloads from this folder

Local module API: http://127.0.0.1:8411/v1 (see startup for the actual port)
SAYA_HOME overrides the data directory. Logs are under logs/saya.log there.
SAYA_STAY=1 opens a build without installing it.
`

const firstPort = 8411

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "saya:", err)
		os.Exit(1)
	}
}

// The commands, for telling a misplaced one from any other word.
var commands = []string{"open", "serve", "check", "install", "version", "help"}

func run(args []string) error {
	if len(args) > 0 && (args[0] == "--version" || args[0] == "-version") {
		args[0] = "version"
	}
	command := "open"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		command, args = args[0], args[1:]
	}
	f := flag.NewFlagSet("saya", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.Usage = func() {}
	port := f.Int("port", 0, "")
	bind := f.String("listen", "", "")
	network := f.Bool("network", false, "")
	from := f.String("from", "", "")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Print(help)
			return nil
		}
		return err
	}
	if rest := f.Args(); len(rest) > 0 {
		return leftover(command, args, rest)
	}
	if f.NFlag() != 0 && command != "open" && command != "serve" {
		return fmt.Errorf("%s does not accept server options", command)
	}
	hasBind := false
	f.Visit(func(opt *flag.Flag) {
		if opt.Name == "listen" {
			hasBind = true
		}
	})
	if hasBind && (!*network || net.ParseIP(*bind) == nil || net.ParseIP(*bind).IsUnspecified()) {
		return errors.New("--listen requires --network and a specific local IP address")
	}
	if *port < 0 || *port > 65535 || (*network && *port == 65535) {
		return errors.New("invalid port or no room for the network port")
	}
	switch command {
	case "help":
		fmt.Print(help)
		return nil
	case "version":
		fmt.Println("Saya " + saya.Version)
		return nil
	}
	home, err := saya.DefaultHome()
	if err != nil {
		return err
	}
	switch command {
	case "open":
		moveIn(home, args)
		err := serveBound(home, *port, *network, *bind, *from, true)
		if err != nil {
			showProblem(home, err) // after a double click there is no terminal to read it in
		}
		return err
	case "serve":
		return serveBound(home, *port, *network, *bind, *from, false)
	case "check":
		return check(home, machine.Live())
	case "install":
		bin, how, err := install()
		switch {
		case err != nil:
		case how == kept:
			fmt.Println("The same or a newer Saya is installed already, so it was kept. The program is", bin)
		case how == differs:
			fmt.Println("Another build of Saya " + saya.Version + " is installed already, so it was kept. The program is " + bin)
		case how == updated:
			fmt.Println("Saya was updated to " + saya.Version + ". The program is " + bin)
		default:
			fmt.Println("Saya is in your applications menu now. The program is", bin)
		}
		return err
	}
	return fmt.Errorf("there is no command %q; try: saya help", command)
}

// leftover explains the words that are left after the options. A command
// after the options, as in "saya --port 8499 serve", would otherwise be lost.
func leftover(command string, args, rest []string) error {
	if command == "open" && slices.Contains(commands, rest[0]) {
		if rest[0] != "serve" && rest[0] != "open" {
			return fmt.Errorf("%s does not accept server options; try: saya %s", rest[0], rest[0])
		}
		line := append([]string{"saya", rest[0]}, args[:len(args)-len(rest)]...)
		line = append(line, rest[1:]...)
		return fmt.Errorf("there is no command %q here; put the command first: %s", rest[0], strings.Join(line, " "))
	}
	return fmt.Errorf("unexpected argument %q; try: saya help", rest[0])
}

// listen takes the port that was asked for, or the first free one of Saya's
// own from first on. When it had to take another one, note says so.
func listen(port *int, first int) (l net.Listener, note string, err error) {
	if *port != 0 {
		l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *port))
		if err != nil {
			return nil, "", portTaken{*port, err}
		}
		return l, "", nil
	}
	var last error
	for p := first; p < first+100; p += 10 {
		l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p))
		if err == nil {
			*port = p
			if p != first {
				note = fmt.Sprintf("Port %d is used by another program, so Saya uses %d. Point your modules at http://127.0.0.1:%d/v1.", first, p, p)
			}
			return l, note, nil
		}
		last = err
	}
	return nil, "", noFreePort{last}
}

// The ways in which Saya can fail to start, for the page that says so.
type portTaken struct {
	port int
	err  error
}

func (p portTaken) Error() string {
	return fmt.Sprintf("Port %d is used by another program. Choose another with --port: %v", p.port, p.err)
}
func (p portTaken) Unwrap() error { return p.err }

type noFreePort struct{ err error }

func (p noFreePort) Error() string { return "No free port was found: " + p.err.Error() }
func (p noFreePort) Unwrap() error { return p.err }

var errNoAnswer = errors.New("Saya is already running, but it does not answer")

// makeHome makes Saya's folder, and keeps others out of one that is there
// already, such as a SAYA_HOME made by hand.
func makeHome(home saya.Home) error {
	if err := os.MkdirAll(string(home), 0o700); err != nil {
		return err
	}
	return os.Chmod(string(home), 0o700)
}

func serveBound(home saya.Home, port int, network bool, bind, from string, window bool) error {
	if err := makeHome(home); err != nil {
		return err
	}
	lock, err := os.OpenFile(home.Lock(), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	take := func() bool { return syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil }
	var wait time.Duration
	if afterUpdate() { // the Saya that was replaced may still be unloading its models
		wait = 2 * time.Minute
	}
	if !waitForLock(take, wait, 200*time.Millisecond, func() { fmt.Println("Waiting for the earlier Saya to finish…") }) {
		if window {
			if at := windowOfRunning(home, 10*time.Second); at != "" {
				// Without a browser, as on a server, the address is enough.
				showWindow(os.Stdout, func(link string) error { return open(home, link) }, at, at)
				return nil
			}
			return errNoAnswer
		}
		return errors.New("Saya is already running")
	}
	listener, note, err := listen(&port, firstPort)
	if err != nil {
		return err
	}
	defer listener.Close()
	if note != "" {
		fmt.Println(note)
	}
	address := fmt.Sprintf("http://127.0.0.1:%d", port)
	lock.Truncate(0)
	lock.WriteAt([]byte(address), 0)

	e, err := saya.New(home, machine.Live())
	if err != nil {
		return err
	}
	defer e.Close()
	logs := log.New(e.Log(), "", log.LstdFlags)
	if note != "" {
		logs.Print(note)
	}
	e.Address = address
	if err := e.WriteControl(); err != nil {
		return err
	}
	defer e.RemoveControl()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	main := &http.Server{Handler: e.ForUser(stop), ErrorLog: logs, ReadHeaderTimeout: 20 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10}
	ended := make(chan error, 2)
	if network {
		addr := net.JoinHostPort(bind, fmt.Sprint(port+1))
		remote, err := net.Listen("tcp", addr)
		if err != nil {
			logs.Printf("Network listener %s failed: %v", addr, err)
			if errors.Is(err, syscall.EADDRINUSE) {
				return portTaken{port + 1, err}
			}
			return err
		}
		defer remote.Close()
		certPath, keyPath, err := gateway.Certificate(home.TLS())
		if err != nil {
			return err
		}
		pair, err := tls.LoadX509KeyPair(certPath, keyPath)
		if err != nil {
			return err
		}
		if pair.Leaf == nil {
			return errors.New("could not read the module server certificate")
		}
		if bind != "" && pair.Leaf.VerifyHostname(bind) != nil {
			return fmt.Errorf("the local network certificate does not cover %s", bind)
		}
		pin, err := gateway.KeyPin(home.TLS())
		if err != nil {
			return err
		}
		// The certificate is renewed while Saya runs, for a new address or before it ends.
		outside := &http.Server{Addr: addr, Handler: e.ForModules(), ErrorLog: logs, ReadHeaderTimeout: 20 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10,
			TLSConfig: &tls.Config{GetCertificate: gateway.Renewing(home.TLS()), MinVersion: tls.VersionTLS12}}
		go func() { ended <- outside.ServeTLS(remote, "", "") }()
		defer outside.Close()
		logs.Printf("Network listener ready at %s", remote.Addr())
		ips := gateway.Addresses()
		if bind != "" {
			ips = []net.IP{net.ParseIP(bind)}
		}
		for _, ip := range ips {
			if pair.Leaf.VerifyHostname(ip.String()) != nil {
				continue
			}
			fmt.Printf("Modules on other computers: https://%s\n", net.JoinHostPort(ip.String(), fmt.Sprint(port+1)))
		}
		fmt.Printf("They must trust %s, or check that the server's key is %s\n", filepath.Join(home.TLS(), gateway.AuthorityFile), pin)
	}
	go func() { ended <- main.Serve(listener) }()
	defer main.Close()
	if from != "" {
		if err := e.Setup(from); err != nil {
			fmt.Fprintln(os.Stderr, "The engine could not be set up from that folder:", err)
		}
	}
	go e.Run()
	_ = os.Remove(filepath.Join(string(home), "problem.html"))
	logs.Print("Saya is running at ", address)
	fmt.Println("Saya is running at", address)
	if window {
		at := e.WindowAddress()
		// The launcher's code works for 30 seconds, and then the file has no use.
		time.AfterFunc(40*time.Second, func() { home.RemoveLauncher(strings.TrimPrefix(at, address+"/open?c=")) })
		showWindow(os.Stdout, func(link string) error { return open(home, link) }, at, at+news())
	} else {
		fmt.Printf("To open the window, run %q without arguments.\n", os.Args[0])
	}
	select {
	case <-ctx.Done():
		err = nil
	case err = <-ended:
	}
	fmt.Println("Saya is stopping.")
	logs.Print("Saya is stopping.")
	if err != nil {
		logs.Printf("Server error: %v", err)
	}
	return err
}

// afterUpdate says whether this Saya was started in place of an older one.
func afterUpdate() bool {
	v := os.Getenv("SAYA_UPDATED")
	os.Unsetenv("SAYA_UPDATED") // not for the programs Saya starts
	return v != ""
}

// waitForLock takes the lock, or keeps trying for a while when wait is more
// than nothing, and says once that it waits.
func waitForLock(take func() bool, wait, every time.Duration, say func()) bool {
	if take() {
		return true
	}
	if wait <= 0 {
		return false
	}
	say()
	for end := time.Now().Add(wait); time.Now().Before(end); {
		time.Sleep(every)
		if take() {
			return true
		}
	}
	return false
}

// showWindow opens the window at link, or says where to open it by hand
// when no browser can be opened, as on a computer without a screen.
func showWindow(w io.Writer, show func(string) error, at, link string) {
	if show(link) != nil {
		fmt.Fprintln(w, "Open this address in a browser within 30 seconds:", at)
		fmt.Fprintln(w, "It works once. Run saya again for a new one.")
	}
}

// open shows Saya in a window of its own when a browser can do that, else in a tab.
// The browser gets a launcher file in Saya's folder, never the address itself.
func open(home saya.Home, address string) error {
	h, _ := os.UserHomeDir()
	return opener{look: exec.LookPath, file: isProgram, start: start, run: try, home: h, launch: home.WriteLauncher}.open(address)
}

// Browsers that can show a page as an app window of its own, by command and as Flatpak.
var (
	appBrowsers = []string{"chromium", "chromium-browser", "google-chrome-stable", "google-chrome", "google-chrome-beta", "google-chrome-unstable",
		"brave", "brave-browser", "brave-browser-stable", "vivaldi-stable", "vivaldi", "microsoft-edge-stable", "microsoft-edge"}
	flatpakBrowsers = []string{"org.chromium.Chromium", "com.google.Chrome", "com.brave.Browser", "com.vivaldi.Vivaldi", "com.microsoft.Edge",
		"io.github.ungoogled_software.ungoogled_chromium"}
)

var errNoBrowser = errors.New("no web browser could be opened")

// opener finds a way to show the window. Its parts are replaced in tests.
type opener struct {
	look   func(string) (string, error)            // finds a command
	file   func(string) bool                       // is there a program at this path
	start  func(name string, args ...string) error // starts a program and leaves it running
	run    func(name string, args ...string) error // runs a program and waits a moment for its answer
	home   string
	launch func(address string) (string, error) // writes a page that leads to the address, and gives the page's address
}

func (o opener) open(address string) error {
	// Other accounts can read a program's command line, so the browser is
	// given a file that only the user can read, which leads to the address.
	page, err := o.launch(address)
	if err != nil {
		return err
	}
	address = page
	// --class groups the window under Saya's icon, with StartupWMClass in the menu entry.
	app := []string{"--app=" + address, "--class=saya"}
	for _, b := range appBrowsers {
		if p, err := o.look(b); err == nil {
			return o.start(p, app...)
		}
	}
	for _, id := range flatpakBrowsers {
		for _, dir := range []string{filepath.Join(o.home, ".local", "share", "flatpak", "exports", "bin"), "/var/lib/flatpak/exports/bin"} {
			if p := filepath.Join(dir, id); o.file(p) {
				return o.start(p, app...)
			}
		}
	}
	// The user's own browser, in a tab.
	if o.run("xdg-open", address) == nil || o.run("gio", "open", address) == nil {
		return nil
	}
	if b := defaultBrowser(); b != "" && o.run("gtk-launch", b, address) == nil {
		return nil
	}
	// No browser opens: a double click has no terminal, so say where Saya is in a message.
	title, text := "Saya is running", "Open "+address+" in your web browser to see Saya."
	for _, m := range [][]string{
		{"notify-send", "--app-name=Saya", "--icon=saya", title, text},
		{"kdialog", "--title", title, "--msgbox", text},
		{"zenity", "--info", "--title=" + title, "--text=" + text},
	} {
		if p, err := o.look(m[0]); err == nil && o.start(p, m[1:]...) == nil {
			break
		}
	}
	return errNoBrowser
}

// defaultBrowser is the menu entry of the user's web browser, such as "firefox".
func defaultBrowser() string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, "xdg-settings", "get", "default-web-browser").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(strings.TrimSpace(string(b)), ".desktop")
}

func isProgram(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir() && st.Mode()&0o111 != 0
}

// try runs a program that hands the address on to a browser. One that fails
// says so at once; one that is still running after a moment has opened it.
func try(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	select {
	case err := <-ended:
		return err
	case <-time.After(3 * time.Second):
		return nil
	}
}

func start(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

// lockTaken says whether a Saya runs with this folder. It holds the lock for
// no longer than it takes to ask.
func lockTaken(home saya.Home) bool {
	lock, err := os.Open(home.Lock())
	if err != nil {
		return false
	}
	defer lock.Close()
	return syscall.Flock(int(lock.Fd()), syscall.LOCK_SH|syscall.LOCK_NB) != nil
}

// check reads the computer itself rather than starting an engine, which
// could change Saya's records while another Saya runs with them.
func check(home saya.Home, source machine.Source) error {
	if lockTaken(home) {
		fmt.Println("Saya is running; showing what it sees without changing its records.")
	}
	m := machine.Scan(source, home.Models())
	builds := llama.Suitable(m)
	fmt.Printf("System     %s\nProcessor  %s, %d cores\nMemory     %.0f GiB\nDrive      %.0f GB free\n", m.OS.Name, m.CPU.Model, m.CPU.Cores, machine.GiB(m.Memory.Usable()), float64(m.Disk.Free)/1e9)
	for _, c := range m.Cards {
		fmt.Printf("Card       %s, %.0f GiB\n", c.Name, machine.GiB(c.Memory))
		if c.Problem != "" {
			fmt.Println("           " + c.Problem)
		}
	}
	if len(m.Cards) == 0 {
		fmt.Println("Card       none found")
	}
	if c := basalt.Choose(m); c.Engine != "" {
		fmt.Println("Engine     " + basalt.Name(c.Engine) + " first")
	} else {
		fmt.Println("           " + c.Why)
	}
	fmt.Println("           llama.cpp as the last resort (" + strings.Join(builds, ", compared with ") + ")")
	for _, w := range m.Warnings {
		fmt.Println("Note       " + w)
	}
	return nil
}
