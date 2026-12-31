package llama

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"dollhouse/engine/internal/fault"
	"dollhouse/engine/internal/gguf"
	"dollhouse/engine/internal/library"
)

// Recipe is every setting that changes how fast a model runs. Tuning looks for
// the best one. Zero values leave the choice to llama.cpp.
type Recipe struct {
	Build    string `json:"build"`
	Context  int    `json:"context"`
	Slots    int    `json:"slots"` // conversations answered at the same time
	Threads  int    `json:"threads,omitempty"`
	Batch    int    `json:"batch,omitempty"`     // pieces of a prompt read at once
	Cache    string `json:"cache,omitempty"`     // precision of the conversation memory
	Draft    string `json:"draft,omitempty"`     // "mtp", "dflash2", "dmtp", "off" or DraftOwn
	DraftN   int    `json:"draft_n,omitempty"`   // words guessed ahead
	Margin   int    `json:"margin,omitempty"`    // MiB kept free on each card
	MoECache bool   `json:"moe_cache,omitempty"` // keep the busiest experts on the card
	Flash    bool   `json:"flash,omitempty"`     // flash attention: quicker and leaner for long conversations
	Images   bool   `json:"images,omitempty"`
}

// DraftOwn is a Draft that was decided: the engine guesses ahead its own way,
// with no helper model added. An empty Draft means that nothing was decided.
const DraftOwn = "own"

// Share is one card a model may use, and how much of it is promised to others.
type Share struct {
	Device  string
	Reserve int // MiB
}

// Debug has llama-server write its debug messages too. They hold the text
// of every answer, so SAYA_DEBUG=1 turns them on only to find a fault. The
// lines Saya reads while a model loads (buffer sizes, "listening", running
// out of memory, an unknown kind of model) are info and error messages,
// which llama-server writes at its normal level.
var Debug = os.Getenv("SAYA_DEBUG") != ""

// Arguments are llama-server's options.
func (r Recipe) Arguments(m library.Model, port int, cards []Share) []string {
	a := []string{"-m", m.Path, "--alias", m.ID, "--host", "127.0.0.1", "--port", strconv.Itoa(port),
		"--offline", "--no-ui", "--jinja", "-c", strconv.Itoa(r.Context), "-np", strconv.Itoa(max(r.Slots, 1))}
	add := func(s ...string) { a = append(a, s...) }
	if Debug {
		add("-lv", "4")
	}
	if r.Slots > 1 {
		add("-kvu") // the conversations share one pool of memory
	}
	if r.Threads > 0 {
		add("-t", strconv.Itoa(r.Threads))
	}
	if r.Batch > 0 {
		add("-ub", strconv.Itoa(r.Batch), "-b", strconv.Itoa(max(r.Batch, 2048)))
	}
	if r.Cache != "" {
		add("-ctk", r.Cache, "-ctv", r.Cache)
	}
	if r.Flash {
		add("--flash-attn", "on")
	}
	switch {
	case r.Draft == "mtp":
		add("--spec-type", "draft-mtp", "--spec-draft-n-max", strconv.Itoa(max(r.DraftN, 1)))
	case r.Draft == "dflash2" && m.Draft != "":
		// draft-dflash takes any helper of the DFlash kind; draft-dflash2 refuses the others.
		add("--spec-type", "draft-dflash", "-md", m.Draft, "--spec-draft-n-max", strconv.Itoa(max(r.DraftN, 1)))
	}
	if r.MoECache {
		add("--moe-cache-fit")
	}
	margin := r.Margin
	if margin == 0 {
		margin = 1024
	}
	if r.Images && m.Images != "" {
		add("--mmproj", m.Images) // the server counts its memory in --fit-target itself
	}
	if len(cards) == 0 {
		add("--fit-target", strconv.Itoa(margin))
	} else {
		var names, targets []string
		for _, c := range cards {
			names, targets = append(names, c.Device), append(targets, strconv.Itoa(margin+c.Reserve))
		}
		add("--device", strings.Join(names, ","), "--fit-target", strings.Join(targets, ","))
	}
	if m.Info.Embedding {
		add("--embedding")
	}
	return append(a, sampling(m)...)
}

// sampling is what each model's makers advise. A module's own request wins.
func sampling(m library.Model) []string {
	switch m.Info.Arch {
	case "qwen4exp":
		return []string{"--temp", "1.0", "--top-p", "0.95", "--top-k", "20", "--min-p", "0"}
	case "muse-glimmer":
		return []string{"--temp", "1.0", "--top-p", "0.95", "--top-k", "64", "--min-p", "0"}
	}
	return nil
}

// Process is one running model server.
type Process struct {
	URL    string
	Key    string
	Serves string // the model's name in requests, when it is not the ID
	engine string
	stop   func() // for a server that was not started as cmd
	cmd    *exec.Cmd
	done   chan struct{}
	ending sync.Once // Stop runs once; a second call waits for the first

	mu     sync.Mutex
	loaded bool
	heard  time.Time          // the start, or its last line while loading
	usage  map[string]float64 // MiB by device
	lines  []string
	fault  string
}

// spawner starts every process from one thread that never ends, because Linux
// stops the children when the *thread* that started them ends. That way no
// model keeps the card busy if Saya itself is killed.
var spawner = sync.OnceValue(func() chan func() {
	c := make(chan func())
	go func() {
		runtime.LockOSThread()
		for f := range c {
			f()
		}
	}()
	return c
})

// StartTied starts cmd so that it ends when this program ends.
func StartTied(cmd *exec.Cmd) error {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
	cmd.SysProcAttr.Pdeathsig = syscall.SIGTERM
	err := make(chan error)
	spawner() <- func() { err <- cmd.Start() }
	return <-err
}

// FreePort finds a port nobody uses.
func FreePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// Start loads a model and returns once it can answer.
func (r Runtime) Start(ctx context.Context, m library.Model, rec Recipe, cards []Share, logFile string) (*Process, error) {
	if !r.Installed(rec.Build) {
		return nil, fmt.Errorf("llama.cpp (%s) is not installed", rec.Build)
	}
	if err := ValidateLaunchFiles(m, rec); err != nil {
		return nil, err
	}
	port, key, err := Address()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(r.Program(rec.Build), rec.Arguments(m, port, cards)...)
	cmd.Env = append(environment(), "LLAMA_API_KEY="+key) // not on the command line, where others could read it
	cmd.Dir = filepath.Dir(r.Program(rec.Build))
	return Launch(ctx, "llama.cpp", cmd, port, key, logFile, Watch{Quiet: QuietFor(m.Info.Size)})
}

// Address makes up a free port and a key for a model server.
func Address() (port int, key string, err error) {
	port, err = FreePort()
	secret := make([]byte, 24)
	rand.Read(secret)
	return port, hex.EncodeToString(secret), err
}

// Health reads a server's answer to /health. ready is true once the model is
// loaded; an error means that the load failed and the server will not be ready.
type Health func(code int, body []byte) (ready bool, err error)

// Watch says how Launch knows that a server is ready.
type Watch struct {
	Health Health // nil: any 200 means ready
	// Quiet is how long the server may neither be ready nor write a line
	// before it counts as stuck. Zero means QuietLimit.
	Quiet time.Duration
}

// QuietLimit is how long a loading server may say nothing. It is a variable for tests.
var QuietLimit = 10 * time.Minute

// ErrStuck is a server that stopped making progress while it loaded.
var ErrStuck = errors.New("it stopped making progress while loading")

// QuietFor allows a large file more time, because reading it can take minutes
// between two lines.
func QuietFor(size uint64) time.Duration {
	if size > 20e9 {
		return 2 * QuietLimit
	}
	return QuietLimit
}

// Launch starts a model server and returns once it can answer.
func Launch(ctx context.Context, engine string, cmd *exec.Cmd, port int, key, logFile string, watch Watch) (*Process, error) {
	p := &Process{URL: "http://127.0.0.1:" + strconv.Itoa(port), Key: key, engine: engine, cmd: cmd, done: make(chan struct{}), usage: map[string]float64{}, heard: time.Now()}
	out, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	p.cmd.Stdout, p.cmd.Stderr = w, w
	err = StartTied(p.cmd)
	w.Close()
	if err != nil {
		out.Close()
		return nil, err
	}
	go func() {
		p.read(out, logFile)
		p.cmd.Wait()
		close(p.done)
	}()
	tick := time.NewTicker(150 * time.Millisecond)
	defer tick.Stop()
	quiet := cmpOr(watch.Quiet, QuietLimit)
	for {
		if p.quietFor() > quiet {
			p.Stop()
			return nil, fmt.Errorf("%w: %s neither answered nor wrote anything for %.0f minutes. It last said: %s", ErrStuck, engine, quiet.Minutes(), p.lastLines(3))
		}
		select {
		case <-ctx.Done():
			p.Stop()
			return nil, ctx.Err()
		case <-p.done:
			p.keepEngineLog(logFile)
			return nil, p.problem()
		case <-tick.C:
			ready, err := p.health(ctx, watch.Health)
			if err != nil {
				p.Stop()
				p.keepEngineLog(logFile)
				if problem := p.problem(); !errors.As(problem, new(*fault.Error)) || p.hasReason() {
					return nil, problem // its own words say why
				}
				return nil, fault.Newf(fault.Engine, "%s could not load the model: %v", engine, err)
			}
			if ready {
				p.mu.Lock()
				p.loaded = true
				p.mu.Unlock()
				return p, nil
			}
		}
	}
}

var (
	bufferLine = regexp.MustCompile(`(\S+) +(?:model|KV|RS|compute|output)[\w ]* buffer size = +([\d.]+) MiB`)
	stamp      = regexp.MustCompile(`^[\d.]+ [IWED] `)
)

func (p *Process) read(out io.ReadCloser, logFile string) {
	defer out.Close()
	var log io.Writer = io.Discard
	if f, err := os.Create(logFile); err == nil {
		defer f.Close()
		log = f
	}
	s := bufio.NewScanner(out)
	s.Buffer(make([]byte, 64<<10), 4<<20)
	for s.Scan() {
		line := s.Text()
		p.mu.Lock()
		loaded := p.loaded
		p.mu.Unlock()
		if loaded { // nothing about requests is kept, except why it failed
			if strings.Contains(line, " E ") {
				p.mu.Lock()
				p.fault = strings.TrimSpace(stamp.ReplaceAllString(line, ""))
				p.mu.Unlock()
			}
			continue
		}
		fmt.Fprintln(log, line)
		p.mu.Lock()
		if m := bufferLine.FindStringSubmatch(line); m != nil {
			n, _ := strconv.ParseFloat(m[2], 64)
			p.usage[m[1]] += n
		}
		if strings.Contains(line, " E ") || strings.Contains(strings.ToLower(line), "error") {
			p.fault = strings.TrimSpace(stamp.ReplaceAllString(line, ""))
		}
		p.heard = time.Now()
		if p.lines = append(p.lines, line); len(p.lines) > 40 {
			p.lines = p.lines[1:]
		}
		p.loaded = p.loaded || strings.Contains(line, "server_on_li") || strings.Contains(line, "listening on http://127")
		p.mu.Unlock()
	}
	io.Copy(io.Discard, out) // a very long line must not block the server
}

// ErrNoMemory is a model that did not fit in the memory that was free.
var ErrNoMemory = errors.New("there is not enough free memory for the model")

// problem says why the server ended before it was ready. Unless it ran out of
// memory or did not know the model, the engine itself failed.
func (p *Process) problem() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	all := strings.ToLower(strings.Join(p.lines, "\n"))
	switch {
	case strings.Contains(all, "out of memory") || strings.Contains(all, "outofmemory") || strings.Contains(all, "outofdevicememory") ||
		strings.Contains(all, "failed to allocate") || strings.Contains(all, "unable to allocate") || strings.Contains(all, "device memory allocation of size"):
		return ErrNoMemory // hipErrorOutOfMemory and Vulkan's ErrorOutOfDeviceMemory included
	case strings.Contains(all, "unknown model architecture"):
		return errors.New("this version of " + p.engine + " does not know this kind of model")
	}
	last := p.reasonLocked()
	if last == "" {
		last = p.fault
	}
	if last == "" && len(p.lines) > 0 {
		last = stamp.ReplaceAllString(p.lines[len(p.lines)-1], "")
	}
	return fault.Newf(fault.Engine, "%s stopped: %s", p.engine, last)
}

func (p *Process) quietFor() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return time.Since(p.heard)
}

// lastLines is the end of what the server wrote while loading.
func (p *Process) lastLines(n int) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for _, l := range p.lines[max(0, len(p.lines)-n):] {
		out = append(out, strings.TrimSpace(stamp.ReplaceAllString(l, "")))
	}
	if len(out) == 0 {
		return "nothing"
	}
	return strings.Join(out, " / ")
}

func cmpOr(d, fallback time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return fallback
}

// keepEngineLog copies the engine's own log, which Caldera and Basalt keep in
// a folder of their own, beside Saya's log, so that it is among the files to send.
func (p *Process) keepEngineLog(logFile string) {
	p.mu.Lock()
	from := ""
	for _, l := range p.lines {
		if _, path, ok := strings.Cut(l, "engine log:"); ok {
			from = strings.TrimSpace(path)
		}
	}
	p.mu.Unlock()
	if from == "" || logFile == "" {
		return
	}
	in, err := os.Open(from)
	if err != nil {
		return
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return
	}
	in.Seek(max(0, st.Size()-4<<20), io.SeekStart) // the end says why
	out, err := os.Create(strings.TrimSuffix(logFile, ".log") + ".engine.log")
	if err != nil {
		return
	}
	defer out.Close()
	io.Copy(out, in)
}

// reasonLocked is the reason that Basalt and Caldera give when a load fails.
func (p *Process) reasonLocked() string {
	for i := len(p.lines) - 1; i >= 0; i-- {
		if _, why, ok := strings.Cut(p.lines[i], "[server] error:"); ok {
			return strings.TrimSpace(why)
		}
	}
	return ""
}

func (p *Process) hasReason() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.reasonLocked() != ""
}

// health asks the server whether the model is ready.
func (p *Process) health(ctx context.Context, read Health) (bool, error) {
	if read == nil {
		return p.Healthy(ctx), nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, p.URL+"/health", nil)
	resp, err := client.Do(req)
	if err != nil {
		return false, nil // not listening yet
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return read(resp.StatusCode, body)
}

// SetUsage records what was measured from outside, for engines that do not say it themselves.
func (p *Process) SetUsage(cards map[string]int, host int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.usage = map[string]float64{"CPU": float64(host)}
	for name, n := range cards {
		p.usage[name] = float64(n)
	}
}

// Usage is the memory the model took, in MiB for each card, and in the computer.
func (p *Process) Usage() (cards map[string]int, host int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	cards = map[string]int{}
	for name, n := range p.usage {
		if isCard(name) {
			cards[name] += int(n + 0.5)
		} else {
			host += int(n + 0.5)
		}
	}
	return cards, host
}

var cardName = regexp.MustCompile(`^(CUDA|Vulkan|ROCm|SYCL|MTL)\d+$`)

// isCard tells "CUDA0" from "CPU_Mapped" and from "CUDA_Host", which is system memory.
func isCard(name string) bool { return cardName.MatchString(name) }

func (p *Process) Healthy(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, p.URL+"/health", nil)
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// Done is closed when the server has ended.
func (p *Process) Done() <-chan struct{} { return p.done }

// Attach follows a server that another program started and that stop ends.
func Attach(engine, url, key string, stop func()) *Process {
	p := &Process{URL: url, Key: key, engine: engine, done: make(chan struct{}), usage: map[string]float64{}}
	var once sync.Once
	end := func() { once.Do(func() { close(p.done) }) }
	p.stop = func() { stop(); end() }
	go func() {
		missed := 0
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-p.done:
				return
			case <-tick.C:
				if missed++; p.Healthy(context.Background()) {
					missed = 0
				} else if missed >= 4 {
					end()
				}
			}
		}
	}()
	return p
}

// stopWait is how long a server may take to stop cleanly before it is killed.
const stopWait = 30 * time.Second

// Stop ends the server and waits until its memory is free. It can be called
// more than once, also at the same time.
func (p *Process) Stop() { p.ending.Do(p.end) }

func (p *Process) end() {
	if p.stop != nil {
		p.stop()
		return
	}
	// Once the server has ended and been collected, its number may go to
	// another program, which must not be hit.
	signal := func(s syscall.Signal) {
		select {
		case <-p.done:
		default:
			syscall.Kill(-p.cmd.Process.Pid, s)
		}
	}
	signal(syscall.SIGTERM)
	select {
	case <-p.done:
	case <-time.After(stopWait): // Caldera's clean stop waits for its engine to hand back the card's memory
		signal(syscall.SIGKILL)
		<-p.done
	}
}

var client = &http.Client{
	Transport:     &http.Transport{Proxy: nil, DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Health probes carry no secrets. Use a separate connection pool for model requests.
var inferenceClient = &http.Client{
	Transport:     &http.Transport{DialContext: DialEngine, MaxIdleConnsPerHost: 8, IdleConnTimeout: time.Minute},
	CheckRedirect: client.CheckRedirect,
}

// Speed is in tokens per second.
type Speed struct {
	Read  float64 `json:"read"`  // of the prompt
	Write float64 `json:"write"` // of the answer
}

// Reply is what a test message brought.
type Reply struct {
	Text  string
	Speed Speed
	// Wrote is how many tokens the answer wrote, when the engine says; 0
	// when it does not, and nothing is claimed on it.
	Wrote int64
}

// Ask sends one message, always answered the same way (temperature 0).
// With exact set it writes precisely that many tokens, for measuring.
func (p *Process) Ask(ctx context.Context, prompt string, tokens int, exact bool) (Reply, error) {
	body := map[string]any{
		"messages":   []map[string]string{{"role": "user", "content": prompt}},
		"max_tokens": tokens, "temperature": 0, "cache_prompt": false,
		"chat_template_kwargs": map[string]any{"enable_thinking": false, "reasoning_effort": "low"},
	}
	if p.Serves != "" {
		body["model"] = p.Serves
	}
	if exact {
		body["ignore_eos"] = true
	}
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.URL+"/v1/chat/completions", bytes.NewReader(b))
	if err != nil {
		return Reply{}, err
	}
	req.Header.Set("Authorization", "Bearer "+p.Key)
	req.Header.Set("Content-Type", "application/json")
	begin := time.Now()
	resp, err := inferenceClient.Do(req)
	if err != nil {
		return Reply{}, err
	}
	defer resp.Body.Close()
	var a struct {
		Usage struct {
			Read  float64 `json:"prompt_tokens"`
			Write float64 `json:"completion_tokens"`
		} `json:"usage"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Timings struct {
			Read  float64 `json:"prompt_per_second"`
			Write float64 `json:"predicted_per_second"`
		} `json:"timings"`
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&a); err != nil {
		return Reply{}, err
	}
	if resp.StatusCode != http.StatusOK || len(a.Choices) == 0 {
		return Reply{}, fmt.Errorf("the model refused the test message: %s", a.Error.Message)
	}
	// Without the engine's own numbers, the clock on the wall has to do.
	took := max(time.Since(begin).Seconds(), 0.001)
	if a.Timings.Write == 0 {
		a.Timings.Write = a.Usage.Write / took
	}
	if a.Timings.Read == 0 {
		a.Timings.Read = a.Usage.Read / took
	}
	// The answer is the content the model settled on. The reasoning_content a
	// thinking model emits beside it is its deliberation, not the answer, and
	// is not returned: a check that looks for a word must not find it in the
	// model's private working, and an answer is what was said, not how it was
	// reached.
	return Reply{a.Choices[0].Message.Content, Speed{a.Timings.Read, a.Timings.Write}, int64(a.Usage.Write)}, nil
}

// ValidateLaunchFiles re-reads the bounded GGUF descriptions, including split files, immediately
// before starting llama.cpp. This does not authenticate third-party weights.
func ValidateLaunchFiles(m library.Model, rec Recipe) error {
	info, err := gguf.Read(m.Path)
	if err != nil {
		return fmt.Errorf("cannot load %s: %w", filepath.Base(m.Path), err)
	}
	if m.Info.Size != 0 && info != m.Info {
		return errors.New("model changed after discovery; choose Look again in Models before loading")
	}
	for _, helper := range []struct {
		path string
		used bool
	}{
		{m.Images, rec.Images},
		{m.Draft, rec.Draft == "dflash2"},
	} {
		if helper.used && helper.path != "" {
			if _, err := gguf.Read(helper.path); err != nil {
				return fmt.Errorf("cannot load helper %s: %w", filepath.Base(helper.path), err)
			}
		}
	}
	return nil
}
