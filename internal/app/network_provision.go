package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// The desk reserves a name and origins. Only the host operator supplies the
// target database and bootstrap credentials, through local files.
func networkProvisionCommand(output io.Writer) *cli.Command {
	return &cli.Command{
		Name: "provision", Usage: "Initialize the destination database for a reserved network site",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "key", Required: true, Usage: "Reservation key from the network desk"},
			&cli.StringFlag{Name: "target-engine", Required: true, Usage: "Destination database engine"},
			&cli.StringFlag{Name: "target-dsn-file", Required: true, Usage: "Local file containing destination database connection settings"},
			&cli.StringFlag{Name: "username", Required: true, Usage: "Initial destination administrator username"},
			&cli.StringFlag{Name: "password-file", Required: true, Usage: "Local file containing the initial administrator password"},
			&cli.StringFlag{Name: "modules", Usage: "Comma-separated built-in modules the new site turns on, \"all\" or \"none\" (default: analytics,collaboration,aegrail-gate)"},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.NArg() != 0 {
				return errors.New("network provision takes named options only")
			}
			modules := builtinmodules.Defaults()
			if c.IsSet("modules") {
				var err error
				if modules, err = parseModuleList(c.String("modules")); err != nil {
					return err
				}
			}
			primary, err := openCommandStore(ctx, c)
			if err != nil {
				return err
			}
			defer primary.Close()
			if err := primary.CheckReady(ctx); err != nil {
				return err
			}
			home, err := primary.InstalledSite(ctx)
			if err != nil {
				return err
			}
			key := c.String("key")
			plan, err := primary.NetworkProvision(ctx, home.SiteID, key)
			if err != nil {
				return err
			}
			username, verifier, err := firstAdministrator(c)
			if err != nil {
				return err
			}
			engine := storage.Engine(c.String("target-engine"))
			dsn, err := readBoundedTextFile(c.String("target-dsn-file"), 64<<10)
			if err != nil {
				return errors.New("could not read destination database settings")
			}
			dsn = strings.TrimRight(dsn, "\r\n")
			target, err := storage.Open(ctx, engine, dsn)
			if err != nil {
				return err
			}
			defer target.Close()
			destination, err := target.ProvisionDestination(ctx, dsn)
			if err != nil {
				return err
			}
			registry := commandRegistry(c)
			var saved storage.NetworkSite
			err = target.WithSiteInstallationLock(ctx, func() error {
				if err := target.CheckSiteInstallTarget(ctx); err != nil {
					return err
				}
				receipt, err := target.InstalledSite(ctx)
				empty := errors.Is(err, storage.ErrNotFound)
				switch {
				case err != nil && !empty:
					return err
				case !empty && (plan.SiteID != receipt.SiteID || plan.HostID != receipt.HostID):
					return storage.ErrSiteInstallOccupied
				}
				// Claim once, after the read-only preflight and before migrating
				// the target. Concurrent retries cannot initialize a second site.
				bound, err := primary.BindNetworkProvision(ctx, home.SiteID, key, plan.SiteID, destination)
				if err != nil {
					return err
				}
				switch {
				case !empty:
					if err := installedSiteReady(ctx, target, registry); err != nil {
						return err
					}
				case bound.ProvisionState == "ready" || bound.ProvisionState == "installed":
					return errors.New("the registered installation is missing; restore its backup")
				default:
					if err := prepareSiteSchema(ctx, target, engine, dsn, registry); err != nil {
						return err
					}
					receipt, err = target.InstallNetworkSite(ctx, username, verifier, bound.SiteID, bound.HostID, modules)
					if err != nil {
						return err
					}
				}
				// A stopped process may have committed the target first. Its
				// durable receipt lets the next run complete the primary record.
				saved, err = primary.CompleteNetworkProvision(ctx, home.SiteID, key, receipt.SiteID, receipt.HostID, destination)
				return err
			})
			if err != nil {
				return err
			}
			return json.NewEncoder(output).Encode(saved)
		},
	}
}
