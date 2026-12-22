package cli

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"dollhouse/engine/internal/gateway"
	"dollhouse/engine/internal/state"
)

// serve runs the shared address in the foreground. Other commands start it in
// the background; a service manager can run it directly.
func (a *App) serve(ctx context.Context, args []string) error {
	f := a.flags("serve", "Runs the address that apps connect to. Normally \"engine start\" does this for you.")
	if _, err := parse(f, args, 0); err != nil {
		return err
	}
	st, err := a.Store.Load()
	if err != nil {
		return err
	}
	return gateway.Run(ctx, a.Store, st.Listen, log.New(a.Err, "", log.LstdFlags))
}

func baseURL(st state.State) string {
	host, port, _ := net.SplitHostPort(st.Listen)
	if gateway.IsLocal(st.Listen) {
		return "http://" + st.Listen
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsUnspecified() {
		host, _ = os.Hostname()
		if ips := gateway.Addresses(); len(ips) > 0 {
			host = ips[0].String()
		}
	}
	return "https://" + net.JoinHostPort(host, port)
}

// background runs "engine serve" as its own process.
type background struct{}

func (background) Running(s state.Store) bool {
	_, _, ok := process(s)
	return ok
}

// process finds the running address. The number in the file may belong to
// another program after a restart, so what it runs is checked as well.
func process(s state.Store) (pid int, listen string, ok bool) {
	b, err := os.ReadFile(s.Path("serve.pid"))
	if err != nil {
		return 0, "", false
	}
	f := strings.Fields(string(b))
	if len(f) != 2 {
		return 0, "", false
	}
	pid, err = strconv.Atoi(f[0])
	if err != nil || pid <= 1 {
		return 0, "", false
	}
	cmdline, err := os.ReadFile(filepath.Join("/proc", f[0], "cmdline"))
	argv := strings.Split(strings.TrimRight(string(cmdline), "\x00"), "\x00")
	if err != nil || len(argv) != 2 || argv[1] != "serve" {
		return 0, "", false
	}
	return pid, f[1], true
}

func (b background) Start(s state.Store, st state.State) error {
	if _, listen, ok := process(s); ok {
		if listen == st.Listen {
			return nil
		}
		if err := b.Stop(s); err != nil {
			return err
		}
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	logPath := s.Path("serve.log")
	out, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	cmd := exec.Command(self, "serve")
	cmd.Env = append(os.Environ(), "ENGINE_HOME="+s.Home)
	cmd.Dir = s.Home
	cmd.Stdout, cmd.Stderr = out, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // it outlives this command
	if err := cmd.Start(); err != nil {
		return err
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	_, port, _ := net.SplitHostPort(st.Listen)
	for range 50 {
		select {
		case <-ended:
			return fmt.Errorf("it stopped at once; the reason is at the end of %s", logPath)
		case <-time.After(100 * time.Millisecond):
		}
		if c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", port), time.Second); err == nil {
			c.Close()
			return os.WriteFile(s.Path("serve.pid"), fmt.Appendf(nil, "%d %s\n", cmd.Process.Pid, st.Listen), 0o600)
		}
	}
	cmd.Process.Kill()
	return errors.New("it did not open within 5 seconds")
}

func (background) Stop(s state.Store) error {
	pid, _, ok := process(s)
	if ok {
		if err := syscall.Kill(pid, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
			return err
		}
		for range 120 {
			if _, _, ok = process(s); !ok {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if ok {
			return errors.New("the address for apps did not close")
		}
	}
	err := os.Remove(s.Path("serve.pid"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
