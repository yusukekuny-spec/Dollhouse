package saya

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	mt "dollhouse/engine/internal/machine/machinetest"
)

func stillRuns(pid int) bool { return syscall.Kill(pid, 0) == nil && !zombie(pid) }

func gone(t *testing.T, pid int, within time.Duration) bool {
	t.Helper()
	for end := time.Now().Add(within); stillRuns(pid); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			return false
		}
	}
	return true
}

// A module's program that a shell started outlives a Saya that is killed,
// because Pdeathsig reaches only the shell. The next Saya stops it, and says
// so (review lane 4, M1).
func TestTheNextSayaStopsAModuleThatACrashedSayaLeft(t *testing.T) {
	if home := os.Getenv("SAYA_CRASH_HOME"); home != "" {
		// The Saya that crashes: it starts a module the way Connect does.
		e := &Engine{Home: Home(home), unfit: map[string][]Unfit{}}
		os.MkdirAll(e.Home.Logs(), 0o700)
		stop, _, err := e.spawn(shell("sleep 300; true", ""), "misa")
		if err != nil || stop == nil {
			os.Exit(2)
		}
		os.Stdout.WriteString("started\n")
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	home := Home(t.TempDir())
	saya := exec.Command(os.Args[0], "-test.run=^TestTheNextSayaStopsAModuleThatACrashedSayaLeft$")
	saya.Env = append(os.Environ(), "SAYA_CRASH_HOME="+string(home))
	out, _ := saya.StdoutPipe()
	if err := saya.Start(); err != nil {
		t.Fatal(err)
	}
	if line, _ := bufio.NewReader(out).ReadString('\n'); line != "started\n" {
		saya.Process.Kill()
		t.Fatalf("the first Saya said %q", line)
	}
	g, ok := readGroup(filepath.Join(home.groups(), "misa.pgid"))
	if !ok {
		saya.Process.Kill()
		t.Fatal("the module's process group was not written down")
	}
	defer syscall.Kill(-g.pgid, syscall.SIGKILL)
	time.Sleep(200 * time.Millisecond) // let the shell start sleep
	b, _ := os.ReadFile("/proc/" + strconv.Itoa(g.pgid) + "/task/" + strconv.Itoa(g.pgid) + "/children")
	kids := strings.Fields(string(b))
	if len(kids) == 0 {
		saya.Process.Kill()
		t.Skip("this shell runs its last command in its own place, so nothing is left behind")
	}
	program, _ := strconv.Atoi(kids[0])
	saya.Process.Kill() // no Close runs
	saya.Wait()
	if !gone(t, g.pgid, 2*time.Second) {
		t.Fatal("the shell outlived the Saya that started it")
	}
	if !stillRuns(program) {
		t.Skip("nothing was left behind")
	}
	e, err := New(home, mt.Computer{RAMGiB: 16, DiskGB: 100}.Source(t))
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if !gone(t, program, 2*time.Second) {
		t.Errorf("the module's program (pid %d) still runs after the next Saya started", program)
	}
	if _, err := os.Stat(filepath.Join(home.groups(), "misa.pgid")); err == nil {
		t.Error("the record was kept")
	}
	if ev := e.Snapshot().Events; len(ev) == 0 || !strings.Contains(ev[len(ev)-1].Text, "Saya stopped the program of misa") {
		t.Errorf("events: %+v", ev)
	}
}

// A record is only followed while it can be shown to be Saya's own: a group
// whose first process started at another time, or a record from before a
// restart of the computer, belongs to another program now.
func TestLeftoversThatAreNotSayasAreLeftAlone(t *testing.T) {
	home := Home(t.TempDir())
	other := exec.Command("sleep", "300")
	other.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { other.Process.Kill(); other.Wait() }()
	pgid, sid, start, ok := processInfo(other.Process.Pid)
	if !ok {
		t.Fatal("the process could not be read")
	}
	os.MkdirAll(home.groups(), 0o700)
	for name, g := range map[string]group{
		"later":  {pgid, sid, start + 1, bootID()},
		"reboot": {pgid, sid, start, "another-boot"},
		"other":  {pgid, sid + 1, start, bootID()},
	} {
		os.WriteFile(filepath.Join(home.groups(), name+".pgid"), []byte(strconv.Itoa(g.pgid)+" "+strconv.Itoa(g.sid)+" "+strconv.FormatUint(g.start, 10)+" "+g.boot+"\n"), 0o600)
	}
	if stopped := home.stopLeftovers(); len(stopped) != 0 {
		t.Errorf("stopped %v", stopped)
	}
	if !stillRuns(other.Process.Pid) {
		t.Fatal("another program was stopped")
	}
	if left, _ := filepath.Glob(filepath.Join(home.groups(), "*")); len(left) != 0 {
		t.Errorf("records left: %v", left)
	}
	// Its own record, written as spawn does, is followed and then taken away.
	if _, err := home.recordGroup("mine", other.Process.Pid); err != nil {
		t.Fatal(err)
	}
	home.forgetGroup("mine", other.Process.Pid+1) // another start's stop leaves it
	if stopped := home.stopLeftovers(); len(stopped) != 1 || stopped[0] != "mine" {
		t.Errorf("stopped %v", stopped)
	}
	other.Wait()
	if !gone(t, other.Process.Pid, 2*time.Second) {
		t.Error("Saya's own leftover still runs")
	}
}

// Close waits for setups and downloads that run by themselves, so that none
// writes a file or starts a program after it (review lane 4, L3).
func TestCloseWaitsForSetupsAndDownloads(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	var finished atomic.Bool
	e.background(func() {
		<-e.ctx.Done()
		time.Sleep(200 * time.Millisecond) // a download that writes its last part
		finished.Store(true)
	})
	e.Close()
	if !finished.Load() {
		t.Error("Close returned while a setup still ran")
	}
	var late atomic.Bool
	e.background(func() { late.Store(true) })
	time.Sleep(50 * time.Millisecond)
	if late.Load() {
		t.Error("a setup started after Close")
	}
}
