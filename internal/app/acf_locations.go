package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/importer"
)

// The source registry distinguishes a missing type from a type using its
// default template. Share flag handling between inspection and compilation.
func acfTemplateFlags() []cli.Flag {
	return []cli.Flag{
		&cli.StringFlag{Name: "post-template", Usage: "Selected source template slug, or default for a type in ACF's template registry"},
		&cli.BoolFlag{Name: "no-post-templates", Usage: "The source ACF template registry has no entry for this non-page post type"},
	}
}

func acfLocationContext(c *cli.Command) (importer.ACFLocationContext, error) {
	screen := importer.ACFLocationContext{
		PostType:        c.String("post-type"),
		PostTemplate:    c.String("post-template"),
		NoPostTemplates: c.Bool("no-post-templates"),
	}
	if strings.TrimSpace(screen.PostType) == "" {
		return screen, errors.New("supply the source post type through --post-type")
	}
	if c.IsSet("post-template") && (strings.TrimSpace(screen.PostTemplate) == "" || screen.NoPostTemplates) {
		return screen, errors.New("supply a nonempty --post-template on its own or use --no-post-templates")
	}
	return screen, nil
}

// Location rules describe the source editor screen. This inspection works
// before a destination type exists and needs no database connection.
func acfLocationsCommand(output io.Writer) *cli.Command {
	return &cli.Command{
		Name:  "acf-locations",
		Usage: "Check which ACF field groups apply to a source WordPress editing screen",
		Flags: append([]cli.Flag{
			&cli.StringFlag{Name: "acf", Required: true, Usage: "Local ACF definitions JSON file"},
			&cli.StringFlag{Name: "post-type", Required: true, Usage: "Source WordPress post type"},
		}, acfTemplateFlags()...),
		Action: func(_ context.Context, c *cli.Command) error {
			if c.NArg() != 0 {
				return errors.New("supply the source file through --acf")
			}
			screen, err := acfLocationContext(c)
			if err != nil {
				return err
			}
			f, err := os.Open(c.String("acf"))
			if err != nil {
				return errors.New("could not open ACF Local JSON")
			}
			defer f.Close()
			report, err := importer.InspectACFLocations(f, screen)
			if err != nil {
				return err
			}
			return json.NewEncoder(output).Encode(report)
		},
	}
}
