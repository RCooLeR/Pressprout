package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/urfave/cli/v3"
)

var scaffoldModuleIDPattern = regexp.MustCompile(`^[a-z][a-z0-9-]*\.[a-z][a-z0-9-]*$`)

func moduleScaffoldCommand(output io.Writer) *cli.Command {
	return &cli.Command{
		Name:  "scaffold",
		Usage: "Create a starter trusted-Go compiled module directory targeting extension API 1.3.0",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "id", Usage: "Module ID (<vendor>.<name>, e.g. acme.sync)", Required: true},
			&cli.StringFlag{Name: "output", Usage: "New module directory path", Required: true},
		},
		Action: func(_ context.Context, c *cli.Command) error {
			id := strings.TrimSpace(c.String("id"))
			if !scaffoldModuleIDPattern.MatchString(id) || len(id) > 48 || strings.HasPrefix(id, "core.") {
				return fmt.Errorf("invalid module ID %q: use <vendor>.<name> lowercase letters/digits/hyphens", id)
			}
			outDir := strings.TrimSpace(c.String("output"))
			if outDir == "" {
				return errors.New("output directory is required")
			}
			if _, err := os.Stat(outDir); err == nil {
				return fmt.Errorf("output directory %q already exists", outDir)
			}
			if err := os.MkdirAll(outDir, 0o755); err != nil {
				return err
			}
			_, name, _ := strings.Cut(id, ".")
			pkgName := strings.ReplaceAll(name, "-", "_")
			if token.Lookup(pkgName).IsKeyword() {
				pkgName = "module_" + pkgName
			}
			jobID := id + ".sync"
			schedID := id + ".hourly"

			manifest := map[string]any{
				"id":            id,
				"version":       "1.0.0",
				"extension_api": "^1.3.0",
				"kind":          "trusted-go",
				"capabilities":  []string{"jobs.enqueue", "jobs.schedule"},
				"jobs": []map[string]any{{
					"id":              jobID,
					"queue":           "default",
					"max_attempts":    5,
					"timeout_seconds": 60,
				}},
				"schedules": []map[string]any{{
					"id":               schedID,
					"job":              jobID,
					"queue":            "bulk",
					"interval_seconds": 3600,
				}},
			}
			manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
			if err != nil {
				return err
			}
			manifestBytes = append(manifestBytes, '\n')

			goSrc := fmt.Sprintf(`package %s

import (
	"context"
	"embed"
	"log/slog"

	"github.com/RCooLeR/Pressprout/pkg/extension"
)

//go:embed module.json
var files embed.FS

// Register binds this compiled module into the Pressprout extension registry.
func Register(b *extension.Builder) error {
	return b.ModuleWithHandlers(files, extension.Handlers{
		Jobs: map[string]extension.JobHandler{
			%q: handleSync,
		},
	})
}

func handleSync(ctx context.Context, in extension.JobInput) error {
	slog.InfoContext(ctx, "running module background job", "job_type", in.JobType, "attempt", in.Attempt)
	return nil
}
`, pkgName, jobID)

			readme := fmt.Sprintf(`# %s

Starter compiled Pressprout module targeting extension API `+"`^1.3.0`"+`.

## Included contracts
- Durable background job: `+"`%s`"+` (queue `+"`default`"+`, retries up to 5 times)
- Recurring scheduled task: `+"`%s`"+` (runs hourly on queue `+"`bulk`"+`)

## Wire into your binary
1. Import this package from your custom `+"`cmd/`"+` entry point and call `+"`%s.Register(builder)`"+`.
2. Run `+"`pressprout migrate`"+` and `+"`pressprout module enable --module %s`"+`.
3. Inspect runs and trigger jobs on demand from **Tools › Queue** in the Pressprout desk.
`, id, jobID, schedID, pkgName, id)

			for rel, data := range map[string][]byte{
				"module.json": manifestBytes,
				"module.go":   []byte(goSrc),
				"README.md":   []byte(readme),
			} {
				if err := os.WriteFile(filepath.Join(outDir, rel), data, 0o644); err != nil {
					return err
				}
			}
			_, err = fmt.Fprintf(output, "Scaffolded module %s in %s\n", id, outDir)
			return err
		},
	}
}
