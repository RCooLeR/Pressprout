package app

import (
	"bytes"
	"context"
	"log"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

func TestDiagnosticsLoggerPreservesSinks(t *testing.T) {
	if os.Getenv("PRESSPROUT_TEST_LOGGER_CHILD") != "1" {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDiagnosticsLoggerPreservesSinks$")
		cmd.Env = append(os.Environ(), "PRESSPROUT_TEST_LOGGER_CHILD=1")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("logger subprocess: %v: %s", err, output)
		}
		return
	}
	var output bytes.Buffer
	log.SetOutput(&output)
	flags := log.Flags()
	previous := slog.Default()
	store := diagnostics.NewLogStore(10)
	restore := installDiagnosticsLogger(store)
	slog.Warn("during diagnostics")
	restore()
	slog.Warn("after diagnostics")
	log.Print("raw default")
	if store.Counts().Warnings != 1 {
		t.Fatal("default warning was not captured exactly once")
	}
	if slog.Default() != previous || log.Writer() != &output || log.Flags() != flags ||
		strings.Count(output.String(), "during diagnostics") != 1 || strings.Count(output.String(), "after diagnostics") != 1 {
		t.Fatal("default logging sink was changed, duplicated or lost")
	}
	output.Reset()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)).With("host", "fixture"))
	previous = slog.Default()
	store = diagnostics.NewLogStore(10)
	restore = installDiagnosticsLogger(store)
	slog.Warn("structured", "operation", "fixture")
	log.Print("raw custom")
	entries := store.List(diagnostics.LogFilter{Limit: 10})
	if len(entries) != 1 || entries[0].Message != "structured" || entries[0].Attrs["operation"] != "fixture" {
		t.Fatal("structured warning was not captured")
	}
	restore()
	if slog.Default() != previous || !strings.Contains(output.String(), `"host":"fixture"`) ||
		!strings.Contains(output.String(), `"operation":"fixture"`) || strings.Count(output.String(), `"msg":"structured"`) != 1 || !strings.Contains(output.String(), `"msg":"raw custom"`) {
		t.Fatal("custom handler or structured fields were changed")
	}
}
