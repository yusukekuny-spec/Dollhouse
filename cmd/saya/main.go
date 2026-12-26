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
	"strings"
	"syscall"
	"time"

	"dollhouse/engine/internal/basalt"
	"dollhouse/engine/internal/gateway"
	"dollhouse/engine/internal/machine"
	"dollhouse/engine/internal/saya"
)

const help = `Saya runs AI models as fast as this computer can, and shares it with your modules.

  saya             start Saya and open its window
  saya serve       start Saya without a window
  saya check       show what Saya sees on this computer
  saya install     add Saya to the applications menu

Options for "saya" and "saya serve":
  --port N         use another port than 8411
  --network        also let modules on other computers connect, encrypted, on port 8412
  --from FOLDER    take the engine's files from a folder instead of the internet
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "saya:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	command := "open"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		command, args = args[0], args[1:]
	}
	f := flag.NewFlagSet("saya", flag.ContinueOnError)
	f.Usage = func() { fmt.Print(help) }
	port := f.Int("port", 8411, "")
	network := f.Bool("network", false, "")
	from := f.String("from", "", "")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	home, err := saya.DefaultHome()
	if err != nil {
		return err
	}
	switch command {
	case "open", "serve":
		return serve(home, *port, *network, *from, command == "open")
	case "check":
		return check(home)
	case "install":
		return install()
	case "help":
		fmt.Print(help)
		return nil
	}
	return fmt.Errorf("there is no command %q; try: saya help", command)
}

func serve(home saya.Home, port int, network bool, from string, window bool) error {
	address := fmt.Sprintf("http://127.0.0.1:%d", port)
	if err := os.MkdirAll(string(home), 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(home.Lock(), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		b, _ := io.ReadAll(lock)
		if window && len(b) > 0 {
			return open(strings.TrimSpace(string(b)))
		}
		return errors.New("Saya is already running")
	}
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return fmt.Errorf("port %d is used by another program; choose one with --port: %w", port, err)
	}
	lock.Truncate(0)
	lock.WriteAt([]byte(address), 0)

	e, err := saya.New(home, machine.Live())
	if err != nil {
		return err
	}
	e.Address = address
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	quiet := log.New(io.Discard, "", 0)
	main := &http.Server{Handler: e.ForUser(stop), ErrorLog: quiet, ReadHeaderTimeout: 20 * time.Second}
	ended := make(chan error, 2)
	go func() { ended <- main.Serve(listener) }()
	if network {
		cert, key, err := gateway.Certificate(home.TLS())
		if err != nil {
			return err
		}
		pair, err := tls.LoadX509KeyPair(cert, key)
		if err != nil {
			return err
		}
		outside := &http.Server{Addr: fmt.Sprintf(":%d", port+1), Handler: e.ForModules(), ErrorLog: quiet, ReadHeaderTimeout: 20 * time.Second,
			TLSConfig: &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}}
		go func() { ended <- outside.ListenAndServeTLS("", "") }()
		defer outside.Close()
		for _, ip := range gateway.Addresses() {
			fmt.Printf("Modules on other computers: https://%s\n", net.JoinHostPort(ip.String(), fmt.Sprint(port+1)))
		}
		fmt.Printf("They must trust %s\n", filepath.Join(home.TLS(), gateway.AuthorityFile))
	}
	if from != "" {
		if err := e.Setup(from); err != nil {
			fmt.Fprintln(os.Stderr, "The engine could not be set up from that folder:", err)
		}
	}
	go e.Run()
	fmt.Println("Saya is running at", address)
	if window {
		if err := open(address); err != nil {
			fmt.Println("Open that address in a browser.")
		}
	}
	select {
	case <-ctx.Done():
		err = nil
	case err = <-ended:
	}
	fmt.Println("Saya is stopping.")
	e.Close()
	main.Close()
	return err
}

// open shows Saya in a window of its own when a browser can do that, else in a tab.
func open(address string) error {
	for _, b := range []string{"chromium", "google-chrome-stable", "google-chrome", "brave", "brave-browser", "vivaldi-stable", "microsoft-edge-stable"} {
		if p, err := exec.LookPath(b); err == nil {
			return start(p, "--app="+address)
		}
	}
	return start("xdg-open", address)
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

func check(home saya.Home) error {
	e, err := saya.New(home, machine.Live())
	if err != nil {
		return err
	}
	m, builds := e.Check()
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

// install copies the program to the user's own programs and adds a menu entry.
func install() error {
	h, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	bin := filepath.Join(h, ".local", "bin", "saya")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		return err
	}
	if self != bin {
		b, err := os.ReadFile(self)
		if err != nil {
			return err
		}
		if err := os.WriteFile(bin+".new", b, 0o755); err != nil {
			return err
		}
		if err := os.Rename(bin+".new", bin); err != nil { // also works while Saya runs
			return err
		}
	}
	icon := filepath.Join(h, ".local", "share", "icons", "hicolor", "scalable", "apps", "saya.svg")
	entry := filepath.Join(h, ".local", "share", "applications", "saya.desktop")
	for _, p := range []string{icon, entry} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
	}
	if err := os.WriteFile(icon, saya.Icon(), 0o644); err != nil {
		return err
	}
	text := "[Desktop Entry]\nType=Application\nName=Saya\nComment=Run AI models and share them with your modules\nExec=\"" + bin + "\"\nIcon=saya\nCategories=Development;Utility;\nTerminal=false\n"
	if err := os.WriteFile(entry, []byte(text), 0o644); err != nil {
		return err
	}
	fmt.Println("Saya is in your applications menu now. The program is", bin)
	return nil
}
