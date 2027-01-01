// Command saya starts the engine and opens its window.
package main

import (
	"context"
	"crypto/tls"
	_ "embed"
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
  saya quit        stop Saya and its running models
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
var commands = []string{"open", "serve", "quit", "check", "install", "version", "help"}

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
	case "quit":
		return quit(home)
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
			if at, version := windowOfRunning(home, 10*time.Second); at != "" {
				if newer(saya.Version, version) { // as when a package was upgraded while Saya ran
					older := "An older Saya"
					if version != "" {
						older = "Saya " + version
					}
					fmt.Printf("%s is still running, so it opens. Quit it and open Saya again to use Saya %s.\n", older, saya.Version)
					if hasDesktop(os.Getenv) {
						notify(older+" is still running", "Quit it and open Saya again to use Saya "+saya.Version+".")
					}
				}
				// Without a desktop, as on a server, the address is enough.
				showWindow(os.Stdout, desktopOpener(home, "attached"), at, at)
				return nil
			}
			if !take() { // else the Saya that runs was stopping, and is gone now
				return errNoAnswer
			}
		} else {
			return errors.New("Saya is already running")
		}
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
	// The engines and modules stop first, while the signal handler still
	// keeps a second Ctrl-C from cutting that short and a later start of Saya
	// still finds the control file and hears that Saya stops. Then the control
	// file goes, and last the web servers, which get a moment for their answers.
	stop := func() {}
	var servers []*http.Server
	defer func() {
		e.Close()
		stop()
		e.RemoveControl()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		for _, s := range servers {
			if s.Shutdown(ctx) != nil {
				s.Close()
			}
		}
	}()
	logs := log.New(e.Log(), "", log.LstdFlags)
	if note != "" {
		logs.Print(note)
	}
	e.Address = address
	if self, err := os.Executable(); err == nil && oldCopy(self) != nil {
		e.OfferOldCopy(func() error { return removeOldCopy(self) })
	}
	if err := e.WriteControl(); err != nil {
		return err
	}
	// Closing the terminal that runs Saya sends SIGHUP. It stops Saya cleanly too.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	main := &http.Server{Handler: e.ForUser(stop), ErrorLog: logs, ReadHeaderTimeout: 20 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10}
	servers = append(servers, main)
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
		authorityFile := filepath.Join(home.TLS(), gateway.AuthorityFile)
		replaced := func(why string) {
			e.Notice(fmt.Sprintf("Saya made a new network authority because the old one %s. Computers that trust %s must be given the new file; computers that check the server's key need nothing.", why, authorityFile))
		}
		certPath, keyPath, err := gateway.Certificate(home.TLS(), replaced)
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
			TLSConfig: &tls.Config{GetCertificate: gateway.Renewing(home.TLS(), replaced), MinVersion: tls.VersionTLS12}}
		// Callers need no key to connect, so how many connections they hold is
		// capped: enough for several modules on one computer, each with eight
		// requests under way, and never all of Saya's open files.
		go func() { ended <- outside.ServeTLS(gateway.LimitConnections(remote, 256, 64), "", "") }()
		servers = append(servers, outside)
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
		fmt.Printf("They should check that the server's key is %s, or trust %s\n", pin, authorityFile)
	}
	go func() { ended <- main.Serve(listener) }()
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
		// The window's code works for 30 seconds, and then the address has no use.
		showWindow(os.Stdout, desktopOpener(home, "desktop"), at, at+news())
	} else {
		self, _ := os.Executable()
		fmt.Println(openHint(self))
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

// opener is how Saya shows its window: the window itself, or the web browser
// when the window does not come up, and a notification that says so.
type opener struct {
	desktop bool // false over SSH or on a server, where nothing can be shown
	window  func(link string) error
	browser func(link string) error
	notify  func(title, text string)
}

func desktopOpener(home saya.Home, mode string) opener {
	return opener{
		desktop: hasDesktop(os.Getenv),
		window:  func(link string) error { return open(home, link, mode) },
		browser: func(link string) error { return inBrowser(home, link) },
		notify:  notify,
	}
}

// showWindow opens the window at link. Without a desktop it says where to open
// it by hand. When the window does not come up, the address opens in the web
// browser instead, and is printed too, in case no browser opens either.
func showWindow(w io.Writer, o opener, at, link string) {
	if o.desktop {
		err := o.window(link)
		if err == nil {
			return
		}
		fmt.Fprintf(w, "Saya's window did not open: %v.\n", err)
		// The notification never holds the address: other accounts can read
		// the command line of the program that shows it.
		if o.browser(link) == nil {
			fmt.Fprintln(w, "Saya opened in your web browser instead.")
			o.notify("Saya opened in your web browser", "Its own window could not open on this desktop.")
		} else {
			o.notify("Saya's window could not open", "Run saya in a terminal to get an address that opens it in a web browser.")
		}
	}
	fmt.Fprintln(w, "Open this address in a browser within 30 seconds:", at)
	fmt.Fprintln(w, "It works once. Run saya again for a new one.")
}

//go:embed window.py
var windowSource string

// windowCommand starts the private GTK window. It is a variable for tests.
var windowCommand = func() *exec.Cmd {
	cmd := exec.Command("/usr/bin/python3", "-I", "-c", windowSource)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stderr = os.Stderr
	return cmd
}

// windowWait is how long the window may take to come up. It is a variable for tests.
var windowWait = 5 * time.Second

// open starts the window at address and returns once it is on the screen, or
// with an error when it does not come up. The single-use address goes through
// a private pipe, never through argv, and the window answers through another
// one, whose number it finds in SAYA_READY_FD.
func open(home saya.Home, address, mode string) error {
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := windowCommand()
	cmd.Args = append(cmd.Args, bin, filepath.Join(string(home), "saya.control"), mode)
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	ready, signal, err := os.Pipe()
	if err != nil {
		in.Close()
		return err
	}
	cmd.ExtraFiles = []*os.File{signal} // the window's fd 3
	cmd.Env = append(cmd.Environ(), "SAYA_READY_FD=3")
	err = cmd.Start()
	signal.Close()
	if err != nil {
		ready.Close()
		in.Close()
		return err
	}
	io.WriteString(in, address) // a window that has ended already says so below
	in.Close()
	return waitForWindow(cmd, ready, windowWait)
}

// waitForWindow waits until the window says that it is on the screen, ends,
// or takes longer than wait.
func waitForWindow(cmd *exec.Cmd, ready *os.File, wait time.Duration) error {
	shown := make(chan bool, 1)
	go func() {
		b := make([]byte, 1)
		n, _ := ready.Read(b)
		ready.Close()
		shown <- n == 1
	}()
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	timeout := time.NewTimer(wait)
	defer timeout.Stop()
	for {
		select {
		case ok := <-shown:
			if ok {
				return nil
			}
			shown = nil // it closed the pipe without a word, so its end says how it went
		case err := <-ended:
			if shown != nil {
				select { // what it wrote before it ended is still in the pipe
				case ok := <-shown:
					if ok {
						return nil
					}
				case <-time.After(time.Second):
				}
			}
			if err != nil {
				return fmt.Errorf("the window ended at once (%v)", err)
			}
			// A second window hands over to the one that is open already
			// and ends without a word; that one comes to the front.
			return nil
		case <-timeout.C:
			// A window that came up later would take the one-time code
			// from the browser, so it is stopped.
			syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			return fmt.Errorf("the window did not come up within %v", wait)
		}
	}
}

// inBrowser opens address in the default web browser. The browser gets the
// launcher page in Saya's folder, which only the user can read, rather than
// the address, because every account can read a program's command line.
func inBrowser(home saya.Home, address string) error {
	page, err := home.WriteLauncher(address)
	if err != nil {
		return err
	}
	return show(page)
}

// show opens a file or address with the desktop's default program.
func show(target string) error {
	err := errors.New("no program that opens files was found")
	for _, c := range [][]string{{"xdg-open", target}, {"gio", "open", target}} {
		if _, look := exec.LookPath(c[0]); look != nil {
			continue
		}
		cmd := exec.Command(c[0], c[1:]...)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		cmd.Stderr = os.Stderr
		if err = briefly(cmd, 10*time.Second); err == nil {
			return nil
		}
	}
	return err
}

// notify shows a desktop notification, when the desktop has a way to.
func notify(title, text string) {
	if _, err := exec.LookPath("notify-send"); err == nil {
		briefly(exec.Command("notify-send", title, text), 3*time.Second)
	}
}

// briefly runs cmd and waits for it for a while. A program that is still
// running then, such as a browser that xdg-open started in its place, counts
// as started.
func briefly(cmd *exec.Cmd, wait time.Duration) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	select {
	case err := <-ended:
		return err
	case <-time.After(wait):
		return nil
	}
}

// quit stops the Saya that runs with this folder. That none runs is no
// failure: there is nothing to stop.
func quit(home saya.Home) error {
	r, err := saya.FindRunning(home)
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err = r.Quit(ctx); err == nil {
			return nil
		}
	}
	if !lockTaken(home) { // no Saya holds the folder, whatever an old control file says
		fmt.Println("Saya is not running.")
		return nil
	}
	return fmt.Errorf("Saya is running, but it did not answer: %w", err)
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

// gb writes an amount of memory as the window does: 15.7 GB, or 128 GB from 100 on.
func gb(bytes uint64) string {
	if g := machine.GiB(bytes); g < 100 {
		return fmt.Sprintf("%.1f GB", g)
	}
	return fmt.Sprintf("%.0f GB", machine.GiB(bytes))
}

// check reads the computer itself rather than starting an engine, which
// could change Saya's records while another Saya runs with them.
func check(home saya.Home, source machine.Source) error {
	if lockTaken(home) {
		fmt.Println("Saya is running; showing what it sees without changing its records.")
	}
	m := machine.Scan(source, home.Models())
	builds := llama.Suitable(m)
	fmt.Printf("System     %s\nProcessor  %s, %d cores\nMemory     %s\nDrive      %.0f GB free\n", m.OS.Name, m.CPU.Model, m.CPU.Cores, gb(m.Memory.Usable()), float64(m.Disk.Free)/1e9)
	for _, c := range m.Cards {
		fmt.Printf("Card       %s, %s\n", c.Name, gb(c.Memory))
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
