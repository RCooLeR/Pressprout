package app

import (
	"context"
	"errors"
	"io"

	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/networkroutes"
)

// Produce a complete Caddyfile before writing anything to stdout. The host
// operator controls backend addresses and when to apply the configuration.
func networkRoutesCommand(output io.Writer) *cli.Command {
	return &cli.Command{
		Name: "routes", Usage: "Render the network's Caddyfile using a local backend map",
		Flags: []cli.Flag{&cli.StringFlag{Name: "backends-file", Required: true, Usage: "Local JSON mapping site IDs to loopback upstreams"}},
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.NArg() != 0 {
				return errors.New("network routes takes named options only")
			}
			mapping, err := readBoundedTextFile(c.String("backends-file"), 2<<20)
			if err != nil {
				return errors.New("could not read the network backend map (maximum 2 MiB)")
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
			sites, err := store.NetworkDirectorySnapshot(ctx, primary.SiteID)
			if err != nil {
				return err
			}
			config, err := networkroutes.Caddyfile(sites, []byte(mapping))
			if err != nil {
				return err
			}
			_, err = output.Write(config)
			return err
		},
	}
}
