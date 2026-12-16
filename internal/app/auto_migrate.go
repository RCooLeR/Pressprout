package app

import (
	"context"
	"log/slog"

	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

// autoMigrateFlag lets site init, serve and worker bring the schema up to this binary's version
// before they check it, so a container started with a newer image does not exit on a stale schema.
func autoMigrateFlag() cli.Flag {
	return &cli.BoolFlag{Name: "auto-migrate", Value: true,
		Usage:   "Apply pending core and module migrations at startup; set false to require a separate pressprout migrate",
		Sources: cli.EnvVars("PRESSPROUT_AUTO_MIGRATE")}
}

// applyPendingMigrations applies clean pending migrations. The migration journal keeps its own
// lock, so concurrent starts wait for each other; a dirty journal, a pre-baseline database or one
// migrated by a newer binary is still refused.
func applyPendingMigrations(ctx context.Context, c *cli.Command, registry *extension.Registry) error {
	if !c.Bool("auto-migrate") {
		return nil
	}
	engine, dsn, err := databaseConfig(c)
	if err != nil {
		return err
	}
	store, err := storage.Open(ctx, engine, dsn)
	if err != nil {
		return err
	}
	defer store.Close()
	if err := store.CheckRestoreMaintenance(ctx); err != nil {
		return err
	}
	if err := store.CheckUpgradeModules(ctx, registry); err != nil {
		return err
	}
	if err := storage.MigrateAtStartup(ctx, engine, dsn); err != nil {
		return err
	}
	if err := store.MigrateModuleRegistry(ctx, registry); err != nil {
		return err
	}
	slog.InfoContext(ctx, "storage schema is current", "core_schema", storage.RequiredSchemaVersion())
	return nil
}
