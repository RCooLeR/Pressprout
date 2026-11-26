package app

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNavigationCommandRequiresExpectedVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "menu.json")
	if err := os.WriteFile(path, []byte(`{"entries":null}`), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"pressprout", "navigation", "save",
		"--site-id", "019ac000-0000-7000-8000-000000000001", "--locale", "en", "--key", "primary",
		"--actor-id", "019ac000-0000-7000-8000-000000000003", "--file", path}
	if err := Run(t.Context(), args, io.Discard); err == nil || !strings.Contains(err.Error(), "expected-version") {
		t.Fatalf("missing expected-version reached storage: %v", err)
	}
	err := Run(t.Context(), append(args, "--expected-version", "0"), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "containing an entries array") {
		t.Fatalf("explicit zero did not reach menu parsing: %v", err)
	}
}

func TestNavigationListRejectsInvalidPaging(t *testing.T) {
	args := []string{"pressprout", "navigation", "list",
		"--site-id", "019ac000-0000-7000-8000-000000000001", "--locale", "en"}
	for _, tt := range []struct{ flag, value, want string }{
		{"--after", "../primary", "after must be a lowercase menu key"},
		{"--after", "", "after must be a lowercase menu key"},
		{"--limit", "0", "limit must be between 1 and 100"},
		{"--limit", "101", "limit must be between 1 and 100"},
	} {
		err := Run(t.Context(), append(args, tt.flag, tt.value), io.Discard)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s %s: got %v, want %q", tt.flag, tt.value, err, tt.want)
		}
	}
}

func TestReadNavigationEntriesStrictDocument(t *testing.T) {
	path := filepath.Join(t.TempDir(), "menu.json")
	for _, input := range []string{`[]`, `{}`, `{"entries":[],"entries":[]}`, `{"entries":[{"label":"Menu","extra":true}]}`} {
		if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := readNavigationEntries(path); err == nil {
			t.Errorf("accepted ambiguous or invalid menu document %s", input)
		}
	}
	if err := os.WriteFile(path, []byte(`{"entries":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if entries, err := readNavigationEntries(path); err != nil || entries == nil || len(entries) != 0 {
		t.Fatalf("explicit empty menu was not preserved: %v", err)
	}
}
