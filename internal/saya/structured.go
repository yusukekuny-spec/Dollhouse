package saya

// Structured answers, watched strictly.
//
// When a request asks for a settled shape — a JSON object through
// response_format, a JSON schema, or a tool to call — the answer is read in
// full before it is passed on, and checked against the shape. An answer
// that misses is asked once more, with the miss named; an answer that still
// misses is passed on as it is, so the caller is never left without an
// answer, and the counting on the module's link says what happened. The
// engines keep the shape as best they can when they support it; this is the
// check that says when they could not, and the one bounded retry that often
// fixes it.
//
// Streaming answers go to the caller word by word and cannot be asked
// again, so they are passed through as they are: nothing is claimed for
// them here.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"dollhouse/engine/internal/eval"
)

// largestShapeAnswer is how much of one answer is read for the check. It is
// far above any answer a chat model writes. An answer beyond it, or one the
// read breaks on, is passed on as it is with nothing claimed for it: a check
// on half a read is not a check.
const largestShapeAnswer = 32 << 20

// shapeWatched says whether a request asks for a settled answer shape that
// can be checked and, if missed, asked again: what wantsShape says of the
// request, and not streamed — streamed answers cannot be asked again once
// their words are out.
func shapeWatched(fields map[string]json.RawMessage) bool {
	var stream bool
	json.Unmarshal(fields["stream"], &stream)
	return !stream && wantsShape(fields)
}

// shapeMiss reads one answer against the shape the request asked for, and
// says in words what was missed. It is empty when the answer keeps the shape.
func shapeMiss(fields map[string]json.RawMessage, body []byte) string {
	var reply struct {
		Choices []struct {
			Message struct {
				Content   json.RawMessage `json:"content"`
				ToolCalls []struct {
					Function struct {
						Arguments json.RawMessage `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
	}
	if json.Unmarshal(body, &reply) != nil || len(reply.Choices) == 0 {
		return "the answer had no shape to read"
	}
	msg := reply.Choices[0].Message
	if raw, ok := fields["response_format"]; ok {
		var f struct {
			Type       string          `json:"type"`
			SchemaWrap json.RawMessage `json:"json_schema"`
		}
		if json.Unmarshal(raw, &f) != nil {
			return "the request's shape could not be read"
		}
		var content string
		json.Unmarshal(msg.Content, &content) // a null or absent answer stays empty
		obj, ok := eval.ParseObject(content)
		if !ok {
			return "the answer was not a JSON object"
		}
		if f.Type == "json_schema" {
			// The schema's own keys are checked when it can be read, at
			// every level it describes; a schema Saya cannot read asks
			// only for the object.
			var wrap struct {
				Schema json.RawMessage `json:"schema"`
			}
			if json.Unmarshal(f.SchemaWrap, &wrap) != nil {
				return ""
			}
			if miss := schemaMiss(obj, wrap.Schema, ""); miss != "" {
				return miss
			}
		}
	}
	// A tool call's arguments must be a JSON object too, whether the engine
	// sent them as text or already as one.
	for _, tc := range msg.ToolCalls {
		args := tc.Function.Arguments
		var text string
		if json.Unmarshal(args, &text) == nil {
			if _, ok := eval.ParseObject(text); !ok {
				return "a tool call's arguments were not a JSON object"
			}
			continue
		}
		var obj map[string]json.RawMessage
		if json.Unmarshal(args, &obj) != nil || obj == nil {
			return "a tool call's arguments were not a JSON object"
		}
	}
	return ""
}

// schemaMiss checks one answer object against one level of a schema, and
// says in words what was missed. Every key the schema requires must be
// there; where a required key's own schema describes an object, the answer's
// object for that key is checked the same way, so a nested miss says what
// and where. Where a level requires no keys, every key it describes is
// asked for. A part of the schema that cannot be read, or a value that is
// not an object where the schema describes one, asks for nothing more: the
// keys are checked, not the types. The where says where in the answer the
// check is, and is empty at the top.
func schemaMiss(obj map[string]json.RawMessage, schema json.RawMessage, where string) string {
	var s struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	if json.Unmarshal(schema, &s) != nil {
		return ""
	}
	keys := s.Required
	if len(keys) == 0 {
		for k := range s.Properties {
			keys = append(keys, k)
		}
	}
	for _, k := range keys {
		v, has := obj[k]
		if !has {
			return fmt.Sprintf("the answer's JSON object%s has no %q", where, k)
		}
		sub, ok := s.Properties[k]
		if !ok {
			continue // the schema says nothing about this key's shape: presence is all
		}
		var child map[string]json.RawMessage
		if json.Unmarshal(v, &child) != nil || child == nil {
			continue // not an object; what kind of value it is is not checked here
		}
		if miss := schemaMiss(child, sub, fmt.Sprintf(" inside %q", k)); miss != "" {
			return miss
		}
	}
	return ""
}

// readShapeAnswer reads one answer for the check, and says whether the whole
// of it was read: an answer beyond the most that is read, or one the read
// breaks on, is not whole.
func readShapeAnswer(body io.Reader) ([]byte, bool) {
	b, err := io.ReadAll(io.LimitReader(body, largestShapeAnswer+1))
	if err != nil {
		return b, false
	}
	if len(b) > largestShapeAnswer {
		return b[:largestShapeAnswer], false
	}
	return b, true
}

// askAgain asks the same conversation once more with the miss named, and
// says whether the engine answered with something that could be read whole.
// It is bounded: passShape calls it at most once, so a request is never
// asked more than twice for its shape.
func (e *Engine) askAgain(ctx context.Context, r *http.Request, run *running, fields map[string]json.RawMessage, miss string) ([]byte, bool) {
	var msgs []map[string]any
	if json.Unmarshal(fields["messages"], &msgs) != nil {
		return nil, false // no conversation to ask again
	}
	msgs = append(msgs, map[string]any{"role": "user", "content": "Your last answer was not what was asked for: " + miss + ". Reply again with only the answer that was asked for, in the shape asked for."})
	fields["messages"], _ = json.Marshal(msgs)
	body, _ := json.Marshal(fields)
	req, err := http.NewRequestWithContext(ctx, r.Method, run.url+r.URL.RequestURI(), bytes.NewReader(body))
	if err != nil {
		return nil, false
	}
	for _, h := range []string{"Content-Type", "Accept", "Anthropic-Version", "Anthropic-Beta"} {
		if v := r.Header.Get(h); v != "" {
			req.Header.Set(h, v)
		}
	}
	if run.key != "" {
		req.Header.Set("Authorization", "Bearer "+run.key)
	}
	resp, err := straight.RoundTrip(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, false
	}
	b, ok := readShapeAnswer(resp.Body)
	if !ok {
		return nil, false // no answer that could be read whole to check
	}
	return b, true
}

// passShape answers a request that asked for a settled shape: the answer is
// read in full, checked, and asked once more with the miss named when it
// misses. Whatever the engine answered first is what the caller gets when
// the asking again did not help either. An answer too long to read whole, or
// one the read breaks on, is passed on as it is with nothing claimed for it:
// a check on half a read is not a check. The counting lives on the module's
// link, and the header says for one caller what the counts say for many. An
// error from the engine is passed on as it is, uncounted: there was no
// shape to keep or to fix. It says whether the answer reached the caller
// whole and well, so the request metrics can count it. See metrics.go.
func (e *Engine) passShape(w http.ResponseWriter, r *http.Request, run *running, l *link, id string, fields map[string]json.RawMessage, resp *http.Response) bool {
	defer resp.Body.Close()
	first, read := readShapeAnswer(resp.Body)
	shape := "ok"
	if !read || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		shape = "" // nothing measured: a broken read, an answer beyond the most, or an engine error
	} else if miss := shapeMiss(fields, first); miss != "" {
		shape = "missed"
		if second, ok := e.askAgain(r.Context(), r, run, fields, miss); ok {
			if m2 := shapeMiss(fields, second); m2 == "" {
				// Both answers were written and the cards drew for both, so
				// the energy view counts the dropped one too. See energy.go.
				e.noteWrote(wroteTokensIn(first))
				first, shape = second, "fixed"
			} else {
				e.noteWrote(wroteTokensIn(second)) // the asking again was dropped
			}
		}
	}
	if shape != "" {
		e.mu.Lock()
		switch shape {
		case "ok":
			l.ShapeOK++
		case "fixed":
			l.ShapeFixed++
		default:
			l.ShapeMiss++
		}
		e.mu.Unlock()
	}
	for _, h := range []string{"Content-Type", "Cache-Control"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.Header().Set("X-Saya-Model", id)
	if shape != "" {
		w.Header().Set("X-Saya-Shape", shape)
	}
	w.WriteHeader(resp.StatusCode)
	w.Write(first)
	if !read {
		io.Copy(w, resp.Body) // what is left of an answer too long to read whole
	}
	e.learn(run, l, first)
	return read && resp.StatusCode < 400
}
