package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/downloads"
)

func mediaCommand(output io.Writer) *cli.Command {
	return &cli.Command{Name: "media", Usage: "Maintain the private media and file store", Commands: []*cli.Command{{
		Name:  "prune",
		Usage: "Delete stored file bytes that no record has named for the grace period (dry run unless --apply)",
		Flags: []cli.Flag{privateFilesDirFlag(), downloadMirrorFlag(),
			&cli.DurationFlag{Name: "grace", Usage: "Time since the last record naming a file went away, at least 24h", Value: downloads.DefaultPruneGrace},
			&cli.BoolFlag{Name: "apply", Usage: "Delete the files; without it the command only reports what it would delete"}},
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.NArg() != 0 {
				return errors.New("media prune takes no arguments")
			}
			dir := c.String("private-files-dir")
			if dir == "" {
				return errors.New("set --private-files-dir or PRESSPROUT_PRIVATE_FILES_DIR")
			}
			mirror, err := configuredDownloadMirror(c)
			if err != nil {
				return err
			}
			store, err := openCommandStore(ctx, c)
			if err != nil {
				return err
			}
			defer store.Close()
			report, err := downloads.Prune(ctx, dir, store, downloads.PruneOptions{Grace: c.Duration("grace"), Apply: c.Bool("apply"), Mirror: mirror})
			if err != nil {
				return err
			}
			return json.NewEncoder(output).Encode(report)
		},
	}}}
}
