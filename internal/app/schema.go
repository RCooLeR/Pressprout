package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func readTypeDefinition(path string) (storage.TypeDefinition, error) {
	var definition storage.TypeDefinition
	file, err := os.Open(path)
	if err != nil {
		return definition, err
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&definition); err != nil {
		return definition, fmt.Errorf("read content type definition: %w", err)
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return definition, errors.New("type definition must contain one JSON object")
	}
	return definition, nil
}

func schemaCommand(output io.Writer) *cli.Command {
	return &cli.Command{
		Name: "schema", Usage: "Inspect, update or transfer a content type",
		Commands: []*cli.Command{schemaExportCommand(output), schemaImportCommand(output), {
			Name: "show", Usage: "Print the active definition, version and any update in progress as JSON",
			Flags: []cli.Flag{
				&cli.StringFlag{Name: "site-id", Required: true, Usage: "Site UUID"},
				&cli.StringFlag{Name: "type-id", Required: true, Usage: "Content type UUID"},
			},
			Action: func(ctx context.Context, c *cli.Command) error {
				siteID, err := uuid.Parse(c.String("site-id"))
				if err != nil || siteID == uuid.Nil {
					return errors.New("site-id must be a nonzero UUID")
				}
				typeID, err := uuid.Parse(c.String("type-id"))
				if err != nil || typeID == uuid.Nil {
					return errors.New("type-id must be a nonzero UUID")
				}
				store, err := openCommandStore(ctx, c)
				if err != nil {
					return err
				}
				defer store.Close()
				status, err := store.TypeSchemaStatus(ctx, siteID, typeID)
				if err != nil {
					return err
				}
				enc := json.NewEncoder(output)
				enc.SetIndent("", "  ")
				return enc.Encode(status)
			},
		}, {
			Name: "update", Usage: "Apply or resume a compatible content type update",
			Flags: []cli.Flag{
				&cli.StringFlag{Name: "type-file", Required: true, Usage: "Complete target type definition in JSON"},
				&cli.Int64Flag{Name: "expected-version", Required: true, Usage: "Active schema version before this change"},
				&cli.BoolFlag{Name: "preserve-extra-fields", Usage: "Carry forward extra optional, retired, or required-to-publish fields from the active schema instead of rejecting them as removed"},
			},
			Action: func(ctx context.Context, c *cli.Command) error {
				expected := c.Int64("expected-version")
				if expected < 1 {
					return errors.New("expected-version must be positive")
				}
				definition, err := readTypeDefinition(c.String("type-file"))
				if err != nil {
					return err
				}
				store, err := openCommandStore(ctx, c)
				if err != nil {
					return err
				}
				defer store.Close()
				current, currentErr := store.TypeSchemaStatus(ctx, definition.SiteID, definition.TypeID)
				var warnings []storage.SchemaWarning
				if c.Bool("preserve-extra-fields") {
					if currentErr != nil {
						return currentErr
					}
					var preserved []storage.SchemaWarning
					definition, preserved = storage.MergeExtraFields(current.Definition, definition)
					warnings = append(warnings, preserved...)
				}
				version, err := store.UpdateTypeSchema(ctx, definition, expected)
				if err != nil {
					return err
				}
				if currentErr == nil && version > current.Version {
					renameWarnings, warnErr := store.SchemaRenameWarnings(ctx, definition.SiteID, definition.TypeID, current.Definition.Fields, definition.Fields, version-1)
					if warnErr != nil {
						return warnErr
					}
					warnings = append(warnings, renameWarnings...)
				}
				if _, err := fmt.Fprintf(output, "Active type schema version %d.\n", version); err != nil {
					return err
				}
				for _, warning := range warnings {
					if _, err := fmt.Fprintf(output, "Warning [%s]: %s\n", warning.Code, warning.Message); err != nil {
						return err
					}
				}
				return nil
			},
		}},
	}
}

func openCommandStore(ctx context.Context, c *cli.Command) (*storage.Store, error) {
	engine, dsn, err := databaseConfig(c)
	if err != nil {
		return nil, err
	}
	var opts []storage.Option
	if maxOpen, maxIdle := c.Int("db-max-open-conns"), c.Int("db-max-idle-conns"); maxOpen > 0 || maxIdle > 0 {
		opts = append(opts, storage.WithPoolLimits(maxOpen, maxIdle))
	}
	store, err := storage.Open(ctx, engine, dsn, opts...)
	if err != nil {
		return nil, err
	}
	if err = useMailSearchKey(c, store); err != nil {
		_ = store.Close()
		return nil, err
	}
	if err = usePostmarkEventKey(c, store); err != nil {
		_ = store.Close()
		return nil, err
	}
	return store, nil
}
