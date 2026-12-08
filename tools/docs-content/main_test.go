package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/docbundle"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestOutputRequiresFreshDirectory(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "output")
	if err := writeOutput(dir, []byte("package\n"), []byte("targets\n")); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"package.json": "package\n", "targets.json": "targets\n"} {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(got) != want {
			t.Fatalf("%s: %q %v", name, got, err)
		}
	}
	if err := writeOutput(dir, []byte("replacement"), []byte("replacement")); err == nil {
		t.Fatal("existing output was overwritten")
	}
	got, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil || string(got) != "package\n" {
		t.Fatal("original output changed")
	}
}

func TestInvalidArgumentsDoNotCreateOutput(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "output")
	var out, diagnostics bytes.Buffer
	err := run([]string{"--output-dir", dir, "--phase", "anchor"}, &out, &diagnostics)
	if err == nil {
		t.Fatal("missing required inputs accepted")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("output unexpectedly created: %v", err)
	}
}

func TestBoundedRegularInput(t *testing.T) {
	file := filepath.Join(t.TempDir(), "input.json")
	if err := os.WriteFile(file, []byte("1234"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readRegular(file, 3); err == nil {
		t.Fatal("oversized input accepted")
	}
	raw, err := readRegular(file, 4)
	if err != nil || string(raw) != "1234" {
		t.Fatalf("valid input: %q %v", raw, err)
	}
}

func TestCommandCreatesAnchorAndSelectedEdition(t *testing.T) {
	dir := t.TempDir()
	raw, err := os.ReadFile(filepath.Join("..", "..", "examples", "content-types", "documentation", "schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var schema storage.SchemaEnvelope
	if err = json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	schema.Definition.SiteID = uuid.New()
	raw, err = json.Marshal(schema)
	if err != nil {
		t.Fatal(err)
	}
	schemaFile := filepath.Join(dir, "schema.json")
	if err = os.WriteFile(schemaFile, raw, 0600); err != nil {
		t.Fatal(err)
	}
	source := uuid.New()
	base := []string{"--source-dir", filepath.Join("..", "..", "docs", "site"), "--source-commit", strings.Repeat("b", 40), "--schema", schemaFile, "--source-id", source.String(), "--topic", "documentation.authoring", "--anchor-locale", "en"}
	anchorDir := filepath.Join(dir, "anchor")
	var output, diagnostics bytes.Buffer
	args := append(append([]string{}, base...), "--phase", "anchor", "--output-dir", anchorDir)
	if err = run(args, &output, &diagnostics); err != nil {
		t.Fatalf("anchor: %v (%s)", err, diagnostics.String())
	}
	raw, err = os.ReadFile(filepath.Join(anchorDir, "package.json"))
	if err != nil {
		t.Fatal(err)
	}
	var anchor storage.ContentPackage
	if err = json.Unmarshal(raw, &anchor); err != nil {
		t.Fatal(err)
	}
	if anchor.Version != 3 || len(anchor.Entries) != 1 {
		t.Fatal("invalid anchor package")
	}
	receipt := storage.ContentPromotionReceipt{Fingerprint: strings.Repeat("c", 64), Entries: []storage.ContentPromotionDraft{{SourceContentID: anchor.Entries[0].ContentID, ContentID: uuid.New(), Revision: 2, Version: 4}}}
	raw, err = json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	receiptFile := filepath.Join(dir, "receipt.json")
	if err = os.WriteFile(receiptFile, raw, 0600); err != nil {
		t.Fatal(err)
	}
	// Keep the real source-directory anchor above. Exercise the optional second
	// phase using a synthetic edition independent of the checked-in languages.
	packet, err := docbundle.LoadSource(filepath.Join("..", "..", "docs", "site"), docbundle.Draft, strings.Repeat("b", 40))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range packet.Editions {
		if e.TopicID == "documentation.authoring" && e.Locale == "en" {
			packet.RequiredLocales = []string{"en", "uk"}
			packet.Editions = []docbundle.Edition{e}
			e.Locale, e.Title, e.Status = "uk", "Fixture edition", docbundle.DraftStatus
			packet.Editions = append(packet.Editions, e)
			break
		}
	}
	raw, err = docbundle.CanonicalJSON(packet, docbundle.Draft)
	if err != nil {
		t.Fatal(err)
	}
	bundleFile := filepath.Join(dir, "editions.json")
	if err = os.WriteFile(bundleFile, raw, 0600); err != nil {
		t.Fatal(err)
	}
	base = []string{"--bundle", bundleFile, "--schema", schemaFile, "--source-id", source.String(), "--topic", "documentation.authoring", "--anchor-locale", "en"}
	editionsDir := filepath.Join(dir, "editions")
	args = append(append([]string{}, base...), "--phase", "editions", "--locales", "uk", "--anchor-receipt", receiptFile, "--output-dir", editionsDir)
	if err = run(args, &output, &diagnostics); err != nil {
		t.Fatalf("editions: %v (%s)", err, diagnostics.String())
	}
	raw, err = os.ReadFile(filepath.Join(editionsDir, "package.json"))
	if err != nil {
		t.Fatal(err)
	}
	var editions storage.ContentPackage
	if err = json.Unmarshal(raw, &editions); err != nil {
		t.Fatal(err)
	}
	if len(editions.Entries) != 1 || editions.Entries[0].Locale != "uk" {
		t.Fatal("incorrect edition selection")
	}
	raw, err = os.ReadFile(filepath.Join(editionsDir, "targets.json"))
	if err != nil {
		t.Fatal(err)
	}
	var targets []storage.ContentPromotionTarget
	if err = json.Unmarshal(raw, &targets); err != nil {
		t.Fatal(err)
	}
	if len(targets) != 1 || targets[0].TranslationSource == nil || targets[0].TranslationSource.ContentID != receipt.Entries[0].ContentID {
		t.Fatal("missing receipt precondition")
	}
}
