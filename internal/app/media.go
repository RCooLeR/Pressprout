package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/downloads"
)

func writePruneReport(output io.Writer, report downloads.PruneReport, pruneErr error) error {
	err := json.NewEncoder(output).Encode(struct {
		downloads.PruneReport
		Complete bool `json:"complete"`
	}{report, pruneErr == nil})
	return errors.Join(pruneErr, err)
}

func mediaCommand(output io.Writer) *cli.Command {
	return &cli.Command{Name: "media", Usage: "Maintain the private media and file store", Commands: []*cli.Command{{
		Name:  "retire-version",
		Usage: "Check an unused older media version for retirement (dry run unless --apply)",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "site-id", Usage: "Site UUID", Required: true, Sources: cli.EnvVars("PRESSPROUT_SITE_ID")},
			&cli.StringFlag{Name: "file-id", Usage: "Logical file UUID", Required: true},
			&cli.StringFlag{Name: "version-id", Usage: "Older version UUID", Required: true},
			&cli.BoolFlag{Name: "apply", Usage: "Remove the version and its renditions, leaving bytes for media prune"},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.NArg() != 0 {
				return errors.New("media retire-version takes no arguments")
			}
			site, err := scheduleUUID(c, "site-id")
			if err != nil {
				return err
			}
			file, err := scheduleUUID(c, "file-id")
			if err != nil {
				return err
			}
			version, err := scheduleUUID(c, "version-id")
			if err != nil {
				return err
			}
			store, err := openCommandStore(ctx, c)
			if err != nil {
				return err
			}
			defer store.Close()
			if err := store.CheckReady(ctx); err != nil {
				return err
			}
			apply := c.Bool("apply")
			if err := store.RetireMediaVersion(ctx, site, file, version, apply); err != nil {
				return err
			}
			return json.NewEncoder(output).Encode(map[string]any{"site_id": site, "file_id": file, "version_id": version, "applied": apply})
		},
	}, {
		Name:  "prune",
		Usage: "Delete stored file bytes that no record has named for the grace period (dry run unless --apply)",
		Flags: []cli.Flag{privateFilesDirFlag(), downloadMirrorFlag(),
			&cli.DurationFlag{Name: "grace", Usage: "Time since the last record naming a file went away, at least 24h", Value: downloads.DefaultPruneGrace},
			&cli.BoolFlag{Name: "apply", Usage: "Delete eligible files. Even a dry run restores files set aside by an interrupted prune and removes their temporary names"}},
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
			return writePruneReport(output, report, err)
		},
	}}}
}
