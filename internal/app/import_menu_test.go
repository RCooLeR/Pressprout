package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const wordpressMenuFixtureSlug = "main-menu"

func wordpressFixture(name string) string {
	dir := os.Getenv("PRESSPROUT_TEST_WORDPRESS_FIXTURES")
	if dir == "" {
		dir = filepath.Join("..", "..", "testdata", "wordpress")
	}
	return filepath.Join(dir, name)
}

func wordpressMenuArgs(wxr, mapping, site, locale, menu string) []string {
	return []string{"pressprout", "import", "wordpress", "menu", "--wxr", wxr, "--mapping", mapping,
		"--site-id", site, "--locale", locale, "--menu", menu}
}

func TestWordPressMenuCommand(t *testing.T) {
	site := uuid.New()
	args := wordpressMenuArgs(wordpressFixture("navigation.xml"), wordpressFixture("navigation-mapping.json"),
		site.String(), "uk", wordpressMenuFixtureSlug)
	var out bytes.Buffer
	if err := Run(t.Context(), args, &out); err != nil {
		t.Fatal(err)
	}
	definition := filepath.Join(t.TempDir(), "menu.json")
	if err := os.WriteFile(definition, out.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	// The ordinary save command consumes precisely this document.
	got, err := readNavigationEntries(definition)
	if err != nil {
		t.Fatal(err)
	}
	target := storage.WordPressContentID(site, "navigation-fixture", 501)
	want := []storage.NavigationEntry{
		{Label: "Польові записи", ContentID: &target, Children: []storage.NavigationEntry{
			{Label: "Access & inclusion", URL: "https://example.org/access?format=html&lang=uk"},
		}},
		{Label: "Overview", URL: "/uk/overview", NewTab: true, Rel: "friend external", Title: "Overview & background"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("compiled definition differs: %s", &out)
	}
}

func TestWordPressMenuCommandFailureProducesNoOutput(t *testing.T) {
	dir := t.TempDir()
	wx := wordpressFixture("navigation.xml")
	mapping := wordpressFixture("navigation-mapping.json")
	site := uuid.NewString()
	raw, err := os.ReadFile(wx)
	if err != nil {
		t.Fatal(err)
	}
	unsafe := filepath.Join(dir, "unsafe.xml")
	unsafeSource := bytes.Replace(raw, []byte("/uk/overview"), []byte("javascript:synthetic"), 1)
	if err := os.WriteFile(unsafe, unsafeSource, 0600); err != nil {
		t.Fatal(err)
	}
	malformed := filepath.Join(dir, "malformed.xml")
	if err := os.WriteFile(malformed, append(raw, []byte("<trailing")...), 0600); err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct{ name, wxr, mapping, site, locale, menu string }{
		{"invalid site", wx, mapping, uuid.Nil.String(), "uk", wordpressMenuFixtureSlug},
		{"invalid locale", wx, mapping, site, "bad_locale", wordpressMenuFixtureSlug},
		{"missing slug", wx, mapping, site, "uk", "unknown-menu"},
		{"wrong target locale", wx, mapping, site, "en", wordpressMenuFixtureSlug},
		{"missing mapping", wx, filepath.Join(dir, "missing.json"), site, "uk", wordpressMenuFixtureSlug},
		{"unsafe URL", unsafe, mapping, site, "uk", wordpressMenuFixtureSlug},
		{"malformed WXR", malformed, mapping, site, "uk", wordpressMenuFixtureSlug},
	} {
		t.Run(check.name, func(t *testing.T) {
			var out bytes.Buffer
			err := Run(t.Context(), wordpressMenuArgs(check.wxr, check.mapping, check.site, check.locale, check.menu), &out)
			if err == nil || out.Len() != 0 {
				t.Fatalf("expected a failure without output, got %v and %q", err, &out)
			}
		})
	}
}

func TestWordPressBlockMenuSelection(t *testing.T) {
	site := uuid.New()
	base := []string{"pressprout", "import", "wordpress", "menu", "--wxr", wordpressFixture("navigation.xml"),
		"--mapping", wordpressFixture("navigation-mapping.json"), "--site-id", site.String(), "--locale", "uk"}
	var out bytes.Buffer
	if err := Run(t.Context(), append(base, "--navigation-id", "701"), &out); err != nil {
		t.Fatal(err)
	}
	target := storage.WordPressContentID(site, "navigation-fixture", 501)
	want := []storage.NavigationEntry{
		{Label: "Матеріали", Group: true, Children: []storage.NavigationEntry{{Label: "Записи", ContentID: &target}}},
		{Label: "Access & inclusion", URL: "https://example.org/access", Title: "Accessibility guide", NewTab: true, Rel: "external"},
	}
	var doc struct{ Entries []storage.NavigationEntry }
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil || !reflect.DeepEqual(doc.Entries, want) {
		t.Fatalf("unexpected block menu %s: %v", &out, err)
	}
	for _, selector := range [][]string{nil, {"--menu", "main-menu", "--navigation-id", "701"}, {"--navigation-id", "0"},
		{"--navigation-id", "501"}, {"--navigation-id", "999"}} {
		out.Reset()
		if err := Run(t.Context(), append(base, selector...), &out); err == nil || out.Len() != 0 {
			t.Errorf("invalid menu selector %v produced %s: %v", selector, &out, err)
		}
	}
}

func TestWordPressMenuCommandTaxonomyTargets(t *testing.T) {
	ids := []uuid.UUID{
		uuid.MustParse("019ac000-0000-7000-8000-000000000501"),
		uuid.MustParse("019ac000-0000-7000-8000-000000000502"),
		uuid.MustParse("019ac000-0000-7000-8000-000000000503"),
	}
	for _, tc := range []struct {
		name     string
		selector []string
		want     []storage.NavigationEntry
	}{
		{"classic", []string{"--menu", "taxonomy-menu"}, []storage.NavigationEntry{{
			Label: "Notes & findings", TermID: &ids[0], Title: "Open notes & findings", NewTab: true, Rel: "external",
			Children: []storage.NavigationEntry{{Label: "Local & regional", TermID: &ids[2]}},
		}}},
		{"block", []string{"--navigation-id", "901"}, []storage.NavigationEntry{{
			Label: "Featured & notes", TermID: &ids[0], Title: "Browse notes", NewTab: true, Rel: "external",
			Children: []storage.NavigationEntry{{Label: "Notebook tag", TermID: &ids[1]}, {Label: "Source region name", TermID: &ids[2]}},
		}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := []string{"pressprout", "import", "wordpress", "menu", "--wxr", wordpressFixture("navigation-taxonomy.xml"),
				"--mapping", wordpressFixture("navigation-taxonomy-mapping.json"), "--site-id", uuid.NewString()}
			base = append(base, tc.selector...)
			var out bytes.Buffer
			if err := Run(t.Context(), append(base, "--locale", "uk-ua"), &out); err != nil {
				t.Fatal(err)
			}
			var doc struct{ Entries []storage.NavigationEntry }
			if err := json.Unmarshal(out.Bytes(), &doc); err != nil || !reflect.DeepEqual(doc.Entries, tc.want) {
				t.Fatalf("unexpected taxonomy menu %s: %v", &out, err)
			}
			out.Reset()
			if err := Run(t.Context(), append(base, "--locale", "uk"), &out); err == nil || out.Len() != 0 {
				t.Fatalf("a different locale produced output: %v, %s", err, &out)
			}
		})
	}
}

func TestWordPressMenuDiscovery(t *testing.T) {
	raw, err := os.ReadFile(wordpressFixture("navigation.xml"))
	if err != nil {
		t.Fatal(err)
	}
	const privateMenus = `<item><wp:post_id>702</wp:post_id><wp:post_type>wp_navigation</wp:post_type><wp:status>draft</wp:status></item>
	<item><wp:post_id>703</wp:post_id><wp:post_type>wp_navigation</wp:post_type><wp:status>publish</wp:status><wp:post_password>fixture</wp:post_password></item>`
	file := filepath.Join(t.TempDir(), "menus.xml")
	raw = bytes.Replace(raw, []byte("</channel>"), []byte(privateMenus+"</channel>"), 1)
	if err := os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"pressprout", "import", "wordpress", "menus", "--wxr", file}
	var out bytes.Buffer
	if err := Run(t.Context(), args, &out); err != nil {
		t.Fatal(err)
	}
	want := importer.WordPressMenuSources{
		Classic: []importer.ClassicMenuSource{{Slug: "main-menu", Items: 3}, {Slug: "support-links", Items: 1}},
		Block:   []importer.BlockMenuSource{{ID: 701, Slug: "library-menu", Title: "Бібліотека"}},
	}
	var got importer.WordPressMenuSources
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected discovery document %s: %v", &out, err)
	}
	if err := os.WriteFile(file, append(raw, []byte("<invalid")...), 0600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := Run(t.Context(), args, &out); err == nil || out.Len() != 0 {
		t.Fatalf("malformed export produced partial discovery: %v", err)
	}
}
