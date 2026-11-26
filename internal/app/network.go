package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/urfave/cli/v3"
)

// The installation's local database operator designates the network manager.
// An ordinary site administrator cannot elevate their own account from the desk.
func networkCommand(output io.Writer) *cli.Command {
	change := func(ctx context.Context, c *cli.Command) error {
		if c.NArg() != 0 {
			return errors.New("network access commands take named options only")
		}
		store, err := openCommandStore(ctx, c)
		if err != nil {
			return err
		}
		defer store.Close()
		if err := store.CheckReady(ctx); err != nil {
			return err
		}
		primary, err := store.InstalledSite(ctx)
		if err != nil {
			return err
		}
		enabled := c.Name == "enable"
		if enabled {
			actor, err := scheduleUUID(c, "user-id")
			if err != nil {
				return err
			}
			if err := store.EnableNetworkDirectory(ctx, primary.SiteID, actor); err != nil {
				return err
			}
		} else if err := store.DisableNetworkDirectory(ctx, primary.SiteID); err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(map[string]any{"site_id": primary.SiteID, "enabled": enabled})
	}
	return &cli.Command{Name: "network", Usage: "Manage the network directory on the primary installation", Commands: []*cli.Command{
		{Name: "enable", Usage: "Grant an existing local account access to the network directory",
			Flags: []cli.Flag{&cli.StringFlag{Name: "user-id", Required: true}}, Action: change},
		{Name: "disable", Usage: "Revoke network directory access and retain its site records", Action: change},
		networkProvisionCommand(output),
		networkRoutesCommand(output),
		networkUpgradeCommand(output),
	}}
}
