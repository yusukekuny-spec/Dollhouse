package saya

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// A module's program runs through a shell, in a process group of its own.
// When Saya ends without stopping it, as when it is killed or runs out of
// memory, only the shell is told to end, and what the shell started keeps
// running with its memory and its port. So each group is written down while
// it runs, and the next Saya stops the groups that are still there.
//
// A group is only stopped when Saya can tell that it is the one it started:
// the computer has not been restarted since, the group is in the same session,
// and no process in it is older than the program Saya started. While a group
// has members, Linux gives its number to no new process, so these members
// can only be what that program started.

func (h Home) groups() string { return filepath.Join(string(h), "run") }

// group is one process group that Saya started, as written down.
type group struct {
	pgid, sid int
	start     uint64 // when its first process started, in ticks since boot
	boot      string
}

// processInfo reads a process's group, session and start time.
func processInfo(pid int) (pgid, sid int, start uint64, ok bool) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, 0, 0, false
	}
	i := bytes.LastIndexByte(b, ')') // the name in brackets may hold spaces
	if i < 0 {
		return 0, 0, 0, false
	}
	f := strings.Fields(string(b[i+1:])) // from the state on: the group is 3rd, the session 4th, the start 20th
	if len(f) < 20 {
		return 0, 0, 0, false
	}
	pgid, err1 := strconv.Atoi(f[2])
	sid, err2 := strconv.Atoi(f[3])
	start, err3 := strconv.ParseUint(f[19], 10, 64)
	return pgid, sid, start, err1 == nil && err2 == nil && err3 == nil
}

// zombie says whether a process has ended and only waits to be collected.
func zombie(pid int) bool {
	b, _ := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	i := bytes.LastIndexByte(b, ')')
	return i < 0 || bytes.HasPrefix(b[i+1:], []byte(" Z"))
}

func bootID() string {
	b, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(b))
}

// recordGroup writes down the group that the program pid leads.
func (h Home) recordGroup(name string, pid int) (group, error) {
	pgid, sid, start, ok := processInfo(pid)
	g := group{pgid, sid, start, bootID()}
	if !ok || pgid != pid || g.boot == "" {
		return group{}, fmt.Errorf("the program's process %d could not be read", pid)
	}
	if err := os.MkdirAll(h.groups(), 0o700); err != nil {
		return g, err
	}
	f, err := os.CreateTemp(h.groups(), ".group-*")
	if err != nil {
		return g, err
	}
	_, err = fmt.Fprintf(f, "%d %d %d %s\n", g.pgid, g.sid, g.start, g.boot)
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(f.Name(), filepath.Join(h.groups(), name+".pgid"))
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return g, err
}

func readGroup(path string) (g group, ok bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return g, false
	}
	_, err = fmt.Sscanf(string(b), "%d %d %d %s", &g.pgid, &g.sid, &g.start, &g.boot)
	return g, err == nil && g.pgid > 1
}

// forgetGroup takes the record away once the group has stopped, unless a newer
// start of the same program wrote it.
func (h Home) forgetGroup(name string, pid int) {
	path := filepath.Join(h.groups(), name+".pgid")
	if g, ok := readGroup(path); ok && g.pgid == pid {
		os.Remove(path)
	}
}

// members are the processes that are still in the group Saya started.
func (g group) members() []int {
	if g.pgid <= 1 {
		return nil
	}
	if _, _, start, ok := processInfo(g.pgid); ok && start != g.start {
		return nil // the number belongs to another program now
	}
	names, _ := os.ReadDir("/proc")
	var in []int
	for _, n := range names {
		pid, err := strconv.Atoi(n.Name())
		if err != nil {
			continue
		}
		if pgid, sid, start, ok := processInfo(pid); ok && pgid == g.pgid && sid == g.sid && start >= g.start && !zombie(pid) {
			in = append(in, pid)
		}
	}
	return in
}

// stopLeftovers stops the programs that an earlier Saya started and did not
// stop, and says whose they were. Call it only while holding Saya's lock.
func (h Home) stopLeftovers() (stopped []string) {
	paths, _ := filepath.Glob(filepath.Join(h.groups(), "*.pgid"))
	boot := bootID()
	var left []group
	for _, p := range paths {
		g, ok := readGroup(p)
		os.Remove(p)
		if !ok || g.boot != boot || len(g.members()) == 0 {
			continue
		}
		syscall.Kill(-g.pgid, syscall.SIGTERM)
		left = append(left, g)
		stopped = append(stopped, strings.TrimSuffix(filepath.Base(p), ".pgid"))
	}
	for end := time.Now().Add(5 * time.Second); len(left) > 0; time.Sleep(100 * time.Millisecond) {
		late := time.Now().After(end)
		var still []group
		for _, g := range left {
			if len(g.members()) == 0 {
				continue
			}
			if late {
				syscall.Kill(-g.pgid, syscall.SIGKILL)
			} else {
				still = append(still, g)
			}
		}
		left = still
	}
	return stopped
}
