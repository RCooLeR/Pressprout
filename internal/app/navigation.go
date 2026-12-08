package app

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func navigationCommand(output io.Writer) *cli.Command {
	scope := func() []cli.Flag {
		return []cli.Flag{
			&cli.StringFlag{Name: "site-id", Required: true, Usage: "Site UUID", Sources: cli.EnvVars("PRESSPROUT_SITE_ID")},
			&cli.StringFlag{Name: "locale", Required: true, Usage: "Menu locale"},
		}
	}
	menu := func() []cli.Flag {
		return append(scope(), &cli.StringFlag{Name: "key", Required: true, Usage: "Stable menu key"})
	}
	action := func(ctx context.Context, c *cli.Command) error { return runNavigation(ctx, c, output) }
	return &cli.Command{Name: "navigation", Usage: "List, inspect or replace localized navigation menus", Commands: []*cli.Command{
		{Name: "list", Usage: "List menu keys and versions", Flags: append(scope(),
			&cli.StringFlag{Name: "after", Usage: "Exclusive menu key cursor"},
			&cli.IntFlag{Name: "limit", Value: 20, Usage: "Maximum menus, from 1 to 100"}),
			Action: action},
		{Name: "show", Usage: "Print the menu and current version", Flags: menu(), Action: action},
		{Name: "save", Usage: "Replace the menu and its entries", Flags: append(menu(),
			&cli.StringFlag{Name: "actor-id", Required: true, Usage: "Operator UUID for the audit record"},
			&cli.Int64Flag{Name: "expected-version", Required: true, Usage: "Current menu version, zero to create"},
			&cli.StringFlag{Name: "file", Required: true, Usage: "JSON object containing the complete entries array"}),
			Action: action},
	}}
}

func runNavigation(ctx context.Context, c *cli.Command, output io.Writer) error {
	if c.NArg() != 0 {
		return errors.New("supply navigation inputs through named flags")
	}
	site, err := scheduleUUID(c, "site-id")
	if err != nil {
		return err
	}
	locale, err := storage.CanonicalLocale(c.String("locale"))
	if err != nil {
		return errors.New("locale must be a valid BCP 47 language tag")
	}
	if c.Name == "list" {
		after, limit := c.String("after"), c.Int("limit")
		if c.IsSet("after") && !content.ValidNavigationKey(after) {
			return errors.New("after must be a lowercase menu key of up to 48 characters")
		}
		if limit < 1 || limit > 100 {
			return errors.New("limit must be between 1 and 100")
		}
		return listNavigation(ctx, c, output, site, locale, after, limit)
	}
	key := c.String("key")
	if !content.ValidNavigationKey(key) {
		return errors.New("key must be a lowercase menu key of up to 48 characters")
	}
	save := c.Name == "save"
	var actor uuid.UUID
	var entries []storage.NavigationEntry
	expected := c.Int64("expected-version")
	if save {
		actor, err = scheduleUUID(c, "actor-id")
		if err != nil {
			return err
		}
		if expected < 0 {
			return errors.New("expected-version must be nonnegative")
		}
		entries, err = readNavigationEntries(c.String("file"))
		if err != nil {
			return err
		}
	}
	store, err := openContentStore(ctx, c)
	if err != nil {
		return err
	}
	defer store.Close()
	var menu storage.NavigationMenu
	if save {
		menu, err = store.SaveNavigationMenu(ctx, site, actor, locale, key, expected, entries)
		if errors.Is(err, storage.ErrConflict) {
			return fmt.Errorf("%w: reload the menu with navigation show", err)
		}
	} else {
		menu, err = store.NavigationMenu(ctx, site, locale, key)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(menu)
}

func listNavigation(ctx context.Context, c *cli.Command, output io.Writer, site uuid.UUID, locale, after string, limit int) error {
	store, err := openContentStore(ctx, c)
	if err != nil {
		return err
	}
	defer store.Close()
	items, err := store.ListNavigationMenus(ctx, site, locale, after, limit+1)
	if err != nil {
		return err
	}
	var next string
	if len(items) > limit {
		items = items[:limit]
		next = items[limit-1].Key
	}
	return json.NewEncoder(output).Encode(struct {
		Items []storage.NavigationMenuSummary `json:"items"`
		Next  string                          `json:"next,omitempty"`
	}{Items: items, Next: next})
}

func readNavigationEntries(name string) ([]storage.NavigationEntry, error) {
	const maxDocumentBytes = 2 << 20
	file, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maxDocumentBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxDocumentBytes {
		return nil, errors.New("navigation definition exceeds 2 MiB")
	}
	var doc struct {
		Entries []storage.NavigationEntry `json:"entries"`
	}
	if err := jsonv2.Unmarshal(raw, &doc, jsonv2.RejectUnknownMembers(true)); err != nil || doc.Entries == nil {
		return nil, errors.New("navigation definition must be a JSON object containing an entries array")
	}
	return doc.Entries, nil
}
