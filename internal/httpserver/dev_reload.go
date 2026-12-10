package httpserver

import (
	"bytes"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const DevReloadPath = "/_pressprout/dev/reload"

// DevReloadMiddleware serves an SSE stream at /_pressprout/dev/reload when
// --watch-theme is active and injects a lightweight live-reload script into
// local development HTML responses whenever theme files change on disk.
func DevReloadMiddleware(dir string, next http.Handler) http.Handler {
	if dir == "" || next == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == DevReloadPath {
			serveDevReloadSSE(dir, w, r)
			return
		}
		if r.Method != http.MethodGet {
			next.ServeHTTP(w, r)
			return
		}
		buf := &htmlCaptureWriter{dst: w, header: make(http.Header)}
		next.ServeHTTP(buf, r)
		if buf.streamed {
			return
		}
		status := buf.status
		if status == 0 {
			status = http.StatusOK
		}
		copyHeaders(w.Header(), buf.header)
		body := buf.body.Bytes()
		if strings.HasPrefix(strings.ToLower(buf.header.Get("Content-Type")), "text/html") {
			w.Header().Del("Content-Length")
			w.Header().Set("Cache-Control", "no-store")
			snippet := []byte(`<script>(function(){var e=new EventSource("` + DevReloadPath + `");e.onmessage=function(){location.reload();};})();</script>`)
			body = injectAdminBarHTML(body, snippet)
		}
		w.WriteHeader(status)
		_, _ = w.Write(body)
	})
}

func serveDevReloadSSE(dir string, w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Connection", "keep-alive")
	last := dirLatestModTime(dir)
	_, _ = fmt.Fprintf(w, ": connected\n\n")
	flusher.Flush()

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			cur := dirLatestModTime(dir)
			if cur.After(last) {
				last = cur
				_, _ = fmt.Fprintf(w, "data: reload\n\n")
				flusher.Flush()
			}
		}
	}
}

func dirLatestModTime(root string) time.Time {
	var latest time.Time
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "node_modules") {
			return filepath.SkipDir
		}
		if info, err := os.Stat(p); err == nil && info.ModTime().After(latest) {
			latest = info.ModTime()
		}
		return nil
	})
	return latest
}

var _ = bytes.Index
