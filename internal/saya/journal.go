package saya

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// journalLimit is how large saya.log grows before it becomes saya.log.1.
const journalLimit = 5 << 20

// journal is Saya's own log, logs/saya.log: every event and problem with its
// time, and what the web servers had to say. Past journalLimit the file
// becomes saya.log.1, replacing the one before, so at most two are kept.
// Only the user can read it.
type journal struct {
	mu     sync.Mutex
	path   string
	limit  int64
	f      *os.File
	size   int64
	queue  chan string   // events waiting to be written, so a slow disk never holds the engine
	done   chan struct{} // closed when run has written the last of them
	closed bool          // after run ends, lines are dropped so the folder can go
}

func newJournal(dir string) *journal {
	return &journal{path: filepath.Join(dir, "saya.log"), limit: journalLimit, queue: make(chan string, 256), done: make(chan struct{})}
}

// Write adds p to the log as it is; the web servers' log lines carry their own
// time. Each call lands whole, from any number of goroutines. Anything that
// looks like a key or a code is blanked first.
func (j *journal) Write(p []byte) (int, error) {
	line := scrub(string(p))
	if !strings.HasSuffix(line, "\n") {
		line += "\n"
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return len(p), nil
	}
	if j.f == nil {
		if err := j.openLocked(); err != nil {
			return 0, err
		}
	}
	if j.size > 0 && j.size+int64(len(line)) > j.limit {
		j.f.Close()
		j.f = nil
		os.Rename(j.path, j.path+".1")
		if err := j.openLocked(); err != nil {
			return 0, err
		}
	}
	n, err := j.f.WriteString(line)
	j.size += int64(n)
	if err != nil {
		return 0, err
	}
	return len(p), nil
}

func (j *journal) openLocked() error {
	f, err := os.OpenFile(j.path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	j.f, j.size = f, fi.Size()
	return nil
}

// add queues an event for the log. When the queue is full the line is
// dropped: the activity list still has it.
func (j *journal) add(ev Event) {
	if j == nil {
		return
	}
	line := ev.At.Format("2006/01/02 15:04:05") + " " + ev.Kind + ": " + oneLine(ev.Text)
	if ev.Cause != "" {
		line += " [" + ev.Cause + "]"
	}
	if ev.Detail != "" {
		line += " (" + oneLine(ev.Detail) + ")"
	}
	select {
	case j.queue <- line:
	default:
	}
}

// run writes queued events until ctx ends, then what is left, and closes the file.
func (j *journal) run(ctx context.Context) {
	defer close(j.done)
	for {
		select {
		case line := <-j.queue:
			j.Write([]byte(line))
		case <-ctx.Done():
			for {
				select {
				case line := <-j.queue:
					j.Write([]byte(line))
				default:
					j.mu.Lock()
					if j.f != nil {
						j.f.Close()
						j.f = nil
					}
					j.closed = true
					j.mu.Unlock()
					return
				}
			}
		}
	}
}

// wait returns once run has ended, after the engine's context was cancelled.
func (j *journal) wait() {
	if j != nil {
		<-j.done
	}
}

// programLogLimit is how large a program's log grows before it becomes .1.
var programLogLimit int64 = 5 << 20

// programLog is where a program that Saya starts writes: a pipe whose output
// goes to file, which becomes file.1 past programLogLimit, replacing the one
// before, as the journal does. The file starts afresh with each start.
// copied is closed once the program, and all it started, let go of the pipe.
func programLog(file string) (w *os.File, copied <-chan struct{}, err error) {
	out := &rotating{path: file, limit: programLogLimit}
	if err := out.open(); err != nil {
		return nil, nil, err
	}
	r, w, err := os.Pipe()
	if err != nil {
		out.close()
		return nil, nil, err
	}
	done := make(chan struct{})
	go func() {
		io.Copy(out, r)
		r.Close()
		out.close()
		close(done)
	}()
	return w, done, nil
}

// landed waits a moment for a program's last output to reach its log, but
// not for programs it left running.
func landed(copied <-chan struct{}) {
	select {
	case <-copied:
	case <-time.After(time.Second):
	}
}

// rotating is a log file that becomes path.1 past limit. Output that cannot
// be written is dropped, so that a program never stops for its log.
type rotating struct {
	path  string
	limit int64
	f     *os.File
	size  int64
}

func (r *rotating) open() error {
	f, err := os.OpenFile(r.path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	r.f, r.size = f, 0
	return nil
}

func (r *rotating) Write(p []byte) (int, error) {
	if r.f != nil && r.size > 0 && r.size+int64(len(p)) > r.limit {
		r.close()
		os.Rename(r.path, r.path+".1")
	}
	if r.f == nil && r.open() != nil {
		return len(p), nil
	}
	n, _ := r.f.Write(p)
	r.size += int64(n)
	return len(p), nil
}

func (r *rotating) close() {
	if r.f != nil {
		r.f.Close()
		r.f = nil
	}
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

var (
	sayaKeys   = regexp.MustCompile(`saya-[a-z2-7]{32}`)
	namedLeaks = regexp.MustCompile(`(?i)([?&](?:t|c)=|bearer\s+|x-api-key:\s*|authorization:\s*basic\s+|\b[\w-]*?(?:key|token|code|session|secret|password)=)[^\s&"',;)]+`)
	// "Basic" and something that looks like base64, not an ordinary word.
	basicLeaks = regexp.MustCompile(`\b(Basic\s+)(?:[A-Za-z0-9+/]*[0-9+/][A-Za-z0-9+/]*|[A-Za-z0-9+/]+=)={0,2}`)
	// A password in an address, as in https://me:secret@example.com.
	addressLeaks = regexp.MustCompile(`(://[^\s/:@]+:)[^\s/@]+@`)
	// Bare tokens of the usual services: Hugging Face, OpenAI and Anthropic,
	// GitHub, Slack, AWS access keys and JSON web tokens.
	bareTokens = regexp.MustCompile(`\b(?:hf_[A-Za-z0-9]{20,}|sk-[A-Za-z0-9_-]{20,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|xox[abprs]-[A-Za-z0-9-]{10,}|(?:AKIA|ASIA)[A-Z0-9]{16}\b|eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]*)`)
)

// scrub blanks module keys, anything given as a key, token, code, session or
// password, and bare tokens of the usual services, so that the log and the
// activity list can be shared when asking for help.
func scrub(s string) string {
	s = sayaKeys.ReplaceAllString(s, "saya-[hidden]")
	s = namedLeaks.ReplaceAllString(s, "${1}[hidden]")
	s = basicLeaks.ReplaceAllString(s, "${1}[hidden]")
	s = addressLeaks.ReplaceAllString(s, "${1}[hidden]@")
	return bareTokens.ReplaceAllString(s, "[hidden]")
}

// Notice adds a note for the user to the activity list and the log, for news
// from outside the engine, such as a new network authority.
func (e *Engine) Notice(text string) { e.note("note", "%s", text) }

// Log is where Saya's own log is written, for the web servers' error lines.
// An engine made by Look writes no log.
func (e *Engine) Log() io.Writer {
	if e.journal == nil {
		return io.Discard
	}
	return e.journal
}
