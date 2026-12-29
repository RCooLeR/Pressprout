package remotemcp

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"time"
)

// smallRequest bounds a body that is read before the large-payload slot is
// taken. Only a tool call can be bigger.
const smallRequest = 64 << 10

// admitNative bounds the memory of requests that may carry or return a whole
// article: tool calls and large bodies take turns on one slot. Initialization
// and listing are small both ways and pass without it. Clients send several
// requests at once, so a call that finds the slot taken waits for its turn. On
// success the body has been checked and the caller runs release.
func (s *Server) admitNative(w http.ResponseWriter, r *http.Request, limit int64) (release func(), ok bool) {
	small := r.ContentLength >= 0 && r.ContentLength <= smallRequest
	if small {
		if !prepareNativeRequest(w, r, limit) {
			return nil, false
		}
		if !callsTool(r) {
			return func() {}, true
		}
	}
	// Shorter than the request's deadline, so an admitted call has time to run.
	waiting, stop := context.WithTimeout(r.Context(), s.slotWait)
	defer stop()
	slots := s.currentNativeSlots()
	select {
	case slots <- struct{}{}:
	case <-waiting.Done():
		w.Header().Set("Retry-After", "1")
		http.Error(w, "busy", http.StatusServiceUnavailable)
		return nil, false
	}
	release = func() { <-slots }
	if !small {
		// The wait does not count against the time allowed to send the body.
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(s.bodyReadTimeout()))
		if !prepareNativeRequest(w, r, limit) {
			release()
			return nil, false
		}
	}
	return release, true
}

// callsTool reports whether a prepared small request calls a tool, leaving its
// body to be read again. Anything unreadable counts as a call.
func callsTool(r *http.Request) bool {
	raw, err := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(raw))
	var envelope struct {
		Method string `json:"method"`
	}
	return err != nil || jsonv2.Unmarshal(raw, &envelope) != nil || envelope.Method == "tools/call"
}

// Inspect a native request's bounded envelope before SDK dispatch so reflected
// JSON-RPC fields remain bounded.
func prepareNativeRequest(w http.ResponseWriter, r *http.Request, limit int64) bool {
	if r.ContentLength > limit {
		_ = r.Body.Close()
		http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
		return false
	}
	reader := http.MaxBytesReader(w, r.Body, limit)
	var raw []byte
	var err error
	if r.ContentLength >= 0 && r.ContentLength <= limit {
		raw = make([]byte, int(r.ContentLength))
		_, err = io.ReadFull(reader, raw)
		if err == nil {
			var extra [1]byte
			var n int
			n, err = reader.Read(extra[:])
			if n != 0 {
				err = errors.New("request length mismatch")
			} else if errors.Is(err, io.EOF) {
				err = nil
			}
		}
	} else {
		raw, err = io.ReadAll(reader)
	}
	_ = reader.Close()
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "invalid request", http.StatusBadRequest)
		}
		return false
	}
	if !validNativeEnvelope(raw) {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	r.ContentLength = int64(len(raw))
	return true
}

// Decoder aliases the original bytes.Buffer. SkipValue validates nested JSON
// without materializing the native document as another RawMessage.
func validNativeEnvelope(raw []byte) bool {
	d := jsontext.NewDecoder(bytes.NewBuffer(raw))
	token, err := d.ReadToken()
	if err != nil || token.Kind() != '{' {
		return false
	}
	seen := make(map[string]bool)
	for d.PeekKind() != '}' {
		token, err := d.ReadToken()
		if err != nil || token.Kind() != '"' {
			return false
		}
		name := token.String()
		if name != "jsonrpc" && name != "id" && name != "method" && name != "params" || seen[name] {
			return false
		}
		seen[name] = true
		start := d.InputOffset()
		if name == "params" && d.PeekKind() == '{' {
			if !scanNativeParams(d, raw) {
				return false
			}
		} else {
			if name == "params" && d.PeekKind() != 'n' {
				return false
			}
			if d.SkipValue() != nil {
				return false
			}
		}
		size, ok := nativeValueLength(raw, start, d.InputOffset())
		if !ok || name == "id" && size > 128 || name == "method" && size > 256 || name == "jsonrpc" && size > 16 {
			return false
		}
	}
	token, err = d.ReadToken()
	if err != nil || token.Kind() != '}' {
		return false
	}
	_, err = d.ReadToken()
	return errors.Is(err, io.EOF)
}

func scanNativeParams(d *jsontext.Decoder, raw []byte) bool {
	token, err := d.ReadToken()
	if err != nil || token.Kind() != '{' {
		return false
	}
	seen := make(map[string]bool)
	for d.PeekKind() != '}' {
		token, err := d.ReadToken()
		if err != nil || token.Kind() != '"' {
			return false
		}
		name := token.String()
		if len(name) > 128 || seen[name] {
			return false
		}
		seen[name] = true
		start := d.InputOffset()
		if d.SkipValue() != nil {
			return false
		}
		size, ok := nativeValueLength(raw, start, d.InputOffset())
		if !ok || name != "arguments" && size > 16<<10 || name == "name" && size > 256 || name == "cursor" && size > 1024 {
			return false
		}
	}
	token, err = d.ReadToken()
	return err == nil && token.Kind() == '}'
}

func nativeValueLength(raw []byte, start, end int64) (int, bool) {
	if start < 0 || end < start || end > int64(len(raw)) {
		return 0, false
	}
	field := bytes.TrimSpace(raw[start:end])
	if len(field) == 0 || field[0] != ':' {
		return 0, false
	}
	field = bytes.TrimSpace(field[1:])
	return len(field), len(field) != 0
}
