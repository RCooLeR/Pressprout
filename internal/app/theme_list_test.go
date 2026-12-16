package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/themes"
)

func TestThemeRestoreDefaultRequiresGeneration(t *testing.T) {
	var out bytes.Buffer
	err := Run(t.Context(), []string{"pressprout", "theme", "restore-default", "--site-id", "10000000-0000-4000-8000-000000000010",
		"--themes-dir", t.TempDir(), "--expected-generation", "-1"}, &out)
	if err == nil || err.Error() != "expected-generation must be nonnegative" {
		t.Fatalf("negative generation: %v", err)
	}
}

func TestThemeListCommand(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "repository")
	var out bytes.Buffer
	run := func(args ...string) error {
		out.Reset()
		return Run(t.Context(), append(append([]string{"pressprout"}, args...), "--themes-dir", dir), &out)
	}
	if err := run("theme", "list"); err != nil || out.String() != "{\"items\":[]}\n" {
		t.Fatalf("empty CLI catalog: %q, %v", &out, err)
	}
	for _, source := range []string{"starter", "starter-child"} {
		if err := run("theme", "install", "--source", filepath.Join("..", "..", "themes", source)); err != nil {
			t.Fatal(err)
		}
	}
	if err := run("theme", "list", "--limit", "1"); err != nil {
		t.Fatal(err)
	}
	var first struct {
		Items []themes.Reference
		Next  string
	}
	if err := json.Unmarshal(out.Bytes(), &first); err != nil || len(first.Items) != 1 || len(first.Items[0].Digest) != 64 ||
		first.Next != first.Items[0].ID+"@"+first.Items[0].Version {
		t.Fatalf("first CLI page: %q, %v", &out, err)
	}
	if err := run("theme", "list", "--after", first.Next); err != nil {
		t.Fatal(err)
	}
	var final map[string]json.RawMessage
	if err := json.Unmarshal(out.Bytes(), &final); err != nil || len(final) != 1 {
		t.Fatalf("final CLI page: %q, %v", &out, err)
	}
	var remaining []themes.Reference
	if err := json.Unmarshal(final["items"], &remaining); err != nil || len(remaining) != 1 || remaining[0].ID == first.Items[0].ID {
		t.Fatalf("final CLI items: %v, %v", remaining, err)
	}
	if err := run("theme", "list", "--limit", "0"); !errors.Is(err, themes.ErrInvalidCatalogQuery) {
		t.Fatalf("invalid page size: %v", err)
	}
	if err := run("theme", "list", "--after", "../invalid@1.0.0"); !errors.Is(err, themes.ErrInvalidCatalogQuery) {
		t.Fatalf("invalid cursor: %v", err)
	}
}
