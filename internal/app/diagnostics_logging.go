package app

import (
	"log"
	"log/slog"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

func installDiagnosticsLogger(store *diagnostics.LogStore) func() {
	previous := slog.Default()
	writer, flags := log.Writer(), log.Flags()
	slog.SetDefault(slog.New(diagnostics.NewSlogTeeHandler(previous.Handler(), store)))
	// The initial slog handler forwards to log. Keep its original sink rather
	// than SetDefault's bridge back into the tee, which would recurse.
	log.SetOutput(writer)
	log.SetFlags(flags)
	return func() {
		slog.SetDefault(previous)
		log.SetOutput(writer)
		log.SetFlags(flags)
	}
}
