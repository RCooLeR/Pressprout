package app

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
	"github.com/urfave/cli/v3"
)

func schemaExportCommand(output io.Writer) *cli.Command {
	return &cli.Command{
		Name: "export", Usage: "Export the active schema of one content type as portable JSON",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "site-id", Required: true, Usage: "Source site UUID"},
			&cli.StringFlag{Name: "type-id", Required: true, Usage: "Source content type UUID"},
			&cli.StringFlag{Name: "output", Usage: "New file to create (default: stdout)"},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			siteID, err := scheduleUUID(c, "site-id")
			if err != nil {
				return err
			}
			typeID, err := scheduleUUID(c, "type-id")
			if err != nil {
				return err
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
			encoded, err := storage.NewSchemaEnvelope(status).Encode()
			if err != nil {
				return err
			}
			if path := c.String("output"); path != "" {
				return saveTransferFile(path, encoded)
			}
			_, err = output.Write(encoded)
			return err
		},
	}
}

// Exclusive creation protects a previous export even when two releases export
// to the same path. Write the exact bytes that passed the transfer limit.
func saveTransferFile(path string, encoded []byte) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("create export: %w", err)
	}
	_, writeErr := file.Write(encoded)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return errors.Join(fmt.Errorf("write export: %w", err), os.Remove(path))
	}
	return nil
}

func schemaImportCommand(output io.Writer) *cli.Command {
	return &cli.Command{
		Name: "import", Usage: "Preview or apply one exported content type on the destination site",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "file", Required: true, Usage: "Pressprout schema export"},
			&cli.StringFlag{Name: "site-id", Required: true, Usage: "Destination site UUID"},
			&cli.StringFlag{Name: "target-type-id", Usage: "Destination type UUID (default: exported type UUID)"},
			&cli.BoolFlag{Name: "preview", Usage: "Report the planned action and conflicts without writing"},
			&cli.Int64Flag{Name: "expected-version", Usage: "Destination version to apply against (0 to create)"},
			&cli.BoolFlag{Name: "preserve-extra-fields", Usage: "Carry forward extra optional, retired, or required-to-publish fields from the destination active schema instead of rejecting them as removed"},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			preview := c.Bool("preview")
			expected := c.Int64("expected-version")
			if preview && c.IsSet("expected-version") {
				return errors.New("--expected-version is only used when applying a schema")
			}
			if !preview && (!c.IsSet("expected-version") || expected < 0) {
				return errors.New("apply requires a nonnegative --expected-version (0 to create)")
			}
			siteID, err := scheduleUUID(c, "site-id")
			if err != nil {
				return err
			}
			var typeID uuid.UUID
			if c.IsSet("target-type-id") {
				typeID, err = scheduleUUID(c, "target-type-id")
				if err != nil {
					return err
				}
			}
			file, err := os.Open(c.String("file"))
			if err != nil {
				return err
			}
			defer file.Close()
			envelope, err := readSchemaEnvelope(file)
			if err != nil {
				return err
			}
			def, err := envelope.Destination(siteID, typeID)
			if err != nil {
				return err
			}
			store, err := openCommandStore(ctx, c)
			if err != nil {
				return err
			}
			defer store.Close()
			var preserved []storage.SchemaWarning
			if c.Bool("preserve-extra-fields") {
				current, statusErr := store.TypeSchemaStatus(ctx, def.SiteID, def.TypeID)
				if statusErr == nil {
					def, preserved = storage.MergeExtraFields(current.Definition, def)
				} else if !errors.Is(statusErr, storage.ErrNotFound) {
					return statusErr
				}
			}
			var plan storage.SchemaImportPlan
			if preview {
				plan, err = store.PlanSchemaImport(ctx, def)
			} else {
				plan, err = store.ApplySchemaImport(ctx, def, expected)
			}
			if len(preserved) > 0 {
				plan.Warnings = append(preserved, plan.Warnings...)
			}
			return writeSchemaImportReceipt(output, plan, err)
		},
	}
}

func readSchemaEnvelope(input io.Reader) (storage.SchemaEnvelope, error) {
	var envelope storage.SchemaEnvelope
	raw, err := io.ReadAll(io.LimitReader(input, storage.MaxSchemaTransferBytes+1))
	if err != nil {
		return envelope, err
	}
	if len(raw) > storage.MaxSchemaTransferBytes {
		return envelope, fmt.Errorf("schema file exceeds %d bytes", storage.MaxSchemaTransferBytes)
	}
	// Use the same strict JSON contract as the desk, including duplicate keys,
	// Unicode and trailing bytes. A file must mean the same thing at both entry points.
	var value *storage.SchemaEnvelope
	if err := jsonv2.Unmarshal(raw, &value, jsonv2.RejectUnknownMembers(true)); err != nil {
		return envelope, fmt.Errorf("read schema export: %w", err)
	}
	if value == nil {
		return envelope, errors.New("schema export must contain one JSON object")
	}
	return *value, nil
}

// CLI receipts omit the full field definition so release scripts can inspect
// even a large import. A rejected apply still writes its actionable JSON report.
type schemaImportReceipt struct {
	Action         string                   `json:"action"`
	TypeID         uuid.UUID                `json:"type_id"`
	CurrentVersion int64                    `json:"current_version"`
	ActiveVersion  int64                    `json:"active_version,omitempty"`
	Conflicts      []storage.SchemaConflict `json:"conflicts,omitempty"`
	Warnings       []storage.SchemaWarning  `json:"warnings,omitempty"`
}

func writeSchemaImportReceipt(output io.Writer, plan storage.SchemaImportPlan, err error) error {
	receipt := schemaImportReceipt{
		Action: plan.Action, TypeID: plan.TypeID, CurrentVersion: plan.CurrentVersion, Conflicts: plan.Conflicts, Warnings: plan.Warnings,
	}
	switch {
	case errors.Is(err, storage.ErrSchemaVersionMismatch):
		receipt.Action = "stale"
	case errors.Is(err, storage.ErrConflict):
		receipt.Action = "conflict"
	case err != nil:
		return err
	case plan.Schema != nil:
		receipt.ActiveVersion = plan.Schema.Version
	}
	return errors.Join(err, json.NewEncoder(output).Encode(receipt))
}
