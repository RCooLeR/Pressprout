package app

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/RCooLeR/Pressprout/internal/rendering"
)

// localThemeWatch is an opt-in development reader. Requests check the prepared
// directory at most once per second; other requests keep using the last valid
// renderer while one caller compiles a candidate. It owns no background work.
type localThemeWatch struct {
	mu       sync.Mutex
	current  *rendering.Renderer
	next     time.Time
	loading  bool
	problem  string
	load     func() (*rendering.Renderer, error)
	now      func() time.Time
	rejected func(context.Context, error)
}

func newLocalThemeWatch(directory string, initial *rendering.Renderer) *localThemeWatch {
	return &localThemeWatch{
		current: initial, next: time.Now().Add(time.Second), now: time.Now,
		load: func() (*rendering.Renderer, error) { return rendering.Load(directory) },
		rejected: func(ctx context.Context, err error) {
			slog.WarnContext(ctx, "local theme reload rejected; keeping the last valid renderer", "error", err)
		},
	}
}

func (w *localThemeWatch) theme(ctx context.Context) (*rendering.Renderer, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	w.mu.Lock()
	current := w.current
	if w.loading || w.now().Before(w.next) {
		w.mu.Unlock()
		return current, nil
	}
	w.loading = true
	w.mu.Unlock()

	candidate, err := w.load()
	w.mu.Lock()
	w.loading = false
	w.next = w.now().Add(time.Second)
	report := false
	if err == nil {
		w.current, w.problem = candidate, ""
	} else {
		report = w.problem != err.Error()
		w.problem = err.Error()
	}
	current = w.current
	w.mu.Unlock()
	if report {
		w.rejected(ctx, err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return current, nil
}
