package saya

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"dollhouse/engine/internal/adapter/strata/stratatest"
	"dollhouse/engine/internal/llama"
	mt "dollhouse/engine/internal/machine/machinetest"
)

// The tests run the engine against stand-ins for llama-server and Basalt: this
// test program itself, started under their names.
func TestMain(m *testing.M) {
	switch filepath.Base(os.Args[0]) {
	case "llama-server", "basalt":
		fakeServer()
		return
	}
	stratatest.Main(m)
}

func option(name string) string {
	if i := slices.Index(os.Args, name); i > 0 && i+1 < len(os.Args) {
		return os.Args[i+1]
	}
	return ""
}

const fakeCard = 24560

// fakeServer behaves as the file fake.json beside it says.
func fakeServer() {
	dir := filepath.Dir(os.Args[0])
	pack := filepath.Base(os.Args[0]) == "basalt"
	uses, _ := filepath.Glob(filepath.Join(os.Getenv("SAYA_TEST_DIR"), "*.use"))
	taken := 0
	for _, u := range uses {
		b, _ := os.ReadFile(u)
		n, _ := strconv.Atoi(string(b))
		taken += n
	}
	k := readKnobs()
	if slices.Contains(os.Args, "--list-devices") {
		fmt.Println("Available devices:")
		if k.firstList() {
			fmt.Printf("  Vulkan0: AMD Radeon RX 7900 XTX (%d MiB, %d MiB free)\n", fakeCard, fakeCard-1000-taken)
		}
		return
	}
	broken, _ := os.ReadFile(filepath.Join(dir, "broken"))
	if string(broken) == "start" {
		fmt.Println("error: this card is not supported")
		os.Exit(78)
	}
	if n := k.D2Late; n > 0 && option("--drafter") == "dflash2" {
		// Count the dflash2 starts across all the stand-ins; from the nth
		// one on, this start refuses, as a card that warms up and gives up.
		p := filepath.Join(os.Getenv("SAYA_TEST_DIR"), "d2count")
		c := 0
		if b, err := os.ReadFile(p); err == nil {
			c, _ = strconv.Atoi(string(b))
		}
		c++
		os.WriteFile(p, []byte(strconv.Itoa(c)), 0o644)
		if c >= n {
			fmt.Println("error: this card is not supported")
			os.Exit(78)
		}
	}
	if pack { // the card that ROCm is shown
		os.WriteFile(filepath.Join(os.Getenv("SAYA_TEST_DIR"), "rocr"), []byte(os.Getenv("ROCR_VISIBLE_DEVICES")), 0o644)
	}
	b, _ := json.Marshal(os.Args[1:])
	f, _ := os.OpenFile(filepath.Join(os.Getenv("SAYA_TEST_DIR"), "started"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	fmt.Fprintln(f, string(b))
	size, _ := f.Seek(0, io.SeekEnd)
	first := size == int64(len(b)+1)
	f.Close()
	use := filepath.Join(os.Getenv("SAYA_TEST_DIR"), fmt.Sprint(os.Getpid(), ".use"))
	need := min(15000, max(500, fakeCard-1000-taken-1024))
	os.WriteFile(use, []byte(strconv.Itoa(need)), 0o644)
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGTERM)
	go func() { <-quit; os.Remove(use); os.Exit(0) }()
	fmt.Printf("load_tensors:      Vulkan0 model buffer size = %d.00 MiB\nload_tensors:   CPU_Mapped model buffer size = 700.00 MiB\n", need)
	key := os.Getenv("LLAMA_API_KEY")
	if pack {
		k, _ := os.ReadFile(option("--api-key-file"))
		key = strings.TrimSpace(string(k))
	}
	asked := 0 // a pack server answers as Basalt and Caldera do: first before the load starts, then while loading
	http.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		if !pack {
			fmt.Fprint(w, "{}")
			return
		}
		switch asked++; {
		case asked <= 1:
			fmt.Fprint(w, `{"service":"basalt","loaded":false,"loading":false}`)
		case asked <= 2:
			w.WriteHeader(503)
			fmt.Fprint(w, `{"service":"basalt","status":"loading","loaded":false,"loading":true}`)
		case string(broken) == "load": // the load failed; the server ends a moment later
			fmt.Println("[server] error: HIP error: invalid device function")
			fmt.Fprint(w, `{"service":"basalt","loaded":false,"loading":false}`)
		default:
			fmt.Fprint(w, `{"service":"basalt","loaded":true,"loading":false}`)
		}
	})
	http.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
			w.WriteHeader(401)
			return
		}
		var q struct {
			Messages []struct{ Content string }
			Max      int `json:"max_tokens"`
			Stream   bool
			Format   struct{ Type string } `json:"response_format"`
			Tools    []json.RawMessage
		}
		json.NewDecoder(r.Body).Decode(&q)
		ask := q.Messages[len(q.Messages)-1].Content
		text := "43 lantern 7491"
		// The retrieval questions hide a code in a passage; a model that
		// follows simple instructions says the code it was given, so the
		// stand-in echoes the code back. See eval.go.
		if i := strings.Index(ask, "The code is "); i >= 0 {
			rest := ask[i+len("The code is "):]
			if j := strings.IndexFunc(rest, func(r rune) bool { return r < '0' || r > '9' }); j >= 0 {
				rest = rest[:j]
			}
			if rest != "" {
				text = rest
			}
		}
		if k.D2Forgets && option("--drafter") == "dflash2" && strings.Contains(ask, "The code is ") {
			text = "I do not remember"
		}
		// A request that asks for a settled shape is answered as the knob
		// says, and every such asking is counted, so a test can tell one
		// engine call from two. See structured.go.
		if q.Format.Type == "json_object" || q.Format.Type == "json_schema" || len(q.Tools) > 0 {
			f, _ := os.OpenFile(filepath.Join(os.Getenv("SAYA_TEST_DIR"), "shaped"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
			fmt.Fprintln(f, "x")
			f.Close()
			askedAgain := len(q.Messages) > 1 && strings.Contains(ask, "not what was asked for")
			switch k.Shape {
			case 1: // keeps the shape from the first answer on
				text = `{"answer":"43","code":7}`
			case 2: // misses the shape every time
			default: // misses until the asking again names the miss
				if askedAgain {
					text = `{"answer":"43","code":7}`
				}
			}
		}
		if string(broken) == "nonsense" && len(ask) > 600 {
			text = "!!!!!!!!"
		}
		write := 40.0
		if option("--drafter") == "dflash2" || option("-ub") == "1024" {
			write = 90
		}
		// "busy": another program slows only the first start, and no setting helps.
		if _, err := os.Stat(filepath.Join(os.Getenv("SAYA_TEST_DIR"), "busy")); err == nil {
			if write = 40; first {
				write = 5
			}
		}
		if b, err := os.ReadFile(filepath.Join(dir, "writes")); err == nil { // this copy's own speed
			write, _ = strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
		}
		if strings.HasPrefix(ask, "slow") {
			time.Sleep(300 * time.Millisecond)
		}
		write = k.reply(write)
		// "slowfirst": the first answer of the pack is slow, as on a card that warms up. "slow": every answer is.
		if marker := filepath.Join(os.Getenv("SAYA_TEST_DIR"), "answered"); string(broken) == "slow" || string(broken) == "slowfirst" {
			if _, err := os.Stat(marker); err != nil || string(broken) == "slow" {
				os.WriteFile(marker, nil, 0o644)
				time.Sleep(400 * time.Millisecond)
			}
		}
		timings := map[string]any{"prompt_per_second": 1000.0, "predicted_per_second": write, "predicted_n": 20}
		if k.SpecDraft > 0 { // an engine that counts its guesses says so, as the pinned engines do
			timings["n_draft"] = k.SpecDraft
			timings["n_accept"] = k.SpecAccept
		}
		if q.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			for _, word := range strings.SplitAfter("Hello from the harbour. The lantern is lit and the boats are in.", " ") {
				b, _ := json.Marshal(word)
				fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%s}}]}\n\n", b)
				w.(http.Flusher).Flush()
			}
			b, _ := json.Marshal(map[string]any{"choices": []any{}, "timings": timings})
			fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", b)
			return
		}
		// The engine says how many tokens an answer wrote, as the pinned
		// engines do; the energy view counts it. See energy.go.
		usage := map[string]any{"prompt_tokens": 60, "completion_tokens": 20}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": text}}}, "timings": timings, "usage": usage})
	})
	http.ListenAndServe("127.0.0.1:"+option("--port"), nil)
}

var (
	rx7900xtx = mt.Computer{RAMGiB: 64, DiskGB: 900, AMD: []mt.AMD{{Device: "744c", GFX: 110000, MiB: fakeCard}}}
	rx6900xt  = mt.Computer{RAMGiB: 32, DiskGB: 500, AMD: []mt.AMD{{Device: "73bf", GFX: 100300, MiB: 16368}}}
)

// newEngine is Saya on a made-up computer, with stand-in engines already set up.
func newEngine(t *testing.T, c mt.Computer) *Engine {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("SAYA_TEST_DIR", dir)
	// Under the race checker each stand-in engine would wait a second when it
	// ends, which made the race suite miss its own time limits.
	t.Setenv("GORACE", strings.TrimSpace(os.Getenv("GORACE")+" atexit_sleep_ms=0"))
	home := Home(filepath.Join(dir, "home"))
	e, err := New(home, c.Source(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	e.Address = "http://127.0.0.1:1"
	self, _ := os.Executable()
	link := func(p string) {
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.Symlink(self, p); err != nil {
			t.Fatal(err)
		}
	}
	link(filepath.Join(home.Engines(), llama.Version, "vulkan", "llama-server"))
	if ch := e.choice(); ch.Engine != "" {
		folder := e.Packs.Folder(ch.Engine)
		link(filepath.Join(folder, "bin", "basalt"))
		os.WriteFile(filepath.Join(folder, "saya-ready"), nil, 0o644)
	}
	return e
}

func breakPacks(t *testing.T, e *Engine, how string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(e.Packs.Folder("caldera"), "bin", "broken"), []byte(how), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writePack makes a pack without weights.
func writePack(t testing.TB, path, arch string) {
	t.Helper()
	meta, _ := json.Marshal(map[string]any{"name": "Test", "gguf_kv": map[string]any{"general.architecture": arch, arch + ".block_count": 4, arch + ".context_length": 262144, arch + ".expert_count": 256}})
	const at = 2 << 20
	file := make([]byte, at+len(meta))
	copy(file, "BASALTMF")
	binary.LittleEndian.PutUint32(file[8:], 2)
	binary.LittleEndian.PutUint32(file[12:], 2)
	binary.LittleEndian.PutUint64(file[16:], uint64(len(file)))
	entry := func(i int, name string, n int) {
		e := file[64+i*128:]
		copy(e, name)
		binary.LittleEndian.PutUint64(e[64:], at)
		binary.LittleEndian.PutUint64(e[72:], uint64(n))
	}
	entry(0, "meta", len(meta))
	entry(1, "vision/mmproj", 0)
	copy(file[at:], meta)
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, file, 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeGGUF makes a GGUF file without weights.
func writeGGUF(t testing.TB, path, arch string) {
	t.Helper()
	b := []byte("GGUF")
	u32 := func(n uint32) { b = binary.LittleEndian.AppendUint32(b, n) }
	u64 := func(n uint64) { b = binary.LittleEndian.AppendUint64(b, n) }
	str := func(s string) { u64(uint64(len(s))); b = append(b, s...) }
	u32(3)
	u64(0)
	u64(2)
	str("general.architecture")
	u32(8)
	str(arch)
	str(arch + ".context_length")
	u32(4)
	u32(262144)
	b = append(b, make([]byte, 64)...)
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// knobs change the stand-in for one test, from knobs.json in the test's folder.
type knobs struct {
	Noise     float64 // spread of the writing speed; no setting changes it then
	CardsOnce bool    // --list-devices names the card the first time only
	ReplyMS   int     // each reply takes this long
	D2Forgets bool    // lose private retrieval answers only on the faster drafter
	D2Late    int     // the stand-in refuses dflash2 from this start number on
	// SpecDraft and SpecAccept are the guessing-ahead counters the stand-in
	// reports in every answer, as an engine that counts its guesses does.
	// Zero SpecDraft means the stand-in says nothing, as most engines do.
	SpecDraft  int
	SpecAccept int
	// Shape decides how the stand-in answers a request that asks for a
	// settled shape: 0 misses until the asking again names the miss, 1
	// keeps the shape, 2 misses twice. See structured.go.
	Shape int
}

func useKnobs(t *testing.T, k knobs) {
	t.Helper()
	b, _ := json.Marshal(k)
	if err := os.WriteFile(filepath.Join(os.Getenv("SAYA_TEST_DIR"), "knobs.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func readKnobs() knobs {
	var k knobs
	b, _ := os.ReadFile(filepath.Join(os.Getenv("SAYA_TEST_DIR"), "knobs.json"))
	json.Unmarshal(b, &k)
	return k
}

func (k knobs) firstList() bool {
	if !k.CardsOnce {
		return true
	}
	f, _ := os.OpenFile(filepath.Join(os.Getenv("SAYA_TEST_DIR"), "lists"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	defer f.Close()
	f.WriteString("x")
	n, _ := f.Seek(0, io.SeekCurrent)
	return n == 1
}

func (k knobs) reply(write float64) float64 {
	time.Sleep(time.Duration(k.ReplyMS) * time.Millisecond)
	if k.Noise > 0 {
		return 40 * (1 + k.Noise*rand.NormFloat64())
	}
	return write
}
