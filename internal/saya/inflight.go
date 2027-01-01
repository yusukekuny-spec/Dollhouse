package saya

import (
	"encoding/json"
	"io"
	"net/http"
)

// mostInFlight is how many requests to models one module may have under way at
// once. Each may carry a body of up to largestRequest, read whole, so without a
// limit one module could make Saya hold gigabytes.
const mostInFlight = 8

// takeSlot takes one of a module's request slots, or says no when all are in use.
func (e *Engine) takeSlot(id string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.inflight == nil {
		e.inflight = map[string]int{}
	}
	if e.inflight[id] >= mostInFlight {
		return false
	}
	e.inflight[id]++
	return true
}

// giveSlot gives back what takeSlot took.
func (e *Engine) giveSlot(id string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.inflight[id]--; e.inflight[id] <= 0 {
		delete(e.inflight, id)
	}
}

// Request bodies held at once, counted while each request is under way, so
// that large requests cannot make Saya hold more memory than this.
const (
	keyBodies = 128 << 20 // for one module, or for the user's own requests
	allBodies = 512 << 20 // for everyone together
)

// bodyRoom is kept free after a body, so the model's name can be put in place.
const bodyRoom = 1 << 10

// takeBytes counts n more bytes of bodies for id, or says no when that would
// pass id's share or the total.
func (e *Engine) takeBytes(id string, n int64) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.bodies == nil {
		e.bodies = map[string]int64{}
	}
	if e.bodies[id]+n > keyBodies || e.allBodies+n > allBodies {
		return false
	}
	e.bodies[id] += n
	e.allBodies += n
	return true
}

// giveBytes gives back what takeBytes counted.
func (e *Engine) giveBytes(id string, n int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.allBodies -= n
	if e.bodies[id] -= n; e.bodies[id] <= 0 {
		delete(e.bodies, id)
	}
}

// overBudget is why a body was not read: this caller or everyone holds too much.
func (e *Engine) overBudget(id string, n int64) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.bodies[id]+n > keyBodies {
		return "Saya is already holding as much request data from this module as it allows. Wait for an answer to finish, then try again."
	}
	return "Saya is holding as much request data as it allows right now. Try again in a moment."
}

// readBody reads a request's body once, into one buffer with room to put the
// model's name in place. What it holds is counted against who's share until
// the request ends: the caller gives back held with giveBytes. On a problem
// it has answered the request and gives back nothing.
func (e *Engine) readBody(w http.ResponseWriter, r *http.Request, who string) (body []byte, held int64, ok bool) {
	if r.ContentLength > largestRequest {
		fail(w, http.StatusRequestEntityTooLarge, "The request is too large.")
		return nil, 0, false
	}
	size := int64(64 << 10) // grows as it is read, when the size is not given
	if r.ContentLength >= 0 {
		size = r.ContentLength
	}
	refuse := func(n int64) {
		why := e.overBudget(who, n)
		e.giveBytes(who, held)
		w.Header().Set("Retry-After", "5")
		fail(w, http.StatusTooManyRequests, why)
	}
	if !e.takeBytes(who, size) {
		refuse(size)
		return nil, 0, false
	}
	held = size
	body = make([]byte, 0, size+bodyRoom)
	in := http.MaxBytesReader(w, r.Body, largestRequest)
	for {
		if len(body) == cap(body) {
			more := int64(cap(body))
			if !e.takeBytes(who, more) {
				refuse(more)
				return nil, 0, false
			}
			held += more
			body = append(make([]byte, 0, int64(cap(body))+more), body...)
		}
		n, err := in.Read(body[len(body):cap(body)])
		body = body[:len(body)+n]
		if err == io.EOF {
			return body, held, true
		}
		if err != nil {
			e.giveBytes(who, held)
			fail(w, http.StatusRequestEntityTooLarge, "The request is too large.")
			return nil, 0, false
		}
	}
}

// topFields is a request's top-level fields as parts of body itself, not
// copies, or nil when body is not one JSON object. models is where each
// "model" value lies, so that the name can be replaced in place.
func topFields(body []byte) (fields map[string]json.RawMessage, models [][2]int) {
	if !json.Valid(body) {
		return nil, nil
	}
	return splitObject(body)
}

// splitObject is topFields for a body already known to be valid JSON.
func splitObject(body []byte) (fields map[string]json.RawMessage, models [][2]int) {
	i := skipSpace(body, 0)
	if i >= len(body) || body[i] != '{' {
		return nil, nil
	}
	fields = map[string]json.RawMessage{}
	for i = skipSpace(body, i+1); i < len(body) && body[i] == '"'; {
		end := skipString(body, i)
		var key string
		json.Unmarshal(body[i:end], &key)
		from := skipSpace(body, skipSpace(body, end)+1) // past the colon
		to := skipValue(body, from)
		fields[key] = body[from:to:to] // no room after it, so nothing can write over the rest
		if key == "model" {
			models = append(models, [2]int{from, to})
		}
		if i = skipSpace(body, to); i < len(body) && body[i] == ',' {
			i = skipSpace(body, i+1)
		}
	}
	return fields, models
}

// elements are the values of a JSON array as parts of raw itself, or nil
// when raw is not one valid array.
func elements(raw json.RawMessage) []json.RawMessage {
	i := skipSpace(raw, 0)
	if i >= len(raw) || raw[i] != '[' || !json.Valid(raw) {
		return nil
	}
	out := []json.RawMessage{}
	for i = skipSpace(raw, i+1); i < len(raw) && raw[i] != ']'; {
		to := skipValue(raw, i)
		out = append(out, raw[i:to:to])
		if i = skipSpace(raw, to); i < len(raw) && raw[i] == ',' {
			i = skipSpace(raw, i+1)
		}
	}
	return out
}

// withModel puts name as the request's model: every top-level "model" value
// becomes it, or it is added first when there is none. It works in body's
// own room when there is enough, so the body is not copied.
func withModel(body []byte, models [][2]int, name string) []byte {
	v, _ := json.Marshal(name)
	if len(models) == 0 {
		at := skipSpace(body, 0) + 1
		field := append([]byte(`"model":`), v...)
		if body[skipSpace(body, at)] != '}' {
			field = append(field, ',')
		}
		return splice(body, at, at, field)
	}
	for k := len(models) - 1; k >= 0; k-- { // from the end, so earlier places stay right
		body = splice(body, models[k][0], models[k][1], v)
	}
	return body
}

// splice replaces body[from:to] with v, in place when body has the room.
func splice(body []byte, from, to int, v []byte) []byte {
	n := len(body) - (to - from) + len(v)
	if n > cap(body) {
		out := make([]byte, 0, n+bodyRoom)
		return append(append(append(out, body[:from]...), v...), body[to:]...)
	}
	old := len(body)
	body = body[:max(n, old)]
	copy(body[from+len(v):], body[to:old])
	copy(body[from:], v)
	return body[:n]
}

// The scanners below read JSON that json.Valid has already checked.

func skipSpace(b []byte, i int) int {
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\n' || b[i] == '\r') {
		i++
	}
	return i
}

// skipString is the end of the string that starts at b[i].
func skipString(b []byte, i int) int {
	for i++; i < len(b); i++ {
		switch b[i] {
		case '\\':
			i++
		case '"':
			return i + 1
		}
	}
	return i
}

// skipValue is the end of the value that starts at b[i].
func skipValue(b []byte, i int) int {
	if i >= len(b) {
		return i
	}
	switch b[i] {
	case '"':
		return skipString(b, i)
	case '{', '[':
		depth := 0
		for ; i < len(b); i++ {
			switch b[i] {
			case '"':
				i = skipString(b, i) - 1
			case '{', '[':
				depth++
			case '}', ']':
				if depth--; depth == 0 {
					return i + 1
				}
			}
		}
		return i
	}
	for i < len(b) && b[i] != ',' && b[i] != '}' && b[i] != ']' && b[i] != ' ' && b[i] != '\t' && b[i] != '\n' && b[i] != '\r' {
		i++
	}
	return i
}
