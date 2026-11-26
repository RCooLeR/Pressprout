// Package host runs the Pressprout command line, web server and worker in a
// custom executable that links trusted Go modules.
package host

import (
	"context"
	"io"

	"pressprout/internal/app"
	"pressprout/pkg/extension"
)

// Run executes one command. Pass os.Args, including the executable name, and
// os.Stdout from main. The context controls the lifetime of serving and workers.
// Each registration adds its package to this invocation's bundled modules.
// Registration or dependency errors are returned before the command starts.
func Run(ctx context.Context, args []string, output io.Writer, register ...func(*extension.Builder) error) error {
	return app.Run(ctx, args, output, register...)
}
