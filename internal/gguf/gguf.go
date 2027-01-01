// Package gguf reads the description at the start of a GGUF model file. It
// never reads the weights, so it is quick even for very large files.
package gguf

import (
	"bufio"
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"slices"
	"strings"
	"syscall"
)

// Info is what Saya needs to know about a model file.
type Info struct {
	Arch       string `json:"arch"`
	Name       string `json:"name"`
	Layers     int    `json:"layers"`
	ContextMax int    `json:"context_max"`
	Experts    int    `json:"experts"` // 0 for a dense model
	Size       uint64 `json:"size"`    // bytes on disk, all parts
	// ExpertBytes can sit in system memory at little cost in speed.
	ExpertBytes uint64 `json:"expert_bytes"`
	// TableBytes is a word table that is read from the drive when needed.
	TableBytes uint64 `json:"table_bytes"`
	MTP        bool   `json:"mtp"`       // has a built-in draft layer
	Embedding  bool   `json:"embedding"` // turns text into numbers, cannot chat
	Parts      int    `json:"parts"`
}

// Weights is what has to be in graphics or system memory while running.
func (i Info) Weights() uint64 { return i.Size - min(i.TableBytes, i.Size) }

const (
	maxString = 64 << 20
	maxCount  = 1 << 24
	maxName   = 64 << 10 // a key or a tensor's name; GGUF itself allows 65535 bytes
	// maxKept is how much of a file's description is kept in memory. A crafted
	// file could otherwise make Saya keep gigabytes of it.
	maxKept = 64 << 20
)

// The kinds of tensor that Read counts apart.
const (
	plain = iota
	expertKind
	tableKind
)

// A tensor is kept as its kind and offset only, not its name.
type tensor struct {
	offset uint64
	kind   uint8
}

// tensorBytes is what one kept tensor costs, for maxKept.
const tensorBytes = 16

func kindOf(name string) uint8 {
	switch {
	case expert.MatchString(name):
		return expertKind
	case strings.HasPrefix(name, "per_layer_token_embd"):
		return tableKind
	}
	return plain
}

// wanted says whether Read uses a key's value. The values of other keys are
// read past and not kept.
func wanted(key string) bool {
	switch key {
	case "general.architecture", "general.name", "general.alignment":
		return true
	}
	// These come after the model's architecture, which may not be known yet.
	for _, end := range []string{".block_count", ".context_length", ".expert_count", ".nextn_predict_layers", ".pooling_type"} {
		if strings.HasSuffix(key, end) {
			return true
		}
	}
	return false
}

type reader struct {
	r    *bufio.Reader
	n    uint64 // bytes read so far
	size uint64 // of the whole file
	err  error
}

// fits says whether n more bytes are left in the file, and makes it an error
// when they are not, so that a damaged count is refused at once instead of
// being read on to the end of a file of many gigabytes.
func (r *reader) fits(n uint64) bool {
	if r.err == nil && n > r.size-min(r.n, r.size) {
		r.err = errors.New("the file is damaged (a count is larger than the file)")
	}
	return r.err == nil
}

func (r *reader) bytes(p []byte) {
	if r.err == nil {
		var n int
		n, r.err = io.ReadFull(r.r, p)
		r.n += uint64(n)
	}
}

func (r *reader) skip(n uint64) {
	if r.fits(n) {
		var c int64
		c, r.err = io.CopyN(io.Discard, r.r, int64(n))
		r.n += uint64(c)
	}
}

func (r *reader) u32() uint32 {
	var b [4]byte
	r.bytes(b[:])
	return binary.LittleEndian.Uint32(b[:])
}

func (r *reader) u64() uint64 {
	var b [8]byte
	r.bytes(b[:])
	return binary.LittleEndian.Uint64(b[:])
}

func (r *reader) length() uint64 { return r.lengthUpTo(maxString) }

func (r *reader) lengthUpTo(most uint64) uint64 {
	n := r.u64()
	if r.err == nil && n > most {
		r.err = errors.New("the file is damaged (a text is too long)")
	}
	r.fits(n)
	return n
}

func (r *reader) str() string { return r.strUpTo(maxString) }

func (r *reader) strUpTo(most uint64) string {
	n := r.lengthUpTo(most)
	if r.err != nil {
		return ""
	}
	b := make([]byte, n)
	r.bytes(b)
	return string(b)
}

var widths = map[uint32]uint64{0: 1, 1: 1, 2: 2, 3: 2, 4: 4, 5: 4, 6: 4, 7: 1, 10: 8, 11: 8, 12: 8}

// value returns a whole number or a text; anything else is skipped. A text
// that is not kept is read past without being held in memory.
func (r *reader) value(kind uint32, keep bool) any {
	switch kind {
	case 8:
		if !keep {
			r.skip(r.length())
			return nil
		}
		return r.str()
	case 9:
		item, count := r.u32(), r.u64()
		if r.err != nil {
			return nil
		}
		if w := widths[item]; w > 0 {
			if count > math.MaxInt64/8 {
				r.err = errors.New("the file is damaged (a list is too long)")
				return nil
			}
			r.skip(count * w)
			return nil
		}
		if item != 8 || count > maxCount {
			r.err = errors.New("the file is damaged (an unknown kind of list)")
			return nil
		}
		if !r.fits(count * 8) { // each text starts with its length
			return nil
		}
		for i := uint64(0); i < count && r.err == nil; i++ {
			r.skip(r.length())
		}
		return nil
	}
	w := widths[kind]
	if w == 0 {
		r.err = fmt.Errorf("the file is damaged (unknown kind of value %d)", kind)
		return nil
	}
	b := make([]byte, 8)
	r.bytes(b[:w])
	if kind == 6 || kind == 12 {
		return nil
	}
	return binary.LittleEndian.Uint64(b)
}

type part struct {
	values  map[string]any
	tensors []tensor
	data    uint64 // where the weights begin
	size    uint64
}

func readPart(path string) (part, error) {
	p := part{values: map[string]any{}}
	// A FIFO in a model directory must never block scanning or tuning.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return p, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return p, err
	}
	if !st.Mode().IsRegular() {
		return p, errors.New("expected a regular GGUF file")
	}
	p.size = uint64(st.Size())
	r := &reader{r: bufio.NewReaderSize(f, 1<<20), size: p.size}
	var magic [4]byte
	r.bytes(magic[:])
	if r.err != nil || string(magic[:]) != "GGUF" {
		return p, errors.New("this is not a GGUF model file")
	}
	if v := r.u32(); v != 2 && v != 3 {
		return p, fmt.Errorf("GGUF version %d is not supported", v)
	}
	tensors, values := r.u64(), r.u64()
	if tensors > maxCount || values > maxCount {
		return p, errors.New("the file is damaged (its counts make no sense)")
	}
	tooLarge := fmt.Errorf("the file is damaged (its description is larger than %d MiB)", maxKept>>20)
	var kept uint64
	for i := uint64(0); i < values && r.err == nil; i++ {
		key := r.strUpTo(maxName)
		keep := wanted(key)
		if v := r.value(r.u32(), keep); v != nil && keep {
			p.values[key] = v
			kept += uint64(len(key)) + 16
			if t, ok := v.(string); ok {
				kept += uint64(len(t))
			}
			if kept > maxKept {
				return p, tooLarge
			}
		}
	}
	for i := uint64(0); i < tensors && r.err == nil; i++ {
		t := tensor{kind: kindOf(r.strUpTo(maxName))}
		dims := r.u32()
		if dims == 0 || dims > 8 {
			return p, errors.New("the file is damaged (invalid tensor dimension count)")
		}
		elements := uint64(1)
		for range dims {
			d := r.u64()
			if d == 0 || d > math.MaxInt64/elements {
				return p, errors.New("the file is damaged (invalid tensor dimensions)")
			}
			elements *= d
		}
		r.skip(4) // storage type
		t.offset = r.u64()
		p.tensors = append(p.tensors, t)
		if kept += tensorBytes; kept > maxKept {
			return p, tooLarge
		}
	}
	if r.err != nil {
		return p, fmt.Errorf("the model file could not be read, it may be incomplete: %w", r.err)
	}
	slices.SortStableFunc(p.tensors, func(a, b tensor) int { return cmp.Compare(a.offset, b.offset) })
	align, _ := p.values["general.alignment"].(uint64)
	if align == 0 {
		align = 32
	}
	if align > 1<<30 || align&(align-1) != 0 {
		return p, errors.New("the file is damaged (its alignment makes no sense)")
	}
	p.data = (r.n + align - 1) / align * align
	// An offset past the end of the file would also wrap around when added
	// to where the weights begin.
	for i, t := range p.tensors {
		if i > 0 && t.offset == p.tensors[i-1].offset {
			return p, errors.New("the file is damaged (duplicate tensor offsets)")
		}
		if p.data > p.size || t.offset >= p.size-p.data {
			return p, errors.New("the model file is incomplete")
		}
	}
	return p, nil
}

// each gives every tensor's bytes, from where the next one begins.
func (p part) each(f func(kind uint8, bytes uint64)) error {
	for i, t := range p.tensors {
		end := p.size
		if i+1 < len(p.tensors) {
			end = p.data + p.tensors[i+1].offset
		}
		if start := p.data + t.offset; end >= start && end <= p.size {
			f(t.kind, end-start)
		} else {
			return errors.New("the model file is incomplete")
		}
	}
	return nil
}

var (
	splitName = regexp.MustCompile(`-(\d{5})-of-(\d{5})\.gguf$`)
	expert    = regexp.MustCompile(`^blk\.\d+\.ffn_.*_exps\.`)
)

// Parts lists all the files of a model that is stored in pieces.
func Parts(path string) []string {
	m := splitName.FindStringSubmatch(path)
	if m == nil {
		return []string{path}
	}
	var n int
	fmt.Sscanf(m[2], "%d", &n)
	base := strings.TrimSuffix(path, m[0])
	var out []string
	for i := 1; i <= n; i++ {
		out = append(out, fmt.Sprintf("%s-%05d-of-%s.gguf", base, i, m[2]))
	}
	return out
}

// Read describes the model at path, including its other parts.
func Read(path string) (Info, error) {
	var info Info
	for i, file := range Parts(path) {
		p, err := readPart(file)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) && i > 0 {
				return info, fmt.Errorf("part %d of the model is missing", i+1)
			}
			return info, err
		}
		if p.size > math.MaxInt64-info.Size {
			return info, errors.New("combined GGUF size exceeds supported file offsets")
		}
		info.Parts++
		info.Size += p.size
		if i == 0 {
			info.Arch, _ = p.values["general.architecture"].(string)
			info.Name, _ = p.values["general.name"].(string)
			number := func(key string) int {
				v, _ := p.values[info.Arch+"."+key].(uint64)
				return int(min(v, math.MaxInt32))
			}
			info.Layers, info.ContextMax, info.Experts = number("block_count"), number("context_length"), number("expert_count")
			info.MTP = number("nextn_predict_layers") > 0
			_, info.Embedding = p.values[info.Arch+".pooling_type"]
		}
		err = p.each(func(kind uint8, bytes uint64) {
			switch kind {
			case expertKind:
				info.ExpertBytes += bytes
			case tableKind:
				info.TableBytes += bytes
			}
		})
		if err != nil {
			return info, err
		}
	}
	if info.Arch == "" {
		return info, errors.New("the file does not say what kind of model it is")
	}
	return info, nil
}
