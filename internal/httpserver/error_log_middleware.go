package httpserver

import (
	"fmt"
	"net/http"
	"runtime/debug"
	"time"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

// CacheStats returns live HTML cache metrics for diagnostics and Prometheus /metrics.
func (h *publicHandler) CacheStats() CacheStats {
	if h == nil || h.cached == nil || h.cached.cache == nil {
		return CacheStats{}
	}
	return h.cached.cache.stats(!h.cached.opts.Disable)
}

// ClearCache drops all in-memory anonymous HTML entries on this instance.
func (h *publicHandler) ClearCache() int {
	if h == nil || h.cached == nil || h.cached.cache == nil {
		return 0
	}
	return h.cached.cache.clear()
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(p []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(p)
}

func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// RecoverAndLog catches unhandled panics and records both panics and HTTP 5xx
// responses into the diagnostics LogStore with trace correlation.
func RecoverAndLog(logs *diagnostics.LogStore, next http.Handler) http.Handler {
	if logs == nil || next == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w}
		defer func() {
			if recovered := recover(); recovered != nil {
				var traceID = diagnostics.FromContext(r.Context()).NoteLog("error")
				stack := string(debug.Stack())
				if len(stack) > 250 {
					stack = stack[:250]
				}
				logs.Record(diagnostics.LogEntry{
					Time:    time.Now().UTC(),
					Level:   "error",
					Message: fmt.Sprintf("HTTP panic on %s %s: %v", r.Method, r.URL.Path, recovered),
					Source:  "httpserver",
					TraceID: traceID,
					Attrs: map[string]string{
						"method": r.Method,
						"path":   r.URL.Path,
						"stack":  stack,
					},
				})
				if rec.status == 0 {
					http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
				}
			}
		}()
		next.ServeHTTP(rec, r)
		status := rec.status
		if status == 0 {
			status = http.StatusOK
		}
		if cap := diagnostics.FromContext(r.Context()); cap != nil {
			cap.SetStatus(status)
		}
		if status >= 500 {
			traceID := diagnostics.FromContext(r.Context()).NoteLog("error")
			logs.Record(diagnostics.LogEntry{
				Time:    time.Now().UTC(),
				Level:   "error",
				Message: fmt.Sprintf("HTTP %d on %s %s", status, r.Method, r.URL.Path),
				Source:  "httpserver",
				TraceID: traceID,
				Attrs: map[string]string{
					"method": r.Method,
					"path":   r.URL.Path,
					"status": fmt.Sprintf("%d", status),
				},
			})
		}
	})
}
