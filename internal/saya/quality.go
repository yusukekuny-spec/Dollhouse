package saya

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"strings"

	"dollhouse/engine/internal/llama"
)

const certificationCases = 13

type qualityCase struct {
	name, prompt, exact string
}

func qualitySuite() []qualityCase {
	cases := []qualityCase{
		{"arithmetic", "Return only the result of 37 + 28.", "65"},
		{"spanish", "Devuelve solo la segunda palabra de esta lista: sol, mar, luna.", "mar"},
		{"json", "Return only JSON with key count as integer 2 and key ready as boolean true.", ""},
		{"python", "Python: what does len(set([3,3,4])) return? Reply only with the number.", "2"},
	}
	// Use the lab's seed-17 codes, with a local Go generator for the filler.
	rng := rand.New(rand.NewSource(17))
	vocabulary := strings.Fields("harbor vessel ocean wind rain sailor mast tide ship cloud")
	for _, group := range []struct {
		depth int
		codes [3]string
	}{
		{230, [3]string{"437318", "666779", "894892"}},
		{600, [3]string{"851295", "785190", "744411"}},
		{2048, [3]string{"954723", "748927", "547645"}},
	} {
		words := make([]string, group.depth)
		for i := range words {
			words[i] = vocabulary[rng.Intn(len(vocabulary))]
		}
		for i, position := range []string{"start", "middle", "end"} {
			at := i * group.depth / 2
			code := group.codes[i]
			parts := append([]string(nil), words[:at]...)
			parts = append(parts, "The cargo code is "+code+".")
			parts = append(parts, words[at:]...)
			cases = append(cases, qualityCase{
				fmt.Sprintf("cargo-%d-%s", group.depth, position),
				strings.Join(parts, " ") + " Return only the cargo code.", code,
			})
		}
	}
	return cases
}

// Read tokens so duplicate keys cannot silently overwrite earlier values.
func validQualityJSON(answer string) bool {
	d := json.NewDecoder(strings.NewReader(answer))
	d.UseNumber()
	take := func(want any) bool {
		got, err := d.Token()
		return err == nil && got == want
	}
	if !take(json.Delim('{')) {
		return false
	}
	var count, ready bool
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return false
		}
		switch key {
		case "count":
			if count || !take(json.Number("2")) {
				return false
			}
			count = true
		case "ready":
			if ready || !take(true) {
				return false
			}
			ready = true
		default:
			return false
		}
	}
	if !count || !ready || !take(json.Delim('}')) {
		return false
	}
	_, err := d.Token()
	return err == io.EOF
}

func certify(ctx context.Context, p *llama.Process) (int, error) {
	cases := qualitySuite()
	for i, c := range cases {
		reply, err := p.Ask(ctx, c.prompt, 256, false)
		if err != nil {
			if ctx.Err() != nil {
				return i, fmt.Errorf("%s: %w", c.name, ctx.Err())
			}
			// Server errors may echo the prompt or other private data.
			return i, fmt.Errorf("%s: model request failed", c.name)
		}
		ok := strings.TrimSpace(reply.Text) == c.exact
		if c.exact == "" {
			ok = validQualityJSON(reply.Text)
		}
		if !ok {
			return i, fmt.Errorf("%s: %w", c.name, errWrong)
		}
	}
	return len(cases), nil
}
