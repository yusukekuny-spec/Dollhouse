package saya

// Tests for watching structured answers strictly: what counts as asking for
// a shape, what misses it, and what the relay does with a miss — one bounded
// asking again, honest counting, and a streamed answer left alone.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestShapeWatched(t *testing.T) {
	fields := func(body string) map[string]json.RawMessage {
		var m map[string]json.RawMessage
		if err := json.Unmarshal([]byte(body), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	if !shapeWatched(fields(`{"response_format":{"type":"json_object"}}`)) {
		t.Error("a JSON object request should want a shape")
	}
	if !shapeWatched(fields(`{"response_format":{"type":"json_schema","json_schema":{"schema":{}}}}`)) {
		t.Error("a schema request should want a shape")
	}
	if !shapeWatched(fields(`{"tools":[{"type":"function"}]}`)) {
		t.Error("a tool request should want a shape")
	}
	if shapeWatched(fields(`{"response_format":{"type":"text"}}`)) {
		t.Error("a text request does not want a shape")
	}
	if shapeWatched(fields(`{"messages":[]}`)) {
		t.Error("a plain request does not want a shape")
	}
	if shapeWatched(fields(`{"stream":true,"response_format":{"type":"json_object"}}`)) {
		t.Error("a streamed answer cannot be asked again, so it is not watched")
	}
}

// oneReply is an answer body with one message's content in it.
func oneReply(content string) []byte {
	b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{
		"message": map[string]any{"content": content},
	}}})
	return b
}

func TestShapeMissSaysWhatWasMissed(t *testing.T) {
	object := map[string]json.RawMessage{"response_format": json.RawMessage(`{"type":"json_object"}`)}
	if miss := shapeMiss(object, oneReply(`{"answer":"43"}`)); miss != "" {
		t.Errorf("a JSON object answer keeps the shape: %q", miss)
	}
	if miss := shapeMiss(object, oneReply("43 lantern 7491")); miss == "" {
		t.Error("a plain answer misses a JSON object request")
	}
	if miss := shapeMiss(object, oneReply("Sure! ```json\n{\"answer\":\"43\"}\n```")); miss != "" {
		t.Errorf("a fenced object is the object: %q", miss)
	}
	if miss := shapeMiss(object, []byte(`{"error":"nope"}`)); miss == "" {
		t.Error("an answer with no choices misses")
	}
	schema := map[string]json.RawMessage{"response_format": json.RawMessage(`{"type":"json_schema","json_schema":{"schema":{"required":["answer","code"]}}}`)}
	if miss := shapeMiss(schema, oneReply(`{"answer":"43"}`)); !strings.Contains(miss, "code") {
		t.Errorf("the miss should name the key that is missing: %q", miss)
	}
	if miss := shapeMiss(schema, oneReply(`{"answer":"43","code":7}`)); miss != "" {
		t.Errorf("both keys keeps the shape: %q", miss)
	}
	tools := map[string]json.RawMessage{"tools": json.RawMessage(`[{"type":"function"}]`)}
	call := func(args string) []byte {
		return []byte(`{"choices":[{"message":{"tool_calls":[{"function":{"name":"get_weather","arguments":` + args + `}}]}}]}`)
	}
	if miss := shapeMiss(tools, call(`{"city":"Madrid"}`)); miss != "" {
		t.Errorf("an object of arguments keeps the shape: %q", miss)
	}
	if miss := shapeMiss(tools, call(`"not json at all"`)); miss == "" {
		t.Error("arguments that are not a JSON object miss")
	}
	// A text answer with no tool call at all is not a shape miss: the
	// request offered tools, it did not demand one.
	if miss := shapeMiss(tools, oneReply("I cannot call tools here.")); miss != "" {
		t.Errorf("a text answer to a tools request is not a miss: %q", miss)
	}
}

// A schema whose keys live inside another key is checked inside it too: a
// nested miss says what and where.
func TestShapeMissReadsNestedKeys(t *testing.T) {
	schema := map[string]json.RawMessage{"response_format": json.RawMessage(
		`{"type":"json_schema","json_schema":{"schema":{"type":"object","properties":{"user":{"type":"object","properties":{"name":{"type":"string"}},"required":["name"]}},"required":["user"]}}}`)}
	if miss := shapeMiss(schema, oneReply(`{"user":{}}`)); !strings.Contains(miss, "name") || !strings.Contains(miss, "user") {
		t.Errorf("a nested miss should say what and where: %q", miss)
	}
	if miss := shapeMiss(schema, oneReply(`{"user":{"name":"Ada"}}`)); miss != "" {
		t.Errorf("a nested object keeping its keys keeps the shape: %q", miss)
	}
	if miss := shapeMiss(schema, oneReply(`{"user":"not an object"}`)); miss == "" {
		t.Errorf("a declared object must reject a string: %q", miss)
	}
}

// An answer read only in part is not whole, and no check may be claimed on
// it: the relay passes such an answer on with nothing counted for it.
func TestReadShapeAnswerSaysWhetherWhole(t *testing.T) {
	whole := strings.Repeat("x", largestShapeAnswer)
	b, ok := readShapeAnswer(strings.NewReader(whole))
	if !ok || len(b) != len(whole) {
		t.Errorf("an answer at the most should be whole: ok=%v len=%d", ok, len(b))
	}
	reader := strings.NewReader(whole + "more")
	b, ok = readShapeAnswer(reader)
	if ok || len(b) != largestShapeAnswer+1 || b[len(b)-1] != 'm' || reader.Len() != 3 {
		t.Errorf("the relay must retain the lookahead byte: ok=%v len=%d", ok, len(b))
	}
	if _, ok := readShapeAnswer(brokenReader{}); ok {
		t.Error("a read that breaks is not whole")
	}
}

type brokenReader struct{}

func (brokenReader) Read([]byte) (int, error) { return 0, errors.New("the engine stopped") }

// shapedCalls counts how many times the stand-in was asked a shape question.
func shapedCalls(t *testing.T) int {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(os.Getenv("SAYA_TEST_DIR"), "shaped"))
	if err != nil {
		return 0
	}
	return strings.Count(string(b), "\n")
}

func shapeLink(t *testing.T, e *Engine) (ok, fixed, miss int) {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	l := e.links["aria"]
	return l.ShapeOK, l.ShapeFixed, l.ShapeMiss
}

// relay sends one chat request through the relay and returns the recorder.
func relay(t *testing.T, e *Engine, body string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	e.pass(w, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body)), Module{ID: "aria", Priority: 1})
	return w
}

const shapeReq = `{"model":"%s","messages":[{"role":"user","content":"What is 17 + 26?"}],"response_format":{"type":"json_object"}}`

// An answer that misses the shape is asked once more with the miss named,
// and the asking again is what the caller gets.
func TestShapeRelayAsksOnceMore(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	useKnobs(t, knobs{ReplyMS: 5}) // the stand-in misses until asked again
	give(t, e, qwenPack)
	w := relay(t, e, fmt.Sprintf(shapeReq, packID))
	if got := w.Header().Get("X-Saya-Shape"); got != "fixed" {
		t.Errorf("shape header = %q, want fixed", got)
	}
	if !strings.Contains(w.Body.String(), `answer`) {
		t.Errorf("the caller should get the fixed answer: %s", w.Body.String())
	}
	ok, fixed, miss := shapeLink(t, e)
	if ok != 0 || fixed != 1 || miss != 0 {
		t.Errorf("counting: ok=%d fixed=%d miss=%d", ok, fixed, miss)
	}
	if n := shapedCalls(t); n != 2 {
		t.Errorf("the engine was asked %d times, want 2 (the answer and the asking again)", n)
	}
}

// An answer that keeps the shape goes on as it is, counted once.
func TestShapeRelayKeepsWhatIsAsked(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	useKnobs(t, knobs{ReplyMS: 5, Shape: 1})
	give(t, e, qwenPack)
	w := relay(t, e, fmt.Sprintf(shapeReq, packID))
	if got := w.Header().Get("X-Saya-Shape"); got != "ok" {
		t.Errorf("shape header = %q, want ok", got)
	}
	if !strings.Contains(w.Body.String(), `answer`) {
		t.Errorf("the caller should get the answer: %s", w.Body.String())
	}
	ok, fixed, miss := shapeLink(t, e)
	if ok != 1 || fixed != 0 || miss != 0 {
		t.Errorf("counting: ok=%d fixed=%d miss=%d", ok, fixed, miss)
	}
	if n := shapedCalls(t); n != 1 {
		t.Errorf("the engine was asked %d times, want 1", n)
	}
}

// An answer that misses twice goes on as it is, with the miss counted and
// the header saying so: the caller is never left without an answer.
func TestShapeRelayPassesAMissOn(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	useKnobs(t, knobs{ReplyMS: 5, Shape: 2}) // misses every time
	give(t, e, qwenPack)
	w := relay(t, e, fmt.Sprintf(shapeReq, packID))
	if got := w.Header().Get("X-Saya-Shape"); got != "missed" {
		t.Errorf("shape header = %q, want missed", got)
	}
	if !strings.Contains(w.Body.String(), "43 lantern 7491") {
		t.Errorf("the caller should get the first answer: %s", w.Body.String())
	}
	ok, fixed, miss := shapeLink(t, e)
	if ok != 0 || fixed != 0 || miss != 1 {
		t.Errorf("counting: ok=%d fixed=%d miss=%d", ok, fixed, miss)
	}
	if n := shapedCalls(t); n != 2 {
		t.Errorf("the engine was asked %d times, want 2 and no more", n)
	}
}

// The cards drew for every answer the engine wrote, including the answer a
// shape retry dropped: the energy view counts what was written, not only
// what was delivered, or tokens per joule understates for every retry.
func TestShapeRetryCountsWhatWasWritten(t *testing.T) {
	for _, knob := range []struct {
		shape int
		want  int64 // the tokens the energy view gains
	}{
		{0, 40}, // the first answer missed and the asking again fixed it: both were written
		{1, 20}, // the first answer kept the shape: one answer, written once
		{2, 40}, // both answers missed: both were written, and one was delivered
	} {
		t.Run(fmt.Sprintf("shape-%d", knob.shape), func(t *testing.T) {
			e := newEngine(t, rx7900xtx)
			useKnobs(t, knobs{ReplyMS: 5, Shape: knob.shape})
			give(t, e, qwenPack)
			// One plain answer first: the start and its sanity check happen
			// before the count, so what is gained is the shape answers alone.
			relay(t, e, `{"model":"`+packID+`","messages":[{"role":"user","content":"Hi"}]}`)
			e.mu.Lock()
			before := e.drew.tokens
			e.mu.Unlock()
			relay(t, e, fmt.Sprintf(shapeReq, packID))
			e.mu.Lock()
			gained := e.drew.tokens - before
			e.mu.Unlock()
			if gained != knob.want {
				t.Errorf("the energy view gained %d tokens, want %d", gained, knob.want)
			}
		})
	}
}

// A streamed answer that asked for a shape is passed through word by word:
// it cannot be asked again, so nothing is claimed for it.
func TestShapeRelayLeavesStreamingAlone(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	useKnobs(t, knobs{ReplyMS: 5, Shape: 2})
	give(t, e, qwenPack)
	body := strings.TrimSuffix(fmt.Sprintf(shapeReq, packID), "}") + `,"stream":true}`
	w := relay(t, e, body)
	if got := w.Header().Get("X-Saya-Shape"); got != "" {
		t.Errorf("a streamed answer should not carry a shape header: %q", got)
	}
	if !strings.Contains(w.Body.String(), "Hello ") || !strings.Contains(w.Body.String(), "[DONE]") {
		t.Errorf("the stream should go on as it is: %s", w.Body.String())
	}
	ok, fixed, miss := shapeLink(t, e)
	if ok != 0 || fixed != 0 || miss != 0 {
		t.Errorf("counting: ok=%d fixed=%d miss=%d", ok, fixed, miss)
	}
	if n := shapedCalls(t); n != 1 {
		t.Errorf("the engine was asked %d times, want 1", n)
	}
}

func TestShapeOptionalAndRequiredTool(t *testing.T) {
	fields := map[string]json.RawMessage{"response_format": json.RawMessage(`{"type":"json_schema","json_schema":{"schema":{"properties":{"optional":{"type":"object","required":["key"]}}}}}`)}
	if miss := shapeMiss(fields, oneReply("{}")); miss != "" {
		t.Error(miss)
	}
	if shapeMiss(fields, oneReply(`{"optional":{}}`)) == "" {
		t.Error("present optional object must satisfy nested requirements")
	}
	fields = map[string]json.RawMessage{"tool_choice": json.RawMessage(`"required"`)}
	if shapeMiss(fields, oneReply("plain text")) == "" {
		t.Error("missing required call")
	}
}

func TestShapeChecksEveryChoiceAndNamedTool(t *testing.T) {
	fields := map[string]json.RawMessage{"tool_choice": json.RawMessage(`{"type":"function","function":{"name":"lookup"}}`)}
	if shapeMiss(fields, []byte(`{"choices":[{"message":{"tool_calls":[{"function":{"name":"other","arguments":{}}}]}}]}`)) == "" {
		t.Error("wrong function was accepted")
	}
	fields = map[string]json.RawMessage{"response_format": json.RawMessage(`{"type":"json_object"}`)}
	if shapeMiss(fields, []byte(`{"choices":[{"message":{"content":"{}"}},{"message":{"content":"bad"}}]}`)) == "" {
		t.Error("invalid second choice was accepted")
	}
}

func TestOversizeShapeRelayIsByteExact(t *testing.T) {
	for _, body := range []string{"abcd", "abcde", "abcΣmore"} {
		w := httptest.NewRecorder()
		resp := &http.Response{Body: io.NopCloser(strings.NewReader(body)), StatusCode: 200}
		ok := new(Engine).passShapeLimit(w, nil, nil, nil, "model", nil, resp, 3)
		if !ok || w.Body.String() != body || w.Header().Get("X-Saya-Shape") != "" {
			t.Errorf("relay result %v %q", ok, w.Body.String())
		}
	}
}

func TestSchemaNestingLimit(t *testing.T) {
	data, schema := "{}", "{}"
	for range 36 {
		data = `{"k":` + data + "}"
		schema = `{"properties":{"k":` + schema + "}}"
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(data), &obj); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(schemaMiss(obj, json.RawMessage(schema), ""), "32-level") {
		t.Fatal("unsupported nesting was accepted")
	}
}
