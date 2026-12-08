package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/docbundle"
)

func documentationFixture(t *testing.T, complete bool) string {
	t.Helper()
	locales := []string{"en"}
	status := docbundle.DraftStatus
	if complete {
		locales = docbundle.SupportedLocales()
		status = docbundle.Approved
	}
	digest := strings.Repeat("a", 64)
	bundle := docbundle.Bundle{
		Format: docbundle.Format, Version: docbundle.Version,
		SoftwareRelease: "v0.1.0", DocsRevision: 1, SourceCommit: strings.Repeat("b", 40),
		RequiredLocales: locales,
		Topics:          []docbundle.Topic{{ID: "get-started.first-article", FactsSHA256: digest}},
		Editions:        []docbundle.Edition{},
	}
	for _, locale := range locales {
		bundle.Editions = append(bundle.Editions, docbundle.Edition{
			TopicID: bundle.Topics[0].ID, Locale: locale, Title: "First article",
			FactsSHA256: digest, Status: status,
			Body: json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[{"id":"019ab080-0000-7000-8000-000000000001","type":"core.paragraph","version":1,"attrs":{"text":"Synthetic documentation fixture for ` + locale + `."}}]}`),
		})
	}
	raw, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(t.TempDir(), "source.json")
	if err := os.WriteFile(name, raw, 0600); err != nil {
		t.Fatal(err)
	}
	return name
}

func runDocumentation(t *testing.T, args ...string) (documentationReceipt, error) {
	t.Helper()
	var output bytes.Buffer
	err := Run(t.Context(), append([]string{"pressprout", "docs"}, args...), &output)
	var receipt documentationReceipt
	if err == nil {
		if err := json.Unmarshal(output.Bytes(), &receipt); err != nil {
			t.Fatalf("decode documentation receipt: %v", err)
		}
	} else if output.Len() != 0 {
		t.Fatalf("failed documentation command emitted a success receipt: %s", output.String())
	}
	return receipt, err
}

func TestDocumentationCommandsOffline(t *testing.T) {
	// A documentation operation must not try to read deployment credentials.
	t.Setenv("PRESSPROUT_DB_ENGINE", "unavailable")
	t.Setenv("PRESSPROUT_DB_DSN_FILE", filepath.Join(t.TempDir(), "absent-credential"))
	source := documentationFixture(t, false)
	receipt, err := runDocumentation(t, "validate", "--file", source)
	if err != nil {
		t.Fatal(err)
	}
	if receipt.SoftwareRelease != "v0.1.0" || receipt.DocsRevision != 1 || receipt.ReleaseReady ||
		receipt.Topics != 1 || receipt.Editions != 1 || receipt.RequiredLocales != 1 || len(receipt.SHA256) != 64 ||
		receipt.ReviewBasis != "declared-statuses" {
		t.Fatalf("unexpected draft receipt: %+v", receipt)
	}
	destination := filepath.Join(t.TempDir(), "bundle.json")
	bundled, err := runDocumentation(t, "bundle", "--file", source, "--output", destination)
	if err != nil || bundled != receipt {
		t.Fatalf("bundle receipt differs: %+v, %v", bundled, err)
	}
	raw, err := os.ReadFile(destination)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != receipt.SHA256 {
		t.Fatal("receipt does not identify the exact output bytes")
	}
	checked, err := runDocumentation(t, "validate", "--file", destination)
	if err != nil || checked != receipt {
		t.Fatalf("canonical bundle did not round trip: %+v, %v", checked, err)
	}
	if _, err := runDocumentation(t, "bundle", "--file", source, "--output", destination); err == nil {
		t.Fatal("overwrote an existing bundle")
	}
	after, err := os.ReadFile(destination)
	if err != nil || !bytes.Equal(after, raw) {
		t.Fatal("failed overwrite changed the existing bundle")
	}
	entries, err := os.ReadDir(filepath.Dir(destination))
	if err != nil || len(entries) != 1 || entries[0].Name() != "bundle.json" {
		t.Fatalf("bundle operation left temporary files: %v, %v", entries, err)
	}
}

func TestDocumentationReleaseGateBeforeWrite(t *testing.T) {
	destination := filepath.Join(t.TempDir(), "release.json")
	if _, err := runDocumentation(t, "bundle", "--file", documentationFixture(t, false),
		"--output", destination, "--release-ready"); err == nil {
		t.Fatal("unapproved edition passed the release gate")
	}
	if _, err := os.Stat(destination); !os.IsNotExist(err) {
		t.Fatalf("failed release validation created output: %v", err)
	}
	receipt, err := runDocumentation(t, "bundle", "--file", documentationFixture(t, true),
		"--output", destination, "--release-ready")
	if err != nil || !receipt.ReleaseReady || receipt.RequiredLocales != len(docbundle.SupportedLocales()) {
		t.Fatalf("complete declared release rejected: %+v, %v", receipt, err)
	}
}

func TestDocumentationInputFailures(t *testing.T) {
	source := documentationFixture(t, false)
	for _, args := range [][]string{
		{"validate", "--file", source, "unexpected"},
		{"validate", "--file", filepath.Dir(source)},
		{"validate", "--file", source + ".missing"},
		{"bundle", "--file", source, "--output", source},
	} {
		if _, err := runDocumentation(t, args...); err == nil {
			t.Errorf("accepted invalid documentation operation: %v", args)
		}
	}
	raw, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	raw = append([]byte(`{"format":"pressprout.documentation",`), raw[1:]...)
	if err := os.WriteFile(source, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := runDocumentation(t, "validate", "--file", source); err == nil {
		t.Fatal("duplicate-member input passed through the command")
	}
}
