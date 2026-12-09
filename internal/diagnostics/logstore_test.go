package diagnostics

import (
	"context"
	"log/slog"
	"testing"

	"github.com/google/uuid"
)

func TestLogStoreAndSlogTee(t *testing.T) {
	logs := NewLogStore(4)
	traces := NewStore(10, DefaultRetention)
	site := uuid.New()

	logger := slog.New(NewSlogTeeHandler(slog.DiscardHandler, logs))
	ctx, cap := traces.Begin(context.Background(), site, "GET", "/hello")
	logger.InfoContext(ctx, "ignored info message")
	logger.WarnContext(ctx, "slow query detected", "duration_ms", 180, "api_token", "secret-xyz")
	logger.ErrorContext(ctx, "template failed", "template", "single.html", "password", "hunter2")
	traces.Finish(cap)

	counts := logs.Counts()
	if counts.Warnings != 1 || counts.Errors != 1 || counts.TotalWarnings != 1 || counts.TotalErrors != 1 {
		t.Fatalf("unexpected counts: %+v", counts)
	}
	entries := logs.List(LogFilter{Limit: 10})
	if len(entries) != 2 {
		t.Fatalf("got %d entries, want 2", len(entries))
	}
	if entries[0].Level != "error" || entries[0].Attrs["password"] != "[redacted]" {
		t.Fatalf("expected error entry with redacted password, got %+v", entries[0])
	}
	if entries[1].Level != "warn" || entries[1].Attrs["api_token"] != "[redacted]" {
		t.Fatalf("expected warn entry with redacted api_token, got %+v", entries[1])
	}
	if entries[0].TraceID == uuid.Nil || entries[0].TraceID != entries[1].TraceID {
		t.Fatalf("expected trace correlation on both entries, got %+v and %+v", entries[0].TraceID, entries[1].TraceID)
	}

	trace, ok := traces.Get(site, entries[0].TraceID)
	if !ok || trace.Warnings != 1 || trace.Errors != 1 {
		t.Fatalf("expected trace warning/error counts (1,1), got ok=%t trace=%+v", ok, trace)
	}

	// Verify filtering and clear
	onlyErr := logs.List(LogFilter{Level: "error", TraceID: entries[0].TraceID})
	if len(onlyErr) != 1 || onlyErr[0].Message != "template failed" {
		t.Fatalf("unexpected filtered logs: %+v", onlyErr)
	}
	logs.Clear()
	if got := logs.List(LogFilter{Limit: 10}); len(got) != 0 {
		t.Fatalf("expected empty ring after Clear, got %d", len(got))
	}
	if c := logs.Counts(); c.TotalErrors != 1 || c.Errors != 0 {
		t.Fatalf("expected monotonic totals preserved after Clear, got %+v", c)
	}
}
