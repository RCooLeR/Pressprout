package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"

	"github.com/urfave/cli/v3"
	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// acf-schema is offline. The default receipt contains aggregate counts only;
// issue locations use source ordinals, and named definitions require an
// explicit export.
func acfSchemaCommand(output io.Writer) *cli.Command {
	return &cli.Command{Name: "acf-schema", Usage: "Compile supported ACF layouts and review field coverage", Flags: append([]cli.Flag{
		&cli.StringFlag{Name: "acf", Required: true}, &cli.StringFlag{Name: "site-id", Required: true},
		&cli.StringFlag{Name: "type-id", Required: true, Usage: "Stable destination content type UUID"},
		&cli.StringFlag{Name: "namespace", Value: "imported"}, &cli.StringFlag{Name: "key", Value: "resource"},
		&cli.StringFlag{Name: "label", Value: "Resource"}, &cli.StringFlag{Name: "emit", Value: "report", Usage: "report, issues, definition, or mapping"},
		&cli.StringFlag{Name: "source-key", Value: "wordpress"}, &cli.StringFlag{Name: "post-type", Value: "post"},
		&cli.StringFlag{Name: "locale", Value: "en"},
		&cli.BoolFlag{Name: "match-location", Usage: "Select field groups for the source post type and apply that screen to the WXR mapping"},
		&cli.BoolFlag{Name: "map-attachments", Usage: "Compile ACF images, files and ordered image galleries as references to explicitly mapped media versions"},
		&cli.BoolFlag{Name: "map-post-objects", Usage: "Compile ACF Post Object and Relationship fields as references to mapped articles"},
		&cli.StringSliceFlag{Name: "post-object-type", Usage: "Also map this custom ACF selector kind using exact value mappings; repeat for more kinds"},
	}, acfTemplateFlags()...), Action: func(_ context.Context, c *cli.Command) error {
		site, err := scheduleUUID(c, "site-id")
		if err != nil {
			return err
		}
		typ, err := scheduleUUID(c, "type-id")
		if err != nil {
			return err
		}
		opts := importer.ACFCompileOptions{
			MapAttachments:  c.Bool("map-attachments"),
			MapPostObjects:  c.Bool("map-post-objects"),
			PostObjectTypes: c.StringSlice("post-object-type"),
		}
		// --post-type predates screen selection and also names the source in
		// unscoped mappings. A template selector opts into location matching.
		if c.Bool("match-location") || c.IsSet("post-template") || c.Bool("no-post-templates") {
			screen, err := acfLocationContext(c)
			if err != nil {
				return err
			}
			opts.Screen = &screen
		}
		f, err := os.Open(c.String("acf"))
		if err != nil {
			return err
		}
		defer f.Close()
		out, err := importer.CompileACFWithOptions(f, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: c.String("namespace"), Key: c.String("key"), Label: c.String("label")}, opts)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(output)
		enc.SetIndent("", "  ")
		switch c.String("emit") {
		case "report":
			return enc.Encode(out.Review)
		case "issues":
			if out.Issues == nil {
				return enc.Encode([]importer.ACFSchemaIssue{})
			}
			return enc.Encode(out.Issues)
		case "definition":
			return enc.Encode(out.Definition)
		case "mapping":
			m := importer.Mapping{SourceKey: c.String("source-key"), Types: map[string]importer.TypeMapping{
				c.String("post-type"): {TypeID: typ, Locale: c.String("locale"), Fields: out.Fields, ACFScreen: opts.Screen},
			}}
			raw, err := json.Marshal(m)
			if err != nil {
				return err
			}
			// Validate the generated artifact with the reader used by the actual
			// WXR import command, including destination locale and source type.
			if _, err = importer.ReadMapping(bytes.NewReader(raw)); err != nil {
				return err
			}
			return enc.Encode(m)
		default:
			return errors.New("emit must be report, issues, definition, or mapping")
		}
	}}
}
