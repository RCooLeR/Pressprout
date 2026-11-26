package themes

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestListInstalledThemes(t *testing.T) {
	repo := newTestRepository(t)
	install := func(id, version string) Reference {
		t.Helper()
		release, err := repo.Install(catalogSource(t, id, version))
		if err != nil {
			t.Fatal(err)
		}
		return release.Reference
	}
	last := install("sample.child", "1.0.0")
	second := install("sample", "2.0.0")
	first := install("sample", "10.0.0")

	// The marker stays a useful receipt after damage to package contents,
	// while activation and serving still reject the corrupt package.
	manifest := filepath.Join(repo.dir, first.ID, first.Version, "package", "theme.json")
	if err := os.WriteFile(manifest, []byte("damaged"), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Validate(first); err == nil {
		t.Fatal("damaged package passed validation")
	}
	ctx := t.Context()
	items, next, err := repo.List(ctx, "", 2)
	if err != nil || next != "sample@2.0.0" || !slices.Equal(items, []Reference{first, second}) {
		t.Fatalf("first page = %v, %q, %v", items, next, err)
	}
	items, next, err = repo.List(ctx, next, 2)
	if err != nil || next != "" || !slices.Equal(items, []Reference{last}) {
		t.Fatalf("second page = %v, %q, %v", items, next, err)
	}
	items, next, err = repo.List(ctx, "sample@11.0.0", 100)
	if err != nil || next != "" || !slices.Equal(items, []Reference{second, last}) {
		t.Fatalf("absent pivot = %v, %q, %v", items, next, err)
	}
}

func TestListThemeCatalogQuery(t *testing.T) {
	repo, err := Open(filepath.Join(t.TempDir(), "missing"))
	if err != nil {
		t.Fatal(err)
	}
	items, next, err := repo.List(t.Context(), "", 100)
	if err != nil || items == nil || len(items) != 0 || next != "" {
		t.Fatalf("missing repository = %v, %q, %v", items, next, err)
	}
	for _, cursor := range []string{"abc", "abc@", "@1.0.0", "../abc@1.0.0", "abc@1.0.0@1.0.0", "abc@01.0.0"} {
		if _, _, err := repo.List(t.Context(), cursor, 1); !errors.Is(err, ErrInvalidCatalogQuery) {
			t.Errorf("cursor %q: %v", cursor, err)
		}
	}
	for _, size := range []int{-1, 0, 101} {
		if _, _, err := repo.List(t.Context(), "", size); !errors.Is(err, ErrInvalidCatalogQuery) {
			t.Errorf("size %d: %v", size, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := repo.List(ctx, "", 1); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled catalog: %v", err)
	}
}

func TestListIgnoresIncompleteThemeReleases(t *testing.T) {
	repo := newTestRepository(t)
	write := func(path, content string) {
		t.Helper()
		file := filepath.Join(repo.dir, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	valid, err := repo.Install(catalogSource(t, "valid", "1.0.0"))
	if err != nil {
		t.Fatal(err)
	}
	write("prepared-source/theme.json", "uninstalled source")
	write("source/1.0.0/theme.json", "unnested manifest")
	write("missing-marker/1.0.0/package/theme.json", "unpublished")
	write("missing-package/1.0.0/digest", valid.Digest)
	write("missing-manifest/1.0.0/package/README", "incomplete")
	write("missing-manifest/1.0.0/digest", valid.Digest)
	write("long-marker/1.0.0/package/theme.json", "incomplete")
	write("long-marker/1.0.0/digest", strings.Repeat("0", 65))
	write("valid/.install-123/package/theme.json", "staged")
	write("valid/.install-123/digest", valid.Digest)
	for i := range catalogBatch + 1 {
		path := fmt.Sprintf("bad-%03d/1.0.0/", i)
		write(path+"package/theme.json", "invalid marker")
		write(path+"digest", strings.Repeat("z", 64))
	}
	// Also check the lookahead. An invalid final marker must not emit a cursor.
	write("z-last/1.0.0/package/theme.json", "invalid marker")
	write("z-last/1.0.0/digest", strings.Repeat("z", 64))

	for _, link := range []struct{ path, target string }{
		{"linked-id", "valid"},
		{"valid/2.0.0", "valid/1.0.0"},
	} {
		err := os.Symlink(filepath.Join(repo.dir, link.target), filepath.Join(repo.dir, link.path))
		if err != nil && !errors.Is(err, os.ErrPermission) {
			t.Logf("filesystem skipped symlink case: %v", err)
		}
	}
	items, next, err := repo.List(t.Context(), "", 1)
	if err != nil || next != "" || !slices.Equal(items, []Reference{valid.Reference}) {
		t.Fatalf("catalog with artifacts = %v, %q, %v", items, next, err)
	}
}

func TestListDuringThemeInstall(t *testing.T) {
	repo := newTestRepository(t)
	source := catalogSource(t, "concurrent", "1.0.0")
	type outcome struct {
		release Release
		err     error
	}
	done := make(chan outcome, 1)
	go func() {
		release, err := repo.Install(source)
		done <- outcome{release, err}
	}()
	for {
		items, next, err := repo.List(t.Context(), "", 1)
		if err != nil || next != "" || len(items) > 1 {
			t.Fatalf("listing during publication = %v, %q, %v", items, next, err)
		}
		if len(items) == 1 {
			if _, err := repo.Validate(items[0]); err != nil {
				t.Fatalf("listed release before it was valid: %v", err)
			}
		}
		select {
		case result := <-done:
			if result.err != nil {
				t.Fatal(result.err)
			}
			items, next, err := repo.List(t.Context(), "", 1)
			if err != nil || next != "" || !slices.Equal(items, []Reference{result.release.Reference}) {
				t.Fatalf("listing after publication = %v, %q, %v", items, next, err)
			}
			return
		default:
		}
	}
}

func catalogSource(t *testing.T, id, version string) string {
	t.Helper()
	return writePackage(t, map[string]string{
		"theme.json":            fmt.Sprintf(`{"id":%q,"version":%q,"theme_api":"1.0.0","entrypoints":["single"]}`, id, version),
		"templates/single.html": "<h1>{{.Content.Title}}</h1>",
	})
}
