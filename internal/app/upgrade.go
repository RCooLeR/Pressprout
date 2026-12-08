package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/urfave/cli/v3"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

type upgradeReport struct {
	Format           string                      `json:"format"`
	Version          int                         `json:"version"`
	ObservedAt       time.Time                   `json:"observed_at"`
	Status           string                      `json:"status"`
	Target           binaryVersion               `json:"target"`
	Database         storage.DatabaseStatus      `json:"database"`
	Core             storage.CoreUpgradePlan     `json:"core"`
	ModuleInspection string                      `json:"module_inspection"`
	Modules          []storage.ModuleUpgradePlan `json:"modules"`
	CompiledModules  []extension.ModulePackage   `json:"compiled_modules"`
	NotChecked       []string                    `json:"not_checked"`
}

func upgradeCommand(output io.Writer) *cli.Command {
	return &cli.Command{Name: "upgrade", Usage: "Inspect a candidate binary before an operator-managed upgrade", Commands: []*cli.Command{
		{Name: "plan", Usage: "Read core SQL and module migration differences without changing the installation", Flags: []cli.Flag{
			&cli.DurationFlag{Name: "timeout", Value: 30 * time.Second, Usage: "Maximum database inspection time (up to five minutes)"},
			&cli.BoolFlag{Name: "sha256", Usage: "Include this candidate executable's SHA-256"},
		}, Action: func(ctx context.Context, c *cli.Command) error {
			if c.NArg() != 0 {
				return errors.New("upgrade plan accepts named flags only")
			}
			limit := c.Duration("timeout")
			if limit <= 0 || limit > 5*time.Minute {
				return errors.New("timeout must be positive and at most five minutes")
			}
			ctx, cancel := context.WithTimeout(ctx, limit)
			defer cancel()
			engine, dsn, err := databaseConfig(c)
			if err != nil {
				return errors.New("upgrade plan requires readable database settings")
			}
			store, err := storage.Open(ctx, engine, dsn)
			if err != nil {
				return errors.New("upgrade plan cannot connect to a supported database server")
			}
			defer store.Close()
			report, err := inspectUpgrade(ctx, store, engine, commandRegistry(c))
			if err != nil {
				return err
			}
			if c.Bool("sha256") {
				report.Target.SHA256, err = executableSHA256()
				if err != nil {
					return errors.New("cannot hash the candidate executable")
				}
			}
			if err := json.NewEncoder(output).Encode(report); err != nil {
				return errors.New("cannot write upgrade inspection report")
			}
			if report.Status == "blocked" {
				return errors.New("upgrade preflight found blockers; inspect the report before changing the installation")
			}
			return nil
		}},
	}}
}

func inspectUpgrade(ctx context.Context, store *storage.Store, engine storage.Engine, registry *extension.Registry) (upgradeReport, error) {
	report := upgradeReport{Format: "pressprout.upgrade-plan", Version: 1, ObservedAt: time.Now().UTC(), Status: "review_required", Target: compiledVersion(),
		Database: storage.DatabaseStatus{Engine: engine}, ModuleInspection: "not_inspected", Modules: []storage.ModuleUpgradePlan{}, CompiledModules: registry.Packages(),
		NotChecked: []string{"go_data_upgrades", "content_integrity", "theme_closure", "backup_and_restore", "external_effects", "traffic_and_worker_drain", "release_authenticity"}}
	version, err := store.ServerVersion(ctx)
	if err != nil {
		return report, errors.New("cannot inspect database server version")
	}
	// Server build strings can include deployment-specific suffixes.
	report.Database.ServerVersion = strings.TrimPrefix(version, "5.5.5-")
	report.Database.ServerVersion = upgradeServerVersion.FindString(report.Database.ServerVersion)
	if report.Database.ServerVersion == "" {
		return report, errors.New("cannot identify database server version")
	}
	report.Core, err = store.InspectCoreUpgrade(ctx)
	if err != nil {
		return report, err
	}
	if report.Core.Status == "blocked" {
		report.Status = "blocked"
		return report, nil
	}
	if report.Core.Current < 82 || report.Core.Journal != "present" {
		report.ModuleInspection = "requires_core_schema_82"
		return report, nil
	}
	report.Modules, err = store.InspectModuleUpgrade(ctx, registry)
	if err != nil {
		return report, err
	}
	report.ModuleInspection = "observed"
	for _, module := range report.Modules {
		if module.Status == "blocked" {
			report.Status = "blocked"
		}
	}
	return report, nil
}

var upgradeServerVersion = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)*`)
