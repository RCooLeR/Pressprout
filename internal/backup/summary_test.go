package backup

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestListBundlesReadsManifestHeaders(t *testing.T) {
	folder := t.TempDir()
	site := uuid.New()
	write := func(name, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(folder, name)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	manifest := func(created string, modules string) string {
		return `{"version":1,"site_id":"` + site.String() + `","engine":"postgres","created_at":"` + created + `",` +
			`"modules":` + modules + `,"inventory":{"path":"files.ndjson","size":42,"sha256":"` + strings.Repeat("a", 64) + `"}}`
	}
	write("older/manifest.json", manifest("2026-11-27T02:00:00Z", `[]`))
	write("newer/manifest.json", manifest("2026-11-28T02:00:00+02:00", `[{"id":"garden.seeds","version":"1.2.0","sha256":"`+strings.Repeat("b", 64)+`"}]`))
	write("broken/manifest.json", `{"version":2}`)
	write("unfinished/database.dump", "partial")
	write("notes.txt", "not a bundle")
	write(".hidden/manifest.json", manifest("2026-11-29T02:00:00Z", `[]`))
	past := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, name := range []string{"broken", "unfinished"} {
		if err := os.Chtimes(filepath.Join(folder, name), past, past); err != nil {
			t.Fatal(err)
		}
	}

	bundles, truncated, err := ListBundles(context.Background(), folder, 10)
	if err != nil || truncated {
		t.Fatalf("ListBundles = %v, truncated %v", err, truncated)
	}
	names := make([]string, 0, len(bundles))
	for _, bundle := range bundles {
		names = append(names, bundle.Name)
	}
	if strings.Join(names, " ") != "newer older broken unfinished" && strings.Join(names, " ") != "newer older unfinished broken" {
		t.Fatalf("unexpected bundle order %q", names)
	}
	newer := bundles[0].Summary
	if newer == nil || newer.SiteID != site || newer.Engine != storage.PostgreSQL || newer.Modules != 1 || newer.InventoryBytes != 42 ||
		!newer.CreatedAt.Equal(time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)) || newer.CreatedAt.Location() != time.UTC {
		t.Fatalf("unexpected summary %+v", newer)
	}
	for _, bundle := range bundles[2:] {
		if bundle.Summary != nil || bundle.Incomplete == bundle.Invalid {
			t.Fatalf("unexpected state for %+v", bundle)
		}
		if bundle.Name == "unfinished" && !bundle.Incomplete || bundle.Name == "broken" && !bundle.Invalid {
			t.Fatalf("unexpected state for %+v", bundle)
		}
	}
	var before string
	for i, want := range []string{"newer", "older", "broken", "unfinished"} {
		page, err := ListBundlePage(t.Context(), folder, site, before, 1)
		if err != nil || len(page.Items) != 1 || page.Items[0].Name != want || page.Omitted != 3-i ||
			page.Latest == nil || !page.Latest.Equal(newer.CreatedAt) || (page.Next != "") != (i < 3) {
			t.Fatalf("bundle page %d: %+v, %v", i, page, err)
		}
		before = page.Next
	}
	if _, truncated, err := ListBundles(context.Background(), folder, 1); err != nil || !truncated {
		t.Fatalf("a scan limit must report truncation: %v %v", err, truncated)
	}
	if _, _, err := ListBundles(context.Background(), filepath.Join(folder, "missing"), 10); err == nil {
		t.Fatal("a missing folder must fail")
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, name := range []string{"", ".", "..", "a/b", `a\b`} {
		if _, err := ReadSummary(context.Background(), root, name); err == nil {
			t.Fatalf("ReadSummary accepted %q", name)
		}
	}
}
