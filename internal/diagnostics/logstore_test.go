package diagnostics

import (
	"bytes"
	"context"
	"log"
	"log/slog"
	"strings"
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

func TestInstallSlogTeeNoDeadlockDuringAndAfterRestore(t *testing.T) {
	var buf bytes.Buffer
	prevOut := log.Writer()
	prevFlags := log.Flags()
	prevLogger := slog.Default()
	t.Cleanup(func() {
		slog.SetDefault(prevLogger)
		log.SetOutput(prevOut)
		log.SetFlags(prevFlags)
	})

	log.SetOutput(&buf)
	logs := NewLogStore(10)
	restore := InstallSlogTee(logs)

	// Both slog and standard log must work without deadlocking while installed.
	slog.Warn("active warning", "step", "during")
	log.Println("std log during tee")

	restore()

	// Both slog and standard log must also work without deadlocking after restore.
	slog.Warn("post-restore warning", "step", "after")
	log.Println("std log after restore")

	if got := logs.Counts().TotalWarnings; got != 1 {
		t.Fatalf("expected 1 warning captured during active tee, got %d", got)
	}
	if !strings.Contains(buf.String(), "active warning") || !strings.Contains(buf.String(), "std log after restore") {
		t.Fatalf("expected output written to underlying writer, got %q", buf.String())
	}
}

func TestLogStoreRedactsBearerPathsAndSecretsOnDirectRecord(t *testing.T) {
	logs := NewLogStore(10)
	sub, unsub := logs.Subscribe()
	defer unsub()

	secretToken := "secret-preview-bearer-999"
	logs.Record(LogEntry{
		Level:   "error",
		Message: "failed GET /preview/" + secretToken + " -> https://user:pw@example.com/hook?token=abc",
		Attrs: map[string]string{
			"path":   "/preview/" + secretToken,
			"token":  "raw-token",
			"detail": "reached /downloads/grant/grant-xyz-123",
		},
	})

	entries := logs.List(LogFilter{Limit: 5})
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	e := entries[0]
	if strings.Contains(e.Message, secretToken) || strings.Contains(e.Message, "user:pw") || strings.Contains(e.Message, "token=abc") {
		t.Fatalf("sensitive data leaked into log message: %q", e.Message)
	}
	if strings.Contains(e.Attrs["path"], secretToken) || e.Attrs["token"] != "[redacted]" || strings.Contains(e.Attrs["detail"], "grant-xyz-123") {
		t.Fatalf("sensitive data leaked into log attrs: %+v", e.Attrs)
	}
	subEntry := <-sub
	if strings.Contains(subEntry.Message, secretToken) || strings.Contains(subEntry.Attrs["path"], secretToken) {
		t.Fatalf("sensitive data leaked to subscriber: %+v", subEntry)
	}
}
