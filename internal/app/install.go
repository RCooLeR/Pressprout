package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

func siteCommand(output io.Writer) *cli.Command {
	return &cli.Command{
		Name: "site", Usage: "Initialize or inspect the first site",
		Commands: []*cli.Command{
			{
				Name: "init", Usage: "Install an empty site with an administrator, posts and pages",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "username", Usage: "Initial administrator username", Required: true},
					&cli.StringFlag{Name: "password-file", Usage: "File containing the initial administrator password", Required: true},
					&cli.StringFlag{Name: "modules", Usage: "First install only. Comma-separated built-in modules to turn on, \"all\" or \"none\" (default: analytics,collaboration,aegrail-gate)"},
					autoMigrateFlag(),
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.NArg() != 0 {
						return errors.New("site init takes no positional arguments")
					}
					modules := builtinmodules.Defaults()
					if c.IsSet("modules") {
						var err error
						if modules, err = parseModuleList(c.String("modules")); err != nil {
							return err
						}
					}
					username, verifier, err := firstAdministrator(c)
					if err != nil {
						return err
					}
					receipt, err := installFirstSite(ctx, c, username, verifier, modules)
					if err != nil {
						return err
					}
					return json.NewEncoder(output).Encode(receipt)
				},
			},
			{
				Name: "show", Usage: "Show the first-site installation receipt",
				Flags: []cli.Flag{&cli.BoolFlag{Name: "receipt-only", Usage: "Report whether a first-site receipt exists without checking schema readiness"}},
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.NArg() != 0 {
						return errors.New("site show takes no positional arguments")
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
					receipt, err := store.InstalledSite(ctx)
					if c.Bool("receipt-only") {
						if err != nil && !errors.Is(err, storage.ErrNotFound) {
							return err
						}
						return json.NewEncoder(output).Encode(struct {
							Installed bool `json:"installed"`
						}{err == nil})
					}
					if errors.Is(err, storage.ErrNotFound) {
						return errors.New("no first-site installation receipt found")
					}
					if err != nil {
						return err
					}
					if err := installedSiteReady(ctx, store, commandRegistry(c)); err != nil {
						return err
					}
					return json.NewEncoder(output).Encode(receipt)
				},
			},
		},
	}
}

func firstAdministrator(c *cli.Command) (string, string, error) {
	username := c.String("username")
	if !access.ValidUsername(username) {
		return "", "", errors.New("provide a valid administrator username")
	}
	password, err := readAccountPassword(c.String("password-file"))
	if err != nil {
		return "", "", err
	}
	verifier, err := access.NewPasswordVerifier(password)
	return strings.ToLower(username), verifier, err
}

// parseModuleList reads site init's --modules value: built-in module IDs, or
// "all" or "none".
func parseModuleList(value string) (builtinmodules.Set, error) {
	switch strings.TrimSpace(value) {
	case "all":
		return builtinmodules.Everything(), nil
	case "none":
		return builtinmodules.Set{}, nil
	}
	return builtinmodules.Parse(value)
}

func installFirstSite(ctx context.Context, c *cli.Command, username, verifier string, modules builtinmodules.Set) (storage.InstalledSite, error) {
	engine, dsn, err := databaseConfig(c)
	if err != nil {
		return storage.InstalledSite{}, err
	}
	store, err := storage.Open(ctx, engine, dsn)
	if err != nil {
		return storage.InstalledSite{}, err
	}
	defer store.Close()
	registry := commandRegistry(c)
	var receipt storage.InstalledSite
	err = store.WithSiteInstallationLock(ctx, func() error {
		if err := store.CheckSiteInstallTarget(ctx); err != nil {
			return err
		}
		var err error
		receipt, err = store.InstalledSite(ctx)
		if err == nil {
			// A repeated site init in a container entrypoint also upgrades the schema of an
			// installed site to this binary, unless --auto-migrate=false.
			if err := applyPendingMigrations(ctx, c, registry); err != nil {
				return err
			}
			if err := installedSiteReady(ctx, store, registry); err != nil {
				return err
			}
			if c.IsSet("modules") {
				fmt.Fprintln(c.Root().ErrWriter, "Site already initialized. --modules applies only on first install. Existing module settings are unchanged. Use Desk Settings > Modules or pressprout module enable --module <id>.")
			}
			return nil
		}
		if !errors.Is(err, storage.ErrNotFound) {
			return err
		}
		if !c.Bool("auto-migrate") {
			if err := installedSiteReady(ctx, store, registry); err != nil {
				return fmt.Errorf("site init requires a migrated database with --auto-migrate=false; run pressprout migrate first: %w", err)
			}
		} else if err := prepareSiteSchema(ctx, store, engine, dsn, registry); err != nil {
			return err
		}
		receipt, err = store.InstallSite(ctx, username, verifier, modules)
		return err
	})
	return receipt, err
}

// Both the first-site installer and the network installer use the same schema,
// module checks and transaction that creates the initial administrator.
func prepareSiteSchema(ctx context.Context, store *storage.Store, engine storage.Engine, dsn string, registry *extension.Registry) error {
	if err := store.CheckUpgradeModules(ctx, registry); err != nil {
		return err
	}
	if err := storage.MigrateAtStartup(ctx, engine, dsn); err != nil {
		return err
	}
	if err := store.CheckReady(ctx); err != nil {
		return err
	}
	if err := store.MigrateModuleRegistry(ctx, registry); err != nil {
		return err
	}
	return checkActiveModules(ctx, store, registry)
}

func installedSiteReady(ctx context.Context, store *storage.Store, registry *extension.Registry) error {
	if err := store.CheckReady(ctx); err != nil {
		if errors.Is(err, storage.ErrRestoreMaintenance) || ctx.Err() != nil {
			return err
		}
		return errors.New("installed site storage is not ready; run pressprout check and review its migration status")
	}
	if err := checkActiveModules(ctx, store, registry); err != nil {
		return fmt.Errorf("check installed site modules: %w", err)
	}
	return nil
}
