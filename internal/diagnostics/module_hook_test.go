package diagnostics

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestModuleActionTrace(t *testing.T) {
	traces := NewStore(4, time.Minute)
	site := uuid.New()
	if record := StartModuleAction(t.Context(), "library.module", "library.module.action"); record != nil {
		t.Fatal("disabled trace created a hook recorder")
	}
	unused := traces.BeginModuleAction(t.Context(), site)
	traces.FinishModuleAction(unused, errors.New("authorization failed"))
	if got := traces.Latest(site, 4); len(got) != 0 {
		t.Fatal("request without a hook was retained")
	}
	for _, tt := range []struct {
		hook, receipt        error
		hookOutcome, outcome string
	}{
		{nil, errors.New("database response"), "ok", "failed"},
		{context.DeadlineExceeded, context.DeadlineExceeded, "timeout", "timeout"},
		{context.Canceled, context.Canceled, "canceled", "canceled"},
		{errors.New("private action payload"), errors.New("private action payload"), "failed", "failed"},
	} {
		ctx := traces.BeginModuleAction(t.Context(), site)
		SQL(ctx, "must_not_be_attached", "SELECT 1", time.Now())
		record := StartModuleAction(ctx, "library.module", "library.module.action")
		record(tt.hook)
		traces.FinishModuleAction(ctx, tt.receipt)
		summary := traces.LatestSummaries(site, 1)[0]
		if got := summary.ModuleHook; got.Module != "library.module" || got.Hook != "library.module.action" ||
			got.Outcome != tt.hookOutcome || got.Kind != "action" || summary.Outcome != tt.outcome {
			t.Fatalf("unexpected hook and request outcomes: %#v", summary)
		}
		if trace, ok := traces.Get(site, summary.ID); !ok || trace.SQLCalls != 0 || trace.ModuleHook.DurationUS < 0 {
			t.Fatalf("unexpected trace: %#v", trace)
		}
		if _, ok := traces.Get(uuid.New(), summary.ID); ok {
			t.Fatal("foreign site loaded the sample")
		}
	}
}
