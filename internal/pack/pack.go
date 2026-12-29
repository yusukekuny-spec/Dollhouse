// Package pack reads the start of a .basalt model file, the format that Basalt
// and Caldera use. One file holds the model, its draft models and its picture part.
package pack

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"dollhouse/engine/internal/gguf"
)

const (
	headBytes  = 64 << 10
	entryBytes = 128
	largestDoc = 256 << 20
)

type meta struct {
	Name    string                     `json:"name"`
	KV      map[string]json.RawMessage `json:"gguf_kv"`
	Tensors map[string]struct {
		Bytes uint64 `json:"bytes"`
	} `json:"tensors"`
}

// Read describes a pack. images is the pack itself when it can see pictures.
func Read(path string) (info gguf.Info, images string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return info, "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return info, "", err
	}
	head := make([]byte, headBytes)
	if _, err := io.ReadFull(f, head); err != nil {
		return info, "", errors.New("the file is incomplete")
	}
	if string(head[:8]) != "BASALTMF" {
		return info, "", errors.New("this is not a Basalt pack")
	}
	if v := binary.LittleEndian.Uint32(head[8:]); v != 2 && v != 3 {
		return info, "", fmt.Errorf("this pack has format %d, which Saya does not know", v)
	}
	sections := int(binary.LittleEndian.Uint32(head[12:]))
	size := binary.LittleEndian.Uint64(head[16:])
	part, later := head[24], int(head[25])
	switch {
	case part != 0:
		return info, "", errors.New("this is not the first part of the pack")
	case size != uint64(st.Size()):
		return info, "", errors.New("the file is incomplete")
	case 64+sections*entryBytes+later*40 > headBytes:
		return info, "", errors.New("the file is damaged")
	}
	info.Size, info.Parts = size, 1+later
	for i := range later {
		n := binary.LittleEndian.Uint64(head[64+sections*entryBytes+i*40:])
		next := strings.TrimSuffix(path, "-01.basalt") + fmt.Sprintf("-%02d.basalt", i+2)
		if s, err := os.Stat(next); err != nil || uint64(s.Size()) != n {
			return info, "", fmt.Errorf("%s is missing or incomplete", filepath.Base(next))
		}
		info.Size += n
	}
	var doc []byte
	for i := range sections {
		e := head[64+i*entryBytes:][:entryBytes]
		name := string(bytes.TrimRight(e[:64], "\x00"))
		at, n := binary.LittleEndian.Uint64(e[64:]), binary.LittleEndian.Uint64(e[72:])
		switch {
		case name == "meta":
			if n > largestDoc || e[112] != 0 || at+n > size {
				return info, "", errors.New("the file is damaged")
			}
			doc = make([]byte, n)
			if _, err := f.ReadAt(doc, int64(at)); err != nil {
				return info, "", err
			}
		case name == "experts":
			info.ExpertBytes += n
		case name == "engram":
			info.TableBytes += n
		case strings.HasPrefix(name, "mtp/"):
			info.MTP = true
		case strings.HasPrefix(name, "vision/"):
			images = path
		}
	}
	var m meta
	if err := json.Unmarshal(doc, &m); err != nil {
		return info, "", errors.New("the pack does not say what is in it")
	}
	text := func(key string) (s string) { json.Unmarshal(m.KV[key], &s); return s }
	info.Arch, info.Name = text("general.architecture"), m.Name
	number := func(key string) (n int) { json.Unmarshal(m.KV[info.Arch+"."+key], &n); return n }
	info.Layers, info.ContextMax, info.Experts = number("block_count"), number("context_length"), number("expert_count")
	for name, t := range m.Tensors { // the word table that stays on the drive
		if strings.HasPrefix(name, "per_layer_token_embd") {
			info.TableBytes += t.Bytes
		}
	}
	if info.Arch == "" {
		return info, "", errors.New("the pack does not say what kind of model it is")
	}
	return info, images, nil
}
