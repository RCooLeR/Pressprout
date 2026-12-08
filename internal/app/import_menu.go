package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func wordpressMenusCommand(output io.Writer) *cli.Command {
	return &cli.Command{
		Name: "menus", Usage: "List classic menu slugs and published block menu IDs in a WXR export",
		Flags: []cli.Flag{&cli.StringFlag{Name: "wxr", Required: true, Usage: "Local WordPress WXR 1.2 file"}},
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.NArg() != 0 {
				return errors.New("supply the WordPress export through --wxr")
			}
			file, err := os.Open(c.String("wxr"))
			if err != nil {
				return fmt.Errorf("open WXR: %w", err)
			}
			defer file.Close()
			menus, err := importer.ListWordPressMenus(ctx, file)
			if err != nil {
				return err
			}
			return json.NewEncoder(output).Encode(menus)
		},
	}
}

func wordpressMenuCommand(output io.Writer) *cli.Command {
	return &cli.Command{
		Name: "menu", Usage: "Compile a WordPress menu into an editable navigation definition", DisableSliceFlagSeparator: true,
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "wxr", Required: true, Usage: "Local WordPress WXR 1.2 file"},
			&cli.StringFlag{Name: "menu", Usage: "Classic menu term slug"},
			&cli.Int64Flag{Name: "navigation-id", Usage: "Block menu's wp_navigation post ID"},
			wordPressMappingFlag(true),
			&cli.StringFlag{Name: "site-id", Required: true, Usage: "Destination site UUID used by the article import"},
			&cli.StringFlag{Name: "locale", Required: true, Usage: "Destination menu locale"},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			return compileWordPressMenu(ctx, c, output)
		},
	}
}

func compileWordPressMenu(ctx context.Context, c *cli.Command, output io.Writer) error {
	if c.NArg() != 0 {
		return errors.New("supply WordPress menu inputs through named flags")
	}
	site, err := scheduleUUID(c, "site-id")
	if err != nil {
		return err
	}
	locale, err := storage.CanonicalLocale(c.String("locale"))
	if err != nil {
		return errors.New("locale must be a valid BCP 47 language tag")
	}
	menu := c.String("menu")
	blockMenu := c.IsSet("navigation-id")
	if c.IsSet("menu") == blockMenu {
		return errors.New("select exactly one of --menu or --navigation-id")
	}
	if !blockMenu && (menu == "" || strings.TrimSpace(menu) != menu) {
		return errors.New("menu must be a nonempty WordPress term slug")
	}
	sourceID := c.Int64("navigation-id")
	if blockMenu && sourceID < 1 {
		return errors.New("navigation-id must be a positive WordPress post ID")
	}
	wxr, err := os.Open(c.String("wxr"))
	if err != nil {
		return fmt.Errorf("open WXR: %w", err)
	}
	defer wxr.Close()
	mapping, err := readWordPressMappings(c.StringSlice("mapping"))
	if err != nil {
		return err
	}
	var entries []storage.NavigationEntry
	if blockMenu {
		entries, err = importer.CompileWordPressBlockMenu(ctx, wxr, mapping, site, locale, sourceID)
	} else {
		entries, err = importer.CompileWordPressMenu(ctx, wxr, mapping, site, locale, menu)
	}
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(struct {
		Entries []storage.NavigationEntry `json:"entries"`
	}{Entries: entries})
}
