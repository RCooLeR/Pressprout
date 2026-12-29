package httpserver

import (
	"compress/gzip"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

const compressMinBytes = 1024

var gzipWriterPool = sync.Pool{
	New: func() any {
		w, _ := gzip.NewWriterLevel(io.Discard, 5)
		return w
	},
}

// CompressMiddleware transparently gzip-compresses compressible HTTP responses
// (HTML, CSS, JS, JSON, XML, SVG, plain text) of at least 1 KiB when the client
// advertises gzip support in Accept-Encoding. It always adds Vary: Accept-Encoding
// for compressible media types (including HEAD and 304 responses per RFC 9110),
// weakens strong ETags when encoding changes the representation (RFC 9110 §8.8.3.3)
// and on matching gzip 304 revalidations, and bypasses SSE streams, range requests,
// small payloads, and already-compressed binary media.
func CompressMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "" || r.Header.Get("Upgrade") != "" {
			next.ServeHTTP(w, r)
			return
		}
		cw := &compressResponseWriter{
			ResponseWriter: w,
			acceptsGzip:    acceptsGzip(r.Header.Values("Accept-Encoding")),
			head:           r.Method == http.MethodHead,
			ifNoneMatch:    r.Header.Values("If-None-Match"),
		}
		defer cw.Close()
		next.ServeHTTP(cw, r)
	})
}

func acceptsGzip(values []string) bool {
	gzipSeen := false
	gzipAllowed := false
	starAllowed := false
	for _, header := range values {
		for part := range strings.SplitSeq(header, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			enc, params, _ := strings.Cut(part, ";")
			enc = strings.ToLower(strings.TrimSpace(enc))
			if enc != "gzip" && enc != "*" {
				continue
			}
			q := 1.0
			for param := range strings.SplitSeq(params, ";") {
				k, v, ok := strings.Cut(param, "=")
				if ok && strings.EqualFold(strings.TrimSpace(k), "q") {
					parsed, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
					if err != nil || parsed < 0 || parsed > 1 {
						q = 0
					} else {
						q = parsed
					}
					break
				}
			}
			if enc == "gzip" {
				gzipSeen = true
				gzipAllowed = q > 0
			} else if enc == "*" {
				starAllowed = q > 0
			}
		}
	}
	if gzipSeen {
		return gzipAllowed
	}
	return starAllowed
}

func isCompressibleContentType(contentType string) bool {
	if contentType == "" {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		mediaType, _, _ = strings.Cut(contentType, ";")
		mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	}
	if mediaType == "text/event-stream" {
		return false
	}
	if strings.HasPrefix(mediaType, "text/") {
		return true
	}
	switch mediaType {
	case "application/javascript", "application/ecmascript",
		"application/json", "application/xml",
		"image/svg+xml", "application/wasm":
		return true
	}
	return strings.HasSuffix(mediaType, "+json") || strings.HasSuffix(mediaType, "+xml")
}

func addVary(h http.Header, token string) {
	for _, existing := range h.Values("Vary") {
		for part := range strings.SplitSeq(existing, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return
			}
		}
	}
	h.Add("Vary", token)
}

func weakenETag(h http.Header) {
	etag := h.Get("ETag")
	if strings.HasPrefix(etag, `"`) {
		h.Set("ETag", "W/"+etag)
	}
}

func matchesWeakIfNoneMatch(values []string, strongETag string) bool {
	if !strings.HasPrefix(strongETag, `"`) || len(values) == 0 {
		return false
	}
	want := "W/" + strongETag
	for _, header := range values {
		for part := range strings.SplitSeq(header, ",") {
			if strings.TrimSpace(part) == want {
				return true
			}
		}
	}
	return false
}

func statusHasBody(status int) bool {
	return status >= 200 && status != http.StatusNoContent && status != http.StatusNotModified
}

type compressMode uint8

const (
	compressUndecided compressMode = iota
	compressBypass
	compressGzip
)

type compressResponseWriter struct {
	http.ResponseWriter
	acceptsGzip bool
	head        bool
	ifNoneMatch []string
	mode        compressMode
	status      int
	wroteHeader bool
	buf         []byte
	gz          *gzip.Writer
}

func (w *compressResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *compressResponseWriter) WriteHeader(status int) {
	if w.wroteHeader {
		return
	}
	// Forward 1xx informational responses (except 101 Switching Protocols)
	// without locking in final response headers or disabling compression.
	if status >= 100 && status <= 199 && status != http.StatusSwitchingProtocols {
		w.ResponseWriter.WriteHeader(status)
		return
	}
	w.wroteHeader = true
	w.status = status
	h := w.Header()
	if status == http.StatusNotModified {
		if ct := h.Get("Content-Type"); ct == "" || isCompressibleContentType(ct) {
			if h.Get("ETag") != "" || isCompressibleContentType(ct) {
				addVary(h, "Accept-Encoding")
			}
		}
		if w.acceptsGzip && matchesWeakIfNoneMatch(w.ifNoneMatch, h.Get("ETag")) {
			weakenETag(h)
		}
		w.mode = compressBypass
		w.ResponseWriter.WriteHeader(status)
		return
	}
	if !statusHasBody(status) {
		w.mode = compressBypass
		w.ResponseWriter.WriteHeader(status)
		return
	}
	if h.Get("Content-Encoding") != "" {
		w.mode = compressBypass
		w.ResponseWriter.WriteHeader(status)
		return
	}
	ct := h.Get("Content-Type")
	if w.head {
		if isCompressibleContentType(ct) {
			addVary(h, "Accept-Encoding")
		}
		w.mode = compressBypass
		w.ResponseWriter.WriteHeader(status)
		return
	}
	if ct != "" {
		if !isCompressibleContentType(ct) {
			w.mode = compressBypass
			w.ResponseWriter.WriteHeader(status)
			return
		}
		addVary(h, "Accept-Encoding")
		if !w.acceptsGzip {
			w.mode = compressBypass
			w.ResponseWriter.WriteHeader(status)
			return
		}
		if cl := h.Get("Content-Length"); cl != "" {
			if n, err := strconv.ParseInt(cl, 10, 64); err == nil && n < compressMinBytes {
				w.mode = compressBypass
				w.ResponseWriter.WriteHeader(status)
				return
			}
		}
	}
	// Stay undecided until we see enough bytes (or Content-Type via sniff) to
	// avoid compressing tiny payloads or stalling empty responses.
}

func (w *compressResponseWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	switch w.mode {
	case compressBypass:
		return w.ResponseWriter.Write(p)
	case compressGzip:
		return w.gz.Write(p)
	}
	if len(p) == 0 {
		return 0, nil
	}
	h := w.Header()
	if h.Get("Content-Type") == "" {
		ct := http.DetectContentType(p)
		h.Set("Content-Type", ct)
		if !isCompressibleContentType(ct) {
			return w.passThrough(p)
		}
		addVary(h, "Accept-Encoding")
		if !w.acceptsGzip {
			return w.passThrough(p)
		}
	}
	if len(w.buf)+len(p) < compressMinBytes {
		w.buf = append(w.buf, p...)
		return len(p), nil
	}
	return w.startGzip(p)
}

func (w *compressResponseWriter) passThrough(extra []byte) (int, error) {
	w.mode = compressBypass
	w.ResponseWriter.WriteHeader(w.status)
	if len(w.buf) > 0 {
		if _, err := w.ResponseWriter.Write(w.buf); err != nil {
			w.buf = nil
			return 0, err
		}
		w.buf = nil
	}
	if len(extra) == 0 {
		return 0, nil
	}
	return w.ResponseWriter.Write(extra)
}

func (w *compressResponseWriter) startGzip(extra []byte) (int, error) {
	w.mode = compressGzip
	h := w.Header()
	h.Del("Content-Length")
	h.Del("Accept-Ranges")
	weakenETag(h)
	h.Set("Content-Encoding", "gzip")
	w.ResponseWriter.WriteHeader(w.status)

	gz := gzipWriterPool.Get().(*gzip.Writer)
	gz.Reset(w.ResponseWriter)
	w.gz = gz
	if len(w.buf) > 0 {
		if _, err := gz.Write(w.buf); err != nil {
			w.buf = nil
			return 0, err
		}
		w.buf = nil
	}
	if len(extra) == 0 {
		return 0, nil
	}
	return gz.Write(extra)
}

func (w *compressResponseWriter) Flush() {
	switch w.mode {
	case compressUndecided:
		if w.wroteHeader {
			_, _ = w.passThrough(nil)
		}
	case compressGzip:
		if w.gz != nil {
			_ = w.gz.Flush()
		}
	}
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (w *compressResponseWriter) Close() {
	switch w.mode {
	case compressGzip:
		if w.gz != nil {
			_ = w.gz.Close()
			w.gz.Reset(io.Discard)
			gzipWriterPool.Put(w.gz)
			w.gz = nil
		}
	case compressUndecided:
		if w.wroteHeader {
			_, _ = w.passThrough(nil)
		}
	}
}
