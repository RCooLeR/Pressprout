package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/docbundle"
)

func documentationSourceFixture(t *testing.T) (string, string) {
	t.Helper()
	directory := t.TempDir()
	facts := []byte(`{"format":"pressprout.documentation-facts","version":1,"topic_id":"get-started.first-article","facts":[{"id":"save","statement":"Save a draft before publishing.","evidence":[{"path":"internal/app/commands.go","locator":"Run"}]}]}`)
	digest, err := docbundle.FactsFingerprint(facts, "get-started.first-article")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(documentationFixture(t, false))
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := docbundle.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	edition := bundle.Editions[0]
	edition.FactsSHA256 = digest
	encoded, err := json.Marshal(edition)
	if err != nil {
		t.Fatal(err)
	}
	for path, data := range map[string][]byte{
		"facts.json": facts, "en.json": encoded,
		"catalog.json": []byte(`{"format":"pressprout.documentation-source","version":1,"software_release":"next","docs_revision":1,"required_locales":["en"],"topics":[{"id":"get-started.first-article","facts":"facts.json","editions":[{"locale":"en","file":"en.json"}]}]}`),
	} {
		if err := os.WriteFile(filepath.Join(directory, path), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return directory, digest
}

func TestDocumentationSourceCommands(t *testing.T) {
	directory, digest := documentationSourceFixture(t)
	sourceCommit := strings.Repeat("b", 40)
	output := filepath.Join(t.TempDir(), "bundle.json")
	receipt, err := runDocumentation(t, "bundle", "--source-dir", directory,
		"--source-commit", sourceCommit, "--output", output)
	if err != nil {
		t.Fatal(err)
	}
	if receipt.SoftwareRelease != "next" || receipt.SourceCommit != sourceCommit ||
		receipt.Topics != 1 || receipt.Editions != 1 || receipt.ReleaseReady {
		t.Fatalf("unexpected source receipt: %+v", receipt)
	}
	fromFile, err := runDocumentation(t, "validate", "--file", output)
	if err != nil || fromFile != receipt {
		t.Fatalf("assembled artifact does not round trip: %+v, %v", fromFile, err)
	}
	var factsOutput bytes.Buffer
	err = Run(t.Context(), []string{"pressprout", "docs", "facts", "--file", filepath.Join(directory, "facts.json"),
		"--topic", "get-started.first-article"}, &factsOutput)
	if err != nil {
		t.Fatal(err)
	}
	var factsReceipt map[string]string
	if err := json.Unmarshal(factsOutput.Bytes(), &factsReceipt); err != nil {
		t.Fatal(err)
	}
	if factsReceipt["facts_sha256"] != digest || factsReceipt["evidence_basis"] != "declared-evidence" ||
		factsReceipt["topic_id"] != "get-started.first-article" {
		t.Fatalf("unexpected facts receipt: %v", factsReceipt)
	}
}

func TestDocumentationSourceInputFailures(t *testing.T) {
	directory, _ := documentationSourceFixture(t)
	source := documentationFixture(t, false)
	for _, args := range [][]string{
		{"validate"},
		{"validate", "--source-dir", directory},
		{"validate", "--file", source, "--source-dir", directory},
		{"validate", "--file", source, "--source-commit", strings.Repeat("b", 40)},
		{"validate", "--source-dir", directory, "--source-commit", "HEAD"},
		{"validate", "--source-dir", directory, "--source-commit", strings.Repeat("b", 40), "--release-ready"},
		{"facts", "--file", filepath.Join(directory, "facts.json"), "--topic", "another-topic"},
	} {
		if _, err := runDocumentation(t, args...); err == nil {
			t.Errorf("accepted invalid source operation: %v", args)
		}
	}
}
