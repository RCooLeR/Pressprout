package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestLoadWebhookKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "webhook-key")
	for _, input := range []string{"", "short", strings.Repeat("z", 64), strings.Repeat("00", 34), strings.Repeat("ab", 32) + "\r\n"} {
		if err := os.WriteFile(path, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		key, err := loadWebhookKey(path)
		if strings.HasPrefix(input, "ab") {
			if err != nil || !bytes.Equal(key, bytes.Repeat([]byte{0xab}, 32)) {
				t.Fatal("failed to load a 32-byte key")
			}
		} else if err == nil || len(key) != 0 {
			t.Fatal("invalid webhook key accepted")
		}
	}
}

// The disposable harness runs this after verifying a restore. Repeating the
// demo must be safe and both renderings must come from a published revision.
func TestStorageDemo(t *testing.T) {
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || os.Getenv("PRESSPROUT_TEST_RESTORED") != "1" {
		t.Skip("requires an explicitly disposable restored database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	dsnPath := filepath.Join(t.TempDir(), "fixture.dsn")
	if err := os.WriteFile(dsnPath, []byte(os.Getenv("PRESSPROUT_TEST_DSN")), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"pressprout", "--engine", os.Getenv("PRESSPROUT_TEST_ENGINE"), "--dsn-file", dsnPath}
	typeFile := os.Getenv("PRESSPROUT_TEST_TYPE_FILE")
	if typeFile == "" {
		typeFile = filepath.Join("..", "..", "testdata", "resource-type.json")
	}
	for _, subcommand := range [][]string{{"migrate", "--type-file", typeFile}, {"check"}} {
		var output bytes.Buffer
		if err := Run(ctx, append(args, subcommand...), &output); err != nil {
			t.Fatalf("%s: %v", subcommand[0], err)
		}
	}
	testSchemaCommands(t, ctx, args, typeFile)
	for _, locale := range []string{"en", "uk", "en"} {
		var out bytes.Buffer
		if err := Run(ctx, append(args, "demo", "--locale", locale), &out); err != nil {
			t.Fatal(err)
		}
		want := "Field guide"
		if locale == "uk" {
			want = "Польовий довідник"
		}
		if !strings.Contains(out.String(), "<h1>"+want+"</h1>") || !strings.Contains(out.String(), "revision 1") {
			t.Fatalf("unexpected published page for %s", locale)
		}
	}
}

func testSchemaCommands(t *testing.T, ctx context.Context, args []string, typeFile string) {
	t.Helper()
	def, err := readTypeDefinition(typeFile)
	if err != nil {
		t.Fatal(err)
	}
	run := func(cmd ...string) (string, error) {
		var output bytes.Buffer
		err := Run(ctx, append(args, cmd...), &output)
		return output.String(), err
	}
	check := func(version int64, key string) {
		t.Helper()
		out, err := run("schema", "show", "--site-id", def.SiteID.String(), "--type-id", def.TypeID.String())
		if err != nil {
			t.Fatal(err)
		}
		var status storage.TypeSchemaStatus
		if err = json.Unmarshal([]byte(out), &status); err != nil {
			t.Fatal(err)
		}
		if status.Version != version || status.Update != nil || len(status.Definition.Fields) != 1 || status.Definition.Fields[0].Key != key {
			t.Fatalf("unexpected schema status: %s", out)
		}
	}
	check(1, "publication_year")
	def.Fields[0].Key = "release_year"
	raw, err := json.Marshal(def)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "updated.json")
	if err = os.WriteFile(target, raw, 0600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		out, err := run("schema", "update", "--type-file", target, "--expected-version", "1")
		if err != nil || !strings.Contains(out, "version 2") {
			t.Fatalf("update attempt %d: %q, %v", i+1, out, err)
		}
	}
	if _, err = run("schema", "update", "--type-file", typeFile, "--expected-version", "1"); !errors.Is(err, storage.ErrConflict) {
		t.Fatalf("stale edit: %v", err)
	}
	if _, err = run("migrate", "--type-file", typeFile); err != nil {
		t.Fatalf("repeat original registration: %v", err)
	}
	check(2, "release_year")
	if _, err = run("schema", "show", "--site-id", uuid.NewString(), "--type-id", def.TypeID.String()); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("type status visible from another site: %v", err)
	}
}
