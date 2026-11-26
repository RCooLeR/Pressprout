package diagnostics

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
)

// ModuleHook describes one invocation of a compiled host module.
type ModuleHook struct {
	Module     string `json:"module"`
	Hook       string `json:"hook"`
	Kind       string `json:"kind"`
	Outcome    string `json:"outcome"`
	DurationUS int64  `json:"duration_us"`
}

type moduleActionTraceKey struct{}

// BeginModuleAction prepares a sample without enrolling it in SQL or public
// rendering diagnostics. The route fingerprint identifies a fixed Desk action.
func (s *Store) BeginModuleAction(ctx context.Context, site uuid.UUID) context.Context {
	_, capture := s.Begin(ctx, site, http.MethodPost, "desk.module.action")
	if capture == nil {
		return ctx
	}
	return context.WithValue(ctx, moduleActionTraceKey{}, capture)
}

func moduleActionCapture(ctx context.Context) *Capture {
	capture, _ := ctx.Value(moduleActionTraceKey{}).(*Capture)
	return capture
}

// StartModuleAction starts timing after the host authorizes the exact target.
// Module and hook must come from the compiled binding, never the request.
func StartModuleAction(ctx context.Context, module, hook string) func(error) {
	capture := moduleActionCapture(ctx)
	if capture == nil || module == "" || hook == "" || len(module) > 64 || len(hook) > 64 {
		return nil
	}
	started := time.Now()
	return func(err error) {
		capture.mu.Lock()
		defer capture.mu.Unlock()
		if !capture.finished {
			capture.trace.ModuleHook = ModuleHook{Module: module, Hook: hook, Kind: "action",
				Outcome: hookOutcome(err), DurationUS: time.Since(started).Microseconds()}
		}
	}
}

func hookOutcome(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	default:
		return "failed"
	}
}

// FinishModuleAction retains only samples that invoked the host hook. A
// successful hook and a failed host receipt remain distinguishable.
func (s *Store) FinishModuleAction(ctx context.Context, err error) {
	capture := moduleActionCapture(ctx)
	if capture == nil {
		return
	}
	capture.mu.Lock()
	if capture.finished || capture.trace.ModuleHook == (ModuleHook{}) {
		capture.mu.Unlock()
		return
	}
	capture.trace.Outcome = hookOutcome(err)
	capture.mu.Unlock()
	s.Finish(capture)
}
