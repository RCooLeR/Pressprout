package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

func TestSchemaTransferIncludesGroups(t *testing.T) {
	def := storage.TypeDefinition{SiteID: uuid.New(), TypeID: uuid.New(), Namespace: "test", Key: "article", Label: "Article"}
	for range 950 {
		def.Fields = append(def.Fields, storage.FieldDefinition{ID: uuid.New(), Key: "f" + uuid.NewString(), Kind: "text", Instructions: strings.Repeat("x", storage.MaxFieldInstructionRunes)})
	}
	for range storage.MaxFieldGroups {
		def.Groups = append(def.Groups, storage.FieldGroup{Key: "g" + uuid.NewString(), Description: strings.Repeat("例", 1000)})
	}
	encoded, err := storage.NewSchemaEnvelope(storage.TypeSchemaStatus{Version: 1, Definition: def}).Encode()
	if err != nil || len(encoded) <= storage.MaxJSONBytes+4096 {
		t.Fatalf("expected an envelope above the former cap, got %d bytes: %v", len(encoded), err)
	}
	path := filepath.Join(t.TempDir(), "schema.json")
	if err := saveTransferFile(path, encoded); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	export, err := readSchemaEnvelope(file)
	if err != nil {
		t.Fatal(err)
	}
	got, err := export.Destination(uuid.New(), uuid.New())
	if err != nil || !slices.Equal(got.Fields, def.Fields) || !slices.Equal(got.Groups, def.Groups) {
		t.Fatalf("large definition did not round-trip: %v", err)
	}
}

func TestSchemaImportFileLimits(t *testing.T) {
	for _, input := range []string{
		`{"unexpected":true}`, `{} {}`, `{}!`, `null`, `{"format":"a","format":"b"}`,
		"{\"format\":\"\xff\"}", strings.Repeat(" ", storage.MaxSchemaTransferBytes+1),
	} {
		if _, err := readSchemaEnvelope(strings.NewReader(input)); err == nil {
			t.Fatal("accepted malformed or oversized import")
		}
	}
}

// checkDeskSchemaTransfer passes the actual bytes downloaded in each client to
// the other. The two sites share a database, so the destination type needs its
// own ID while every field must retain the ID used by its source.
func checkDeskSchemaTransfer(t *testing.T, site uuid.UUID, engine, dsnFile string, desk func(method, path string, body any, version string, want int) []byte) {
	t.Helper()
	sourceType, targetSite, targetType := uuid.New(), uuid.New(), uuid.New()
	control := storage.FieldDefinition{ID: uuid.New(), Key: "urgent", Kind: "boolean"}
	rules, err := storage.NewConditionalDefaults([]storage.ConditionalDefault{{
		When:  [][]storage.FieldPredicate{{{Controller: control.ID, Operator: storage.FieldEqual, Value: "1"}}},
		Value: `"Bulletin"`,
	}})
	if err != nil {
		t.Fatal(err)
	}
	def := storage.TypeDefinition{TypeID: sourceType, Namespace: "transfer", Key: "report", Label: "Report",
		Fields: []storage.FieldDefinition{{ID: uuid.New(), Kind: "text", Key: "caption", EditorDefault: `"Édition"`, ConditionalDefaults: rules}, control}}
	desk("POST", "/api/v1/types", def, "", 201)
	download := desk("GET", "/api/v1/types/"+sourceType.String()+"/export", nil, "", 200)
	dir := t.TempDir()
	in, out := filepath.Join(dir, "from-desk.json"), filepath.Join(dir, "from-cli.json")
	if err := os.WriteFile(in, download, 0600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) ([]byte, error) {
		var data bytes.Buffer
		command := []string{"pressprout", "--engine", engine, "--dsn-file", dsnFile, "schema"}
		err := Run(t.Context(), append(command, args...), &data)
		return data.Bytes(), err
	}
	dest := []string{"import", "--site-id", targetSite.String(), "--target-type-id", targetType.String(), "--file", in}
	check := func(wantAction string, before, after int64, wantErr error, flags ...string) {
		t.Helper()
		data, err := run(append(slices.Clone(dest), flags...)...)
		if !errors.Is(err, wantErr) {
			t.Fatalf("schema import returned %v, want %v", err, wantErr)
		}
		var receipt schemaImportReceipt
		if json.Unmarshal(data, &receipt) != nil || receipt.TypeID != targetType || receipt.Action != wantAction ||
			receipt.CurrentVersion != before || receipt.ActiveVersion != after {
			t.Fatalf("unexpected schema receipt %s", data)
		}
	}
	check("create", 0, 0, nil, "--preview")
	check("create", 0, 1, nil, "--expected-version", "0")
	check("unchanged", 1, 1, nil, "--expected-version", "1")
	check("stale", 1, 0, storage.ErrSchemaVersionMismatch, "--expected-version", "0")

	export := []string{"export", "--site-id", targetSite.String(), "--type-id", targetType.String(), "--output", out}
	if _, err := run(export...); err != nil {
		t.Fatal(err)
	}
	if _, err := run(export...); !errors.Is(err, os.ErrExist) {
		t.Fatalf("re-export to an existing file: %v", err)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var result storage.SchemaEnvelope
	if err := json.Unmarshal(raw, &result); err != nil || result.Definition.TypeID != targetType ||
		result.Definition.SiteID != targetSite || !slices.Equal(result.Definition.Fields, def.Fields) {
		t.Fatal("CLI export lost destination identity or field metadata")
	}
	// A release can amend a field label in the artifact. Apply it back to the
	// original type, then check that HTTP enforces its own destination ETag.
	result.Definition.Fields[0].Label = "Caption"
	input := struct {
		storage.SchemaEnvelope
		TargetTypeID uuid.UUID `json:"target_type_id"`
	}{result, sourceType}
	receipt := desk("POST", "/api/v1/types/import", input, `"1"`, 200)
	var applied storage.SchemaImportPlan
	if json.Unmarshal(receipt, &applied) != nil || applied.Action != "update" || applied.Schema == nil ||
		applied.Schema.Version != 2 || !slices.Equal(applied.Schema.Definition.Fields, result.Definition.Fields) {
		t.Fatal("HTTP desk did not apply the edited CLI export")
	}
	desk("POST", "/api/v1/types/import", input, `"1"`, 412)
}
