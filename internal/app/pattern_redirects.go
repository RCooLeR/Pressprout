package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/urfave/cli/v3"

	"pressprout/internal/storage"
)

func patternRedirectsFlag() cli.Flag {
	return &cli.BoolFlag{Name: "pattern-redirects", Usage: "Apply managed pattern redirects after exact public routes",
		Sources: cli.EnvVars("PRESSPROUT_PATTERN_REDIRECTS")}
}

func patternRedirectCommand(output io.Writer) *cli.Command {
	source := func() cli.Flag {
		return &cli.StringFlag{Name: "source", Required: true, Usage: "Localized same-host path prefix ending in /* (for example /en/old/*)"}
	}
	expected := func() cli.Flag {
		return &cli.Int64Flag{Name: "expected-version", Required: true, Usage: "Current rule version, zero for a new rule"}
	}
	command := &cli.Command{Name: "pattern-redirects", Usage: "Manage terminal wildcard redirects for one publication host", Commands: []*cli.Command{
		{Name: "set", Usage: "Create or replace a pattern redirect", Flags: []cli.Flag{source(), expected(),
			&cli.StringFlag{Name: "target", Required: true, Usage: "Localized same-host destination prefix ending in /*"},
			&cli.IntFlag{Name: "status", Value: http.StatusMovedPermanently, Usage: "Redirect status (301, 302, 307 or 308)"}}},
		{Name: "remove", Usage: "Remove a pattern redirect", Flags: []cli.Flag{source(), expected()}},
		{Name: "list", Usage: "List pattern redirects in source order", Flags: []cli.Flag{
			&cli.StringFlag{Name: "after", Usage: "List rules strictly after this returned source"},
			&cli.IntFlag{Name: "limit", Value: 25, Usage: "Maximum number of rules (1 to 100)"},
		}},
	}}
	for _, sub := range command.Commands {
		sub.Flags = append(sub.Flags, installedSiteFlag(), publicationHostFlag())
		sub.Action = func(ctx context.Context, c *cli.Command) error {
			return runPatternRedirectCommand(ctx, c, output)
		}
	}
	return command
}

func runPatternRedirectCommand(ctx context.Context, c *cli.Command, output io.Writer) error {
	if c.NArg() != 0 {
		return errors.New("pattern redirects accept named flags")
	}
	store, err := openContentStore(ctx, c)
	if err != nil {
		return err
	}
	defer store.Close()
	site, host, err := publicationIdentity(ctx, c, store)
	if err != nil {
		return err
	}
	var result any
	switch c.Name {
	case "set":
		rule := storage.PatternRedirect{Source: c.String("source"), Target: c.String("target"), Status: c.Int("status")}
		result, err = store.SetPatternRedirect(ctx, site, host, c.Int64("expected-version"), rule)
	case "remove":
		err = store.RemovePatternRedirect(ctx, site, host, c.String("source"), c.Int64("expected-version"))
		result = struct {
			Source  string `json:"source"`
			Removed bool   `json:"removed"`
		}{Source: c.String("source"), Removed: true}
	case "list":
		limit, after := c.Int("limit"), c.String("after")
		if limit < 1 || limit > 100 || (c.IsSet("after") && after == "") {
			return storage.ErrInvalid
		}
		if after != "" {
			after, err = storage.NormalizePatternRedirectSource(after)
			if err != nil {
				return err
			}
		}
		items, listErr := store.ListPatternRedirects(ctx, site, host, after, limit+1)
		if listErr != nil {
			return listErr
		}
		next := ""
		if len(items) > limit {
			items = items[:limit]
			next = items[limit-1].Source
		}
		if items == nil {
			items = []storage.PatternRedirect{}
		}
		result = struct {
			Items []storage.PatternRedirect `json:"items"`
			Next  string                    `json:"next,omitempty"`
		}{Items: items, Next: next}
	}
	if errors.Is(err, storage.ErrConflict) {
		return fmt.Errorf("%w: reload the rule with seo pattern-redirects list", err)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(result)
}
