package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"

	"github.com/urfave/cli/v3"
	"github.com/RCooLeR/Pressprout/internal/importer"
)

// term-map prepares the vocabulary separately from article publication. A
// dry run can be reviewed on a live destination without registering any terms.
func wordpressTermMapCommand(output io.Writer) *cli.Command {
	return &cli.Command{Name: "term-map", Usage: "Reconcile WXR term assignments with one destination vocabulary", DisableSliceFlagSeparator: true, Flags: []cli.Flag{
		&cli.StringFlag{Name: "wxr", Required: true, Usage: "WordPress WXR 1.2 file"},
		wordPressMappingFlag(true),
		&cli.StringFlag{Name: "site-id", Required: true, Usage: "Destination site UUID"},
		&cli.StringFlag{Name: "locale", Required: true, Usage: "Destination locale to prepare"},
		&cli.StringFlag{Name: "menu", Usage: "Also prepare terms linked from this classic WordPress menu slug"},
		&cli.Int64Flag{Name: "navigation-id", Usage: "Also prepare terms linked from this wp_navigation post ID"},
		&cli.BoolFlag{Name: "create-missing", Usage: "Register missing localized terms after reconciliation"},
		&cli.BoolFlag{Name: "flatten-categories", Usage: "Accept direct term assignments for child categories and categories of unknown ancestry"},
		&cli.StringFlag{Name: "emit", Value: "report", Usage: "Output report or completed mapping"},
	}, Action: func(ctx context.Context, c *cli.Command) error {
		mode := c.String("emit")
		if c.NArg() != 0 || (mode != "report" && mode != "mapping") {
			return errors.New("term-map accepts flags and emits report or mapping")
		}
		if c.IsSet("menu") && (c.String("menu") == "" || c.IsSet("navigation-id")) ||
			c.IsSet("navigation-id") && c.Int64("navigation-id") < 1 {
			return errors.New("select one nonempty --menu or positive --navigation-id to include menu terms")
		}
		site, err := scheduleUUID(c, "site-id")
		if err != nil {
			return err
		}
		wx, err := os.Open(c.String("wxr"))
		if err != nil {
			return err
		}
		defer wx.Close()
		base, err := readWordPressMappings(c.StringSlice("mapping"))
		if err != nil {
			return err
		}
		store, err := openContentStore(ctx, c)
		if err != nil {
			return err
		}
		defer store.Close()
		bound, report, err := importer.BindWordPressTermsWithOptions(ctx, store, wx, base, site, c.String("locale"), importer.TermBindingOptions{
			CreateMissing: c.Bool("create-missing"), FlattenCategories: c.Bool("flatten-categories"),
			MenuSlug: c.String("menu"), NavigationID: c.Int64("navigation-id"),
		})
		if mode == "report" {
			if err != nil && !errors.Is(err, importer.ErrUnreconciled) {
				return err
			}
			return errors.Join(err, json.NewEncoder(output).Encode(report))
		}
		// Keep stdout a usable import artifact. A partial binding could clear
		// or misclassify editorial assignments on the next import.
		if err != nil {
			return err
		}
		if !report.Ready {
			return errors.New("use --emit report to review incomplete term bindings")
		}
		return json.NewEncoder(output).Encode(bound)
	}}
}
