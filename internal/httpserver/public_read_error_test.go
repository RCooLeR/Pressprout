package httpserver

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestPublicReadErrorLogsTheCauseOfServerFailures(t *testing.T) {
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	gone, leave := context.WithCancel(t.Context())
	leave()
	for _, tc := range []struct {
		name   string
		ctx    context.Context
		err    error
		status int
		logged string
	}{
		{"lookup deadline", t.Context(), fmt.Errorf("read article: %w", context.DeadlineExceeded), http.StatusServiceUnavailable, "timed_out=true"},
		{"database failure", t.Context(), fmt.Errorf("connection refused"), http.StatusServiceUnavailable, "timed_out=false"},
		{"render failure", t.Context(), fmt.Errorf("%w: template", errHTMLRender), http.StatusInternalServerError, "timed_out=false"},
		{"unknown address", t.Context(), storage.ErrNotFound, http.StatusNotFound, ""},
		{"malformed address", t.Context(), storage.ErrInvalid, http.StatusBadRequest, ""},
		{"visitor left", gone, context.Canceled, http.StatusServiceUnavailable, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var log bytes.Buffer
			slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
			w := httptest.NewRecorder()
			publicReadError(w, httptest.NewRequest(http.MethodGet, "/uk/article?preview=secret", nil).WithContext(tc.ctx), tc.err)
			if w.Code != tc.status {
				t.Errorf("status %d, want %d", w.Code, tc.status)
			}
			if strings.Contains(w.Body.String(), tc.err.Error()) {
				t.Errorf("the visitor sees the cause: %q", w.Body)
			}
			if tc.logged == "" {
				if log.Len() != 0 {
					t.Errorf("logged %q", &log)
				}
				return
			}
			for _, want := range []string{tc.logged, tc.err.Error(), "path=/uk/article"} {
				if !strings.Contains(log.String(), want) {
					t.Errorf("the log lacks %q: %s", want, &log)
				}
			}
			if strings.Contains(log.String(), "secret") {
				t.Errorf("the log holds the query: %s", &log)
			}
		})
	}
}
