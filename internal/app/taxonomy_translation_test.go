package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/httpapi"
	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type taxonomyTranslationPage struct {
	Items []storage.TaxonomyTerm `json:"items"`
	Next  string                 `json:"next"`
}

func TestTaxonomyTranslationCLIArguments(t *testing.T) {
	for _, tc := range []struct {
		command string
		flags   []string
	}{
		{"translations", []string{"--term-id", "--after", "--limit"}},
		{"translate", []string{"--term-id", "--locale", "--label", "--slug"}},
	} {
		var out bytes.Buffer
		if err := Run(t.Context(), []string{"pressprout", "taxonomy", tc.command, "--help"}, &out); err != nil {
			t.Fatal(err)
		}
		for _, flag := range tc.flags {
			if !strings.Contains(out.String(), flag) {
				t.Fatalf("%s help is missing %s", tc.command, flag)
			}
		}
	}
	for _, tc := range [][]string{
		{"translations", "--after", ""},
		{"translations", "--after", "en-us"},
		{"translations", "--limit", "101"},
		{"translate", "--locale", "uk", "--label", "Label", "--slug", "%2F"},
	} {
		args := []string{"pressprout", "taxonomy", tc[0], "--site-id", uuid.NewString(), "--term-id", uuid.NewString()}
		var out bytes.Buffer
		if err := Run(t.Context(), append(args, tc[1:]...), &out); !errors.Is(err, storage.ErrInvalid) || out.Len() != 0 {
			t.Fatalf("invalid command %v returned %q, %v", tc, &out, err)
		}
	}
}

func TestTaxonomyTranslationOperatorContract(t *testing.T) {
	ctx, store, _ := restoreDB(t, true)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, foreignSite := uuid.New(), uuid.New()
	register := func(site, id uuid.UUID, locale, slug string) storage.TaxonomyTerm {
		t.Helper()
		term, err := store.RegisterTaxonomyTerm(ctx, storage.TaxonomyTermInput{
			SiteID: site, TermID: id, Kind: "category", Locale: locale, Label: "Translation fixture", Slug: slug,
		})
		check(err)
		return term
	}
	original := register(site, uuid.Nil, "en", "field-notes")
	foreign := register(foreignSite, uuid.Nil, "en", "foreign")
	aliasOwner := register(site, uuid.Nil, "fr", "reserved")
	register(site, aliasOwner.ID, "fr", "current")
	adminOrigin, _ := url.Parse("https://desk.example")
	publicOrigin, _ := url.Parse("https://public.example")
	handler, err := httpapi.New(httpapi.Config{SiteID: site, HostID: uuid.New(), Store: store, AdminOrigin: adminOrigin, PublicOrigin: publicOrigin})
	check(err)
	identity := access.New(store)
	session := func(name string, role access.Role, locale string) *http.Cookie {
		t.Helper()
		password := uuid.NewString()
		_, err := identity.CreateUser(ctx, site, name, password, role, locale, false)
		check(err)
		loggedIn, err := identity.SignIn(ctx, site, name, password)
		check(err)
		return &http.Cookie{Name: "__Host-pressprout", Value: loggedIn.Token}
	}
	operator := session("translate-operator", access.Admin, "")
	scoped := session("translate-scoped", access.Translator, "uk")
	request := func(method string, termID uuid.UUID, query, body string, cookie *http.Cookie, origin bool, want int) []byte {
		t.Helper()
		target := adminOrigin.String() + "/api/v1/taxonomy/terms/" + termID.String() + "/translations" + query
		req := httptest.NewRequestWithContext(ctx, method, target, strings.NewReader(body))
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if origin {
			req.Header.Set("Origin", adminOrigin.String())
		}
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s returned %d, want %d: %s", method, rec.Code, want, rec.Body)
		}
		return rec.Body.Bytes()
	}
	page := func(raw []byte, next string, terms ...storage.TaxonomyTerm) {
		t.Helper()
		var result taxonomyTranslationPage
		check(json.Unmarshal(raw, &result))
		if result.Items == nil || !slices.Equal(result.Items, terms) || result.Next != next {
			t.Fatalf("unexpected translation page: %s", raw)
		}
	}
	const ukrainian = `{"locale":"uk-ua","label":"Польові нотатки","slug":"нотатки"}`
	request(http.MethodGet, original.ID, "", "", nil, false, 401)
	request(http.MethodGet, original.ID, "", "", scoped, false, 403)
	request(http.MethodGet, foreign.ID, "", "", operator, false, 404)
	request(http.MethodPost, original.ID, "", ukrainian, scoped, true, 403)
	request(http.MethodPost, original.ID, "", ukrainian, operator, false, 403)
	request(http.MethodPost, foreign.ID, "", ukrainian, operator, true, 404)
	page(request(http.MethodGet, original.ID, "", "", operator, false, 200), "", original)
	var uk storage.TaxonomyTerm
	check(json.Unmarshal(request(http.MethodPost, original.ID, "", ukrainian, operator, true, 201), &uk))
	if uk.ID != original.ID || uk.Kind != original.Kind || uk.Locale != "uk-UA" || uk.Slug != "нотатки" || uk.Label != "Польові нотатки" {
		t.Fatalf("incorrect created translation: %+v", uk)
	}
	page(request(http.MethodGet, original.ID, "?limit=1", "", operator, false, 200), "en", original)
	page(request(http.MethodGet, original.ID, "?after=en&limit=1", "", operator, false, 200), "", uk)
	page(request(http.MethodGet, original.ID, "?after=uk-UA", "", operator, false, 200), "")
	conflict := request(http.MethodPost, original.ID, "", `{"locale":"uk-UA","label":"Replacement","slug":"different"}`, operator, true, 409)
	if !bytes.Contains(conflict, []byte("taxonomy-translation-exists")) {
		t.Fatalf("existing translation was not distinguished: %s", conflict)
	}
	conflict = request(http.MethodPost, original.ID, "", `{"locale":"fr","label":"A name","slug":"reserved"}`, operator, true, 409)
	if !bytes.Contains(conflict, []byte("urn:pressprout:problem:conflict")) {
		t.Fatalf("historical slug conflict was not distinguished: %s", conflict)
	}

	dsnFile := filepath.Join(t.TempDir(), "database.dsn")
	check(os.WriteFile(dsnFile, []byte(os.Getenv("PRESSPROUT_TEST_DSN")), 0600))
	run := func(command string, args ...string) ([]byte, error) {
		base := []string{"pressprout", "--engine", os.Getenv("PRESSPROUT_TEST_ENGINE"), "--dsn-file", dsnFile, "taxonomy", command,
			"--site-id", site.String(), "--term-id", original.ID.String()}
		var out bytes.Buffer
		err := Run(ctx, append(base, args...), &out)
		return out.Bytes(), err
	}
	raw, err := run("translate", "--locale", "fr", "--label", "Notes du terrain", "--slug", "notes-du-terrain")
	check(err)
	var fr storage.TaxonomyTerm
	check(json.Unmarshal(raw, &fr))
	if fr.ID != original.ID || fr.Kind != original.Kind || fr.Locale != "fr" || fr.Slug != "notes-du-terrain" {
		t.Fatalf("incorrect CLI translation: %+v", fr)
	}
	raw, err = run("translate", "--locale", "fr", "--label", "New label", "--slug", "another-slug")
	if !errors.Is(err, storage.ErrTaxonomyTranslationExists) || !errors.Is(err, storage.ErrConflict) || len(raw) != 0 {
		t.Fatalf("create-only CLI returned %s, %v", raw, err)
	}
	raw, err = run("translations", "--limit", "1", "--after", "en")
	check(err)
	page(raw, "fr", fr)
	page(request(http.MethodGet, original.ID, "", "", operator, false, 200), "", original, fr, uk)
}

// The synthetic WXR uses the same destination term UUID for two source slugs.
func TestWordPressBilingualTermCLIContract(t *testing.T) {
	ctx, store, _ := restoreDB(t, true)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, kind, actor, host := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	host = plainSite(t, store, site)
	check(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "taxonomy", Key: "article", Label: "Article"}))
	local := storage.TaxonomyTermInput{SiteID: site, Kind: "category", Locale: "en", Label: "Coffee", Slug: "coffee"}
	term, err := store.RegisterTaxonomyTerm(ctx, local)
	check(err)
	_, err = store.CreateTaxonomyTranslation(ctx, site, term.ID, "uk", "Кава", "kava", "")
	check(err)
	local.Label, local.Slug = "Only English", "only-en"
	enOnly, err := store.RegisterTaxonomyTerm(ctx, local)
	check(err)
	work := t.TempDir()
	write := func(name string, data []byte) string {
		t.Helper()
		file := filepath.Join(work, name)
		check(os.WriteFile(file, data, 0600))
		return file
	}
	const sourceKey = "synthetic-bilingual-taxonomy"
	mapping := importer.Mapping{SourceKey: sourceKey, Types: map[string]importer.TypeMapping{"post": {TypeID: kind, Locale: "en"}},
		Items: map[string]importer.ItemMapping{
			"17": {Locale: "en", Group: "coffee-notes", PublishPath: "/en/coffee-notes"},
			"18": {Locale: "uk", Group: "coffee-notes", PublishPath: "/uk/kava-notes"},
		},
		Taxonomies: map[string]importer.TaxonomyMapping{"category": {Kind: "category", Locales: map[string]map[string]uuid.UUID{
			"en": {"english-category": term.ID}, "uk": {"ukrainian-category": term.ID},
		}}},
	}
	const wxr = `<rss version="2.0" xmlns:wp="http://wordpress.org/export/1.2/"><channel><wp:wxr_version>1.2</wp:wxr_version>
		<item><title>Coffee notes</title><wp:post_id>17</wp:post_id><wp:post_type>post</wp:post_type><wp:status>publish</wp:status>
			<category domain="category" nicename="english-category">Coffee</category></item>
		<item><title>Нотатки про каву</title><wp:post_id>18</wp:post_id><wp:post_type>post</wp:post_type><wp:status>publish</wp:status>
			<category domain="category" nicename="ukrainian-category">Кава</category></item>
	</channel></rss>`
	prefix := []string{"pressprout", "--engine", os.Getenv("PRESSPROUT_TEST_ENGINE"), "--dsn-file", write("database.dsn", []byte(os.Getenv("PRESSPROUT_TEST_DSN"))),
		"import", "wordpress", "apply", "--site-id", site.String(), "--actor-id", actor.String(), "--host-id", host.String(), "--publish"}
	apply := func(source string, want error) importer.Report {
		t.Helper()
		raw, err := json.Marshal(mapping)
		check(err)
		args := slices.Concat(prefix, []string{"--wxr", write("source.xml", []byte(source)), "--mapping", write("mapping.json", raw)})
		var out bytes.Buffer
		if err := Run(ctx, args, &out); !errors.Is(err, want) {
			t.Fatalf("synthetic bilingual apply returned %v, want %v: %s", err, want, &out)
		}
		var report importer.Report
		check(json.Unmarshal(out.Bytes(), &report))
		if !report.Complete {
			t.Fatal("synthetic bilingual report is incomplete")
		}
		return report
	}
	if first := apply(wxr, nil); first.Outcomes["created"] != 2 || first.Published != 2 || first.MappedTermAssignments != 2 {
		t.Fatalf("bilingual apply did not publish both localized terms: %+v", first.Outcomes)
	}
	_, err = store.RegisterTaxonomyTerm(ctx, storage.TaxonomyTermInput{
		SiteID: site, TermID: term.ID, Kind: "category", Locale: "en", Label: "Coffee trails", Slug: "coffee-trails",
	})
	check(err)
	if replay := apply(wxr, nil); replay.Outcomes["unchanged"] != 2 || replay.MappedTermAssignments != 2 {
		t.Fatalf("term rename changed the existing import checkpoint: %+v", replay.Outcomes)
	}
	mapping.Taxonomies["category"].Locales["uk"]["ukrainian-category"] = enOnly.ID
	if invalid := apply(strings.Replace(wxr, "Нотатки про каву", "Uncommitted change", 1), importer.ErrUnreconciled); invalid.Outcomes["rejected"] != 1 ||
		invalid.Outcomes["unchanged"] != 1 || invalid.Published != 0 {
		t.Fatalf("unavailable localized term did not isolate the rejected draft: %+v", invalid.Outcomes)
	}
	for _, tc := range []struct {
		sourceID  int64
		locale    string
		slug      string
		canonical string
		title     string
	}{
		{17, "en", "coffee", "coffee-trails", "Coffee notes"},
		{18, "uk", "kava", "kava", "Нотатки про каву"},
	} {
		article := storage.WordPressContentID(site, sourceKey, tc.sourceID)
		status, err := store.ContentStatus(ctx, site, article)
		check(err)
		revision, err := store.GetRevision(ctx, article, kind, status.DraftRevision)
		check(err)
		if status.DraftRevision != 1 || status.PublishedRevision == nil || *status.PublishedRevision != 1 ||
			revision.Title != tc.title || !slices.Equal(revision.TermIDs, []uuid.UUID{term.ID}) {
			t.Fatalf("stable localized publication was changed by replay or conflict: %+v", status)
		}
		query := storage.ArchiveQuery{SiteID: site, HostID: host, Locale: tc.locale, Limit: 10}
		if tc.slug != tc.canonical {
			localized, items, err := store.PublicTaxonomy(ctx, query, "category", tc.slug)
			check(err)
			if localized.ID != term.ID || localized.Slug != tc.canonical || len(items) != 0 {
				t.Fatalf("historical address did not resolve directly for %s: %+v", tc.locale, localized)
			}
		}
		page, err := store.PublicTaxonomyPage(ctx, query, "category", tc.canonical)
		check(err)
		if page.Term.ID != term.ID || page.Term.Slug != tc.canonical || len(page.Items) != 1 || page.Items[0].ContentID != article ||
			len(page.Translations) != 2 || page.Translations[0].Slug != "coffee-trails" || page.Translations[1].Slug != "kava" {
			t.Fatalf("canonical archive membership or translations differ for %s: %+v", tc.locale, page)
		}
	}
}
