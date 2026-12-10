package httpserver

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type flushRecordingWriter struct {
	header  http.Header
	status  int
	writes  [][]byte
	flushes int
}

func (w *flushRecordingWriter) Header() http.Header {
	if w.header == nil {
		w.header = make(http.Header)
	}
	return w.header
}

func (w *flushRecordingWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
}

func (w *flushRecordingWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	cp := append([]byte(nil), p...)
	w.writes = append(w.writes, cp)
	return len(p), nil
}

func (w *flushRecordingWriter) Flush() {
	w.flushes++
}

func TestHTMLCaptureWriterStreamsNonHTMLAndPreservesFlusher(t *testing.T) {
	t.Run("binary download streams without buffering", func(t *testing.T) {
		dst := &flushRecordingWriter{}
		cw := &htmlCaptureWriter{dst: dst, header: make(http.Header)}
		cw.Header().Set("Content-Type", "application/octet-stream")
		cw.Header().Set("Accept-Ranges", "bytes")
		cw.Header().Set("Content-Range", "bytes 0-15/16")
		cw.WriteHeader(http.StatusPartialContent)
		_, _ = cw.Write([]byte("01234567"))
		_, _ = cw.Write([]byte("89abcdef"))

		if !cw.streamed {
			t.Fatal("expected binary response to stream directly")
		}
		if cw.body.Len() != 0 {
			t.Fatalf("expected zero buffered bytes, got %d", cw.body.Len())
		}
		if dst.status != http.StatusPartialContent || dst.Header().Get("Content-Range") != "bytes 0-15/16" {
			t.Fatalf("unexpected streamed status/headers: %d %+v", dst.status, dst.Header())
		}
		if len(dst.writes) != 2 || !bytes.Equal(bytes.Join(dst.writes, nil), []byte("0123456789abcdef")) {
			t.Fatalf("expected 2 direct streamed writes, got %d", len(dst.writes))
		}
	})

	t.Run("SSE dev reload receives working http.Flusher", func(t *testing.T) {
		dst := &flushRecordingWriter{}
		cw := &htmlCaptureWriter{dst: dst, header: make(http.Header)}
		var rw http.ResponseWriter = cw
		flusher, ok := rw.(http.Flusher)
		if !ok {
			t.Fatal("htmlCaptureWriter does not implement http.Flusher")
		}
		rw.Header().Set("Content-Type", "text/event-stream")
		_, _ = rw.Write([]byte(": connected\n\n"))
		flusher.Flush()

		if !cw.streamed || dst.flushes != 1 || dst.Header().Get("Content-Type") != "text/event-stream" {
			t.Fatalf("expected flushed SSE stream, streamed=%t flushes=%d ct=%q", cw.streamed, dst.flushes, dst.Header().Get("Content-Type"))
		}
	})

	t.Run("HTML response buffers for bar injection", func(t *testing.T) {
		dst := httptest.NewRecorder()
		cw := &htmlCaptureWriter{dst: dst, header: make(http.Header)}
		cw.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = cw.Write([]byte("<html><body>hello</body></html>"))

		if cw.streamed {
			t.Fatal("expected text/html response to buffer for injection")
		}
		if dst.Body.Len() != 0 {
			t.Fatalf("expected dst to remain untouched until injection, got %q", dst.Body.String())
		}
		if !strings.Contains(cw.body.String(), "hello") {
			t.Fatalf("expected buffered HTML body, got %q", cw.body.String())
		}
	})
}
