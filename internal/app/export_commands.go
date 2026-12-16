package app

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/exporter"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func exportCommand(output io.Writer) *cli.Command {
	return &cli.Command{Name: "export", Usage: "Write the site's content in formats other systems import", Commands: []*cli.Command{{
		Name: "wordpress", Usage: "Write a WordPress WXR 1.2 export of published articles and drafts",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "site-id", Required: true, Usage: "Site UUID"},
			&cli.StringFlag{Name: "public-origin", Required: true, Sources: cli.EnvVars("PRESSPROUT_PUBLIC_ORIGIN"), Usage: "Public origin for article links and media URLs"},
			&cli.StringFlag{Name: "types", Usage: "Comma-separated content type keys (default: every type)"},
			&cli.StringFlag{Name: "status", Value: storage.WordPressExportAll, Usage: "all, publish (published revisions) or draft (currently unpublished)"},
			&cli.StringFlag{Name: "title", Usage: "Channel title (default: the public host)"},
			&cli.StringFlag{Name: "output", Usage: "File to write; standard output when empty"},
		},
		Action: func(ctx context.Context, c *cli.Command) error { return exportWordPress(ctx, c, output) },
	}}}
}

func exportWordPress(ctx context.Context, c *cli.Command, output io.Writer) error {
	site, err := uuid.Parse(c.String("site-id"))
	if err != nil || site == uuid.Nil {
		return errors.New("site-id must be a nonzero UUID")
	}
	origin, err := httpserver.ParseOrigin(c.String("public-origin"))
	if err != nil {
		return err
	}
	query := storage.WordPressExportQuery{SiteID: site, TypeKeys: splitTypeKeys(c.String("types")), Status: c.String("status")}
	if !storage.ValidWordPressExportStatus(query.Status) {
		return exporter.ErrWordPressSelection
	}
	store, err := openContentStore(ctx, c)
	if err != nil {
		return err
	}
	defer store.Close()
	target := output
	if name := c.String("output"); name != "" {
		// Write next to the target and rename, so a failed export never leaves a partial file.
		file, err := os.CreateTemp(dirOf(name), ".pressprout-wxr-*")
		if err != nil {
			return errors.New("could not create the export file")
		}
		defer os.Remove(file.Name())
		if err := exporter.WordPress(ctx, store, file, exporter.WordPressOptions{Query: query, Origin: *origin, Title: c.String("title")}); err != nil {
			file.Close()
			return err
		}
		if err := file.Close(); err != nil {
			return errors.New("could not write the export file")
		}
		return os.Rename(file.Name(), name)
	}
	return exporter.WordPress(ctx, store, target, exporter.WordPressOptions{Query: query, Origin: *origin, Title: c.String("title")})
}

// splitTypeKeys reads "post, page" as ["post", "page"].
func splitTypeKeys(raw string) []string {
	var keys []string
	for key := range strings.SplitSeq(raw, ",") {
		if key = strings.TrimSpace(key); key != "" {
			keys = append(keys, key)
		}
	}
	return keys
}

func dirOf(name string) string {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		return name[:i+1]
	}
	return "."
}
