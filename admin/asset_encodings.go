package admin

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Only existing embedded assets and files verified against the custom bundle
// manifest reach this cache. Each handler owns its finite set of encodings.
type assetEncodings struct {
	compressed sync.Map
}

func wantsGzip(h http.Header) bool {
	explicit, wildcard, identity := -1.0, -1.0, -1.0
	for _, line := range h.Values("Accept-Encoding") {
		for token := range strings.SplitSeq(line, ",") {
			name, params, ok := strings.Cut(token, ";")
			q := 1.0
			if ok {
				key, value, found := strings.Cut(params, "=")
				weight, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
				if !found || !strings.EqualFold(strings.TrimSpace(key), "q") || err != nil || !(weight >= 0 && weight <= 1) {
					q = 0
				} else {
					q = weight
				}
			}
			switch strings.ToLower(strings.TrimSpace(name)) {
			case "gzip":
				explicit = q
			case "*":
				wildcard = q
			case "identity":
				identity = q
			}
		}
	}
	if explicit < 0 {
		explicit = wildcard
	}
	return explicit > 0 && explicit >= identity
}

type assetResponse struct {
	http.ResponseWriter
	immutable bool
}

func (w assetResponse) WriteHeader(status int) {
	if status >= 400 {
		setNoCacheHeaders(w)
	} else if w.immutable && (status == http.StatusOK || status == http.StatusPartialContent) {
		h := w.Header()
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
		h.Del("CDN-Cache-Control")
		h.Del("Pragma")
		h.Del("Expires")
	}
	w.ResponseWriter.WriteHeader(status)
}

func (a *assetEncodings) serve(w http.ResponseWriter, r *http.Request, path string, stream io.ReadSeeker) {
	immutable := bundleChunk.MatchString(path) && strings.HasSuffix(path, ".js")
	if strings.HasSuffix(path, ".js") || strings.HasSuffix(path, ".css") {
		w.Header().Add("Vary", "Accept-Encoding")
		if r.Header.Get("Range") == "" && wantsGzip(r.Header) {
			once, _ := a.compressed.LoadOrStore(path, sync.OnceValues(func() ([]byte, error) {
				var data bytes.Buffer
				gz := gzip.NewWriter(&data)
				if _, err := io.Copy(gz, stream); err != nil {
					return nil, err
				}
				if err := gz.Close(); err != nil {
					return nil, err
				}
				return data.Bytes(), nil
			}))
			body, err := once.(func() ([]byte, error))()
			if err != nil {
				http.Error(w, "asset unavailable", http.StatusInternalServerError)
				return
			}
			stream = bytes.NewReader(body)
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		}
	}
	http.ServeContent(assetResponse{w, immutable}, r, path, time.Time{}, stream)
}
