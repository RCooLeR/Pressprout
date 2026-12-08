package app

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func seoCommand(output io.Writer) *cli.Command {
	siteFlag := func() cli.Flag { return &cli.StringFlag{Name: "site-id", Required: true, Usage: "Site UUID"} }
	return &cli.Command{Name: "seo", Usage: "Manage SEO defaults and report search performance", Commands: []*cli.Command{
		searchConsoleCommand(output, http.DefaultTransport),
		patternRedirectCommand(output),
		{Name: "show", Usage: "Print current SEO defaults and their version", Flags: []cli.Flag{siteFlag()},
			Action: func(ctx context.Context, c *cli.Command) error { return runSiteSEO(ctx, c, output) }},
		{Name: "set", Usage: "Replace the site's SEO defaults", Flags: []cli.Flag{
			siteFlag(),
			&cli.Int64Flag{Name: "expected-version", Required: true, Usage: "Current SEO settings version, zero for unset defaults"},
			&cli.StringFlag{Name: "file", Required: true, Usage: "Complete SEO settings JSON object"},
		}, Action: func(ctx context.Context, c *cli.Command) error { return runSiteSEO(ctx, c, output) }},
	}}
}

func runSiteSEO(ctx context.Context, c *cli.Command, output io.Writer) error {
	if c.NArg() != 0 {
		return errors.New("supply SEO settings through named flags")
	}
	site, err := uuid.Parse(c.String("site-id"))
	if err != nil || site == uuid.Nil {
		return errors.New("site-id must be a nonzero UUID")
	}
	var settings content.SiteSEO
	if c.Name == "set" {
		settings, err = readSiteSEO(c.String("file"))
		if err != nil {
			return err
		}
	}
	store, err := openContentStore(ctx, c)
	if err != nil {
		return err
	}
	defer store.Close()
	var current storage.SiteSEOSettings
	if c.Name == "set" {
		current, err = store.SetSiteSEOSettings(ctx, site, c.Int64("expected-version"), settings)
		if errors.Is(err, storage.ErrConflict) {
			return fmt.Errorf("%w: reload the site SEO settings with seo show", err)
		}
	} else {
		current, err = store.SiteSEOSettings(ctx, site)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(current)
}

func readSiteSEO(path string) (content.SiteSEO, error) {
	const limit = 16 << 10
	file, err := os.Open(path)
	if err != nil {
		return content.SiteSEO{}, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || len(raw) > limit {
		return content.SiteSEO{}, errors.New("SEO settings must fit within 16 KiB")
	}
	var settings *content.SiteSEO
	if err := jsonv2.Unmarshal(raw, &settings, jsonv2.RejectUnknownMembers(true)); err != nil || settings == nil {
		return content.SiteSEO{}, errors.New("SEO settings must contain one JSON object with recognized fields")
	}
	if err := settings.Validate(); err != nil {
		return content.SiteSEO{}, err
	}
	return *settings, nil
}
