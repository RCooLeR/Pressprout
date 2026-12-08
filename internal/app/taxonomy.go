package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func taxonomyCommand(output io.Writer) *cli.Command {
	siteFlag := func() cli.Flag {
		return &cli.StringFlag{Name: "site-id", Usage: "Site UUID", Required: true, Sources: cli.EnvVars("PRESSPROUT_SITE_ID")}
	}
	termFlag := func() cli.Flag {
		return &cli.StringFlag{Name: "term-id", Usage: "Logical term UUID", Required: true}
	}
	base := func() []cli.Flag {
		return []cli.Flag{
			siteFlag(),
			&cli.StringFlag{Name: "locale", Usage: "Term locale", Required: true},
		}
	}
	localizedTermFlags := func() []cli.Flag {
		return append(base(), termFlag())
	}
	return &cli.Command{Name: "taxonomy", Usage: "Manage localized category and tag terms and their historical slugs",
		Commands: []*cli.Command{
			fieldGroupsCommand(output, taxonomyTermFields),
			{Name: "term", Usage: "Register a term or update one localization", Flags: append(base(),
				&cli.StringFlag{Name: "term-id", Usage: "Existing logical term UUID"},
				&cli.StringFlag{Name: "kind", Usage: "category or tag", Required: true},
				&cli.StringFlag{Name: "label", Usage: "Localized display label", Required: true},
				&cli.StringFlag{Name: "slug", Usage: "Localized canonical slug", Required: true}),
				Action: func(ctx context.Context, c *cli.Command) error { return runTaxonomy(ctx, c, output) }},
			{Name: "list", Usage: "List one locale's terms", Flags: append(base(),
				&cli.StringFlag{Name: "kind", Usage: "Optional category or tag"},
				&cli.StringFlag{Name: "after", Usage: "Exclusive term UUID cursor"},
				&cli.IntFlag{Name: "limit", Value: 50, Usage: "Maximum terms, from 1 to 100"}),
				Action: func(ctx context.Context, c *cli.Command) error { return runTaxonomy(ctx, c, output) }},
			{Name: "translations", Usage: "List a term's localized labels and slugs", Flags: []cli.Flag{
				siteFlag(), termFlag(), &cli.StringFlag{Name: "after", Usage: "Exclusive canonical locale cursor"},
				&cli.IntFlag{Name: "limit", Value: 50, Usage: "Maximum translations, from 1 to 100"}},
				Action: func(ctx context.Context, c *cli.Command) error { return runTaxonomyTranslation(ctx, c, output) }},
			{Name: "translate", Usage: "Add a new locale to an existing term", Flags: append(localizedTermFlags(),
				&cli.StringFlag{Name: "label", Usage: "Localized display label", Required: true},
				&cli.StringFlag{Name: "slug", Usage: "Localized canonical slug", Required: true}),
				Action: func(ctx context.Context, c *cli.Command) error { return runTaxonomyTranslation(ctx, c, output) }},
			{Name: "aliases", Usage: "List a localized term's historical slugs", Flags: append(localizedTermFlags(),
				&cli.StringFlag{Name: "after", Usage: "Exclusive historical slug cursor"},
				&cli.IntFlag{Name: "limit", Value: 50, Usage: "Maximum aliases, from 1 to 100"}),
				Action: func(ctx context.Context, c *cli.Command) error { return runTaxonomyAlias(ctx, c, output) }},
			{Name: "release-alias", Usage: "Release a specific historical slug", Flags: append(localizedTermFlags(),
				&cli.StringFlag{Name: "slug", Usage: "Historical slug to release", Required: true}),
				Action: func(ctx context.Context, c *cli.Command) error { return runTaxonomyAlias(ctx, c, output) }},
		},
	}
}

func runTaxonomyTranslation(ctx context.Context, c *cli.Command, output io.Writer) error {
	if c.NArg() != 0 {
		return errors.New("supply taxonomy translation inputs through named flags")
	}
	siteID, err := scheduleUUID(c, "site-id")
	if err != nil {
		return err
	}
	termID, err := scheduleUUID(c, "term-id")
	if err != nil {
		return err
	}
	create := c.Name == "translate"
	locale, label, slug := c.String("locale"), c.String("label"), c.String("slug")
	after, limit := c.String("after"), c.Int("limit")
	if create {
		locale, err = storage.CanonicalLocale(locale)
		if err != nil || !storage.ValidTaxonomyLabel(label) {
			return storage.ErrInvalid
		}
		if _, err := storage.NormalizeTaxonomySlug(slug); err != nil {
			return err
		}
	} else {
		if limit < 1 || limit > 100 {
			return storage.ErrInvalid
		}
		if c.IsSet("after") {
			if canonical, err := storage.CanonicalLocale(after); err != nil || canonical != after {
				return storage.ErrInvalid
			}
		}
	}
	db, err := openContentStore(ctx, c)
	if err != nil {
		return err
	}
	defer db.Close()
	encoder := json.NewEncoder(output)
	if create {
		term, err := db.CreateTaxonomyTranslation(ctx, siteID, termID, locale, label, slug, "")
		if err != nil {
			return err
		}
		return encoder.Encode(term)
	}
	items, err := db.ListTaxonomyTranslations(ctx, siteID, termID, after, limit+1)
	if err != nil {
		return err
	}
	var next string
	if len(items) > limit {
		items = items[:limit]
		next = items[limit-1].Locale
	}
	if items == nil {
		items = []storage.TaxonomyTerm{}
	}
	return encoder.Encode(struct {
		Items []storage.TaxonomyTerm `json:"items"`
		Next  string                 `json:"next,omitempty"`
	}{items, next})
}

func runTaxonomyAlias(ctx context.Context, c *cli.Command, output io.Writer) error {
	if c.NArg() != 0 {
		return errors.New("supply taxonomy alias inputs through named flags")
	}
	siteID, err := scheduleUUID(c, "site-id")
	if err != nil {
		return err
	}
	termID, err := scheduleUUID(c, "term-id")
	if err != nil {
		return err
	}
	locale, err := storage.CanonicalLocale(c.String("locale"))
	if err != nil {
		return err
	}
	release := c.Name == "release-alias"
	after, slug, limit := c.String("after"), c.String("slug"), c.Int("limit")
	if release {
		if _, err := storage.NormalizeTaxonomySlug(slug); err != nil {
			return err
		}
	} else {
		if limit < 1 || limit > 100 {
			return storage.ErrInvalid
		}
		if c.IsSet("after") {
			if _, err := storage.NormalizeTaxonomySlug(after); err != nil {
				return err
			}
		}
	}
	db, err := openContentStore(ctx, c)
	if err != nil {
		return err
	}
	defer db.Close()
	if release {
		return db.ReleaseTaxonomyAlias(ctx, siteID, termID, locale, slug)
	}
	items, err := db.ListTaxonomyAliases(ctx, siteID, termID, locale, after, limit+1)
	if err != nil {
		return err
	}
	var next string
	if len(items) > limit {
		items = items[:limit]
		next = items[limit-1]
	}
	if items == nil {
		items = []string{}
	}
	return json.NewEncoder(output).Encode(struct {
		Items []string `json:"items"`
		Next  string   `json:"next,omitempty"`
	}{items, next})
}

func runTaxonomy(ctx context.Context, c *cli.Command, output io.Writer) error {
	siteID, err := scheduleUUID(c, "site-id")
	if err != nil {
		return err
	}
	db, err := openContentStore(ctx, c)
	if err != nil {
		return err
	}
	defer db.Close()
	encoder := json.NewEncoder(output)
	if c.Name == "term" {
		var termID uuid.UUID
		if c.String("term-id") != "" {
			termID, err = scheduleUUID(c, "term-id")
			if err != nil {
				return err
			}
		}
		term, err := db.RegisterTaxonomyTerm(ctx, storage.TaxonomyTermInput{SiteID: siteID, TermID: termID, Kind: c.String("kind"),
			Locale: c.String("locale"), Label: c.String("label"), Slug: c.String("slug")})
		if err != nil {
			return err
		}
		return encoder.Encode(term)
	}
	var after uuid.UUID
	if c.String("after") != "" {
		after, err = scheduleUUID(c, "after")
		if err != nil {
			return err
		}
	}
	limit := c.Int("limit")
	if limit < 1 || limit > 100 {
		return storage.ErrInvalid
	}
	items, err := db.ListTaxonomyTerms(ctx, siteID, c.String("locale"), c.String("kind"), after, limit)
	if err != nil {
		return err
	}
	return encoder.Encode(items)
}
