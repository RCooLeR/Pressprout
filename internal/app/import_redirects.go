package app

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"net/url"
	"os"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func wordpressRedirectCommand(output io.Writer) *cli.Command {
	return &cli.Command{
		Name: "redirects", Usage: "Preview or apply article redirects from an offline SEO plugin CSV",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "provider", Required: true, Usage: "Source redirect manager, yoast or rank-math"},
			&cli.StringFlag{Name: "csv", Required: true, Usage: "Local redirect CSV export"},
			&cli.StringFlag{Name: "source-origin", Usage: "WordPress origin for absolute source and destination URLs"},
			&cli.StringFlag{Name: "targets", Usage: "Optional JSON map from old destination paths to published article UUIDs"},
			&cli.BoolFlag{Name: "apply", Usage: "Create eligible redirects on the destination site"},
			&cli.StringFlag{Name: "site-id", Usage: "Destination site UUID for apply"},
			&cli.StringFlag{Name: "host-id", Usage: "Destination public host UUID for apply"},
			&cli.StringFlag{Name: "actor-id", Usage: "Audit actor UUID for apply"},
		},
		Action: func(ctx context.Context, c *cli.Command) error { return runWordPressRedirects(ctx, c, output) },
	}
}

func runWordPressRedirects(ctx context.Context, c *cli.Command, output io.Writer) error {
	if c.NArg() != 0 {
		return errors.New("supply the redirect export through --csv")
	}
	var origin *url.URL
	var err error
	if c.IsSet("source-origin") {
		origin, err = httpserver.ParseOrigin(c.String("source-origin"))
		if err != nil {
			return errors.New("source-origin must be an HTTP or HTTPS origin")
		}
	}
	file, err := os.Open(c.String("csv"))
	if err != nil {
		return errors.New("could not open redirect CSV")
	}
	defer file.Close()
	plan, err := importer.ReadWordPressRedirects(file, c.String("provider"), origin)
	if err != nil {
		return err
	}
	var opts importer.RedirectCSVOptions
	if c.IsSet("targets") {
		opts.Destinations, err = readRedirectTargets(c.String("targets"))
		if err != nil {
			return err
		}
	}
	var target importer.RedirectTarget
	if c.Bool("apply") {
		if opts.SiteID, err = scheduleUUID(c, "site-id"); err != nil {
			return err
		}
		if opts.HostID, err = scheduleUUID(c, "host-id"); err != nil {
			return err
		}
		if opts.ActorID, err = scheduleUUID(c, "actor-id"); err != nil {
			return err
		}
		store, err := openContentStore(ctx, c)
		if err != nil {
			return err
		}
		defer store.Close()
		target = store
	}
	report, err := plan.Reconcile(ctx, target, opts)
	return errors.Join(err, json.NewEncoder(output).Encode(report))
}

func readRedirectTargets(filename string) (map[string]uuid.UUID, error) {
	file, err := os.Open(filename)
	if err != nil {
		return nil, errors.New("could not open redirect target map")
	}
	defer file.Close()
	const maxBytes = 8 << 20
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil || len(data) > maxBytes {
		return nil, errors.New("could not read redirect target map within 8 MiB")
	}
	var targetMap map[string]uuid.UUID
	if err := jsonv2.Unmarshal(data, &targetMap); err != nil || targetMap == nil {
		return nil, errors.New("redirect target map must be a JSON object of paths to article UUIDs")
	}
	normalized := make(map[string]uuid.UUID, len(targetMap))
	for raw, id := range targetMap {
		key, err := storage.NormalizeWordPressRedirectTarget(raw)
		if err != nil || id == uuid.Nil {
			return nil, errors.New("redirect target map contains an invalid local path or article UUID")
		}
		if _, ok := normalized[key]; ok {
			return nil, errors.New("redirect target map repeats a normalized destination")
		}
		normalized[key] = id
	}
	return normalized, nil
}
