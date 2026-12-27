package app

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/docbundle"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

func TestPublicDocumentationAPIContract(t *testing.T) {
	engine, dsn := ManagedTestDatabase(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer store.Close()
	site, host, kind := uuid.New(), uuid.New(), uuid.New()
	withoutClosingSlash(t, store, site)
	actor, err := store.CreateSiteUser(ctx, site, "public-docs-api-operator", "fixture-verifier", storage.UserGrant{Role: "admin"}, true)
	must(err)
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "docs", Key: "article", Label: "Documentation"}))
	settings, err := store.ReadingSettings(ctx, site, host)
	must(err)
	settings.Locales = []storage.HomepageLocale{{Locale: "en"}, {Locale: "uk"}}
	_, err = store.SetReadingSettings(ctx, site, host, 0, settings)
	must(err)
	const topic = "get-started.first-article"
	const otherTopic = "get-started.backup"
	importTopic := func(release, id string, revision int64, locales ...string) storage.DocumentationImportReceipt {
		t.Helper()
		facts := strings.Repeat("a", 64)
		bundle := docbundle.Bundle{Format: docbundle.Format, Version: docbundle.Version, SoftwareRelease: release, DocsRevision: revision, SourceCommit: strings.Repeat("b", 40), RequiredLocales: []string{"en", "uk"}, Topics: []docbundle.Topic{{ID: topic, FactsSHA256: facts}, {ID: otherTopic, FactsSHA256: facts}}, Editions: []docbundle.Edition{}}
		for _, name := range []string{topic, otherTopic} {
			for _, locale := range bundle.RequiredLocales {
				text := "Published documentation"
				if revision > 1 {
					text = "UNPUBLISHED-CORRECTION"
				}
				body := `{"format":"pressprout.blocks","version":1,"blocks":[{"id":"00000000-0000-4000-8000-000000000001","type":"core.paragraph","version":1,"attrs":{"text":"` + text + `"}}]}`
				bundle.Editions = append(bundle.Editions, docbundle.Edition{TopicID: name, Locale: locale, Title: name, Body: json.RawMessage(body), FactsSHA256: facts, Status: docbundle.Approved})
			}
		}
		input := storage.DocumentationImportInput{SiteID: site, ActorID: actor, TypeID: kind, TopicID: id, Bundle: bundle, Locales: locales}
		plan, err := store.PlanDocumentationImport(ctx, input)
		must(err)
		receipt, err := store.ApplyDocumentationImport(ctx, input, uuid.New(), plan.PlanSHA256)
		must(err)
		return receipt
	}
	publish := func(entry storage.DocumentationImportDraft, path, visibility string, publicationHost uuid.UUID) {
		t.Helper()
		status, err := store.ContentStatus(ctx, site, entry.ContentID)
		must(err)
		_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: entry.ContentID, ActorID: actor, ExpectedVersion: status.Version}, HostID: publicationHost, Revision: entry.Revision, Path: path, Visibility: visibility})
		must(err)
	}
	first := importTopic("v0.1.0", topic, 1)
	var english storage.DocumentationImportDraft
	for _, entry := range first.Entries {
		path := "/uk/docs/v1/guide"
		if entry.Locale == "en" {
			english = entry
			path = "/docs/v1/guide"
		}
		publish(entry, path, "public", host)
	}
	second := importTopic("v0.2.0", topic, 1)
	for _, entry := range second.Entries {
		path := "/uk/docs/v2/guide"
		if entry.Locale == "en" {
			path = "/docs/v2/guide"
		}
		publish(entry, path, "public", host)
	}
	backup := importTopic("v0.1.0", otherTopic, 1, "en")
	publish(backup.Entries[0], "/docs/v1/backup", "public", host)
	development := importTopic("next", topic, 1, "en")
	publish(development.Entries[0], "/docs/next/guide", "public", host)
	hidden := importTopic("v9.0.0", topic, 1, "en")
	publish(hidden.Entries[0], "/private/guide", "private", host)
	remote := importTopic("v8.0.0", topic, 1, "en")
	publish(remote.Entries[0], "/remote/guide", "public", uuid.New())
	turnOnModules(t, store, builtinmodules.HeadlessAPI)
	handler, err := siteHandler(ctx, site, host, store, siteConfig{public: "https://docs.example", themesDir: t.TempDir()})
	must(err)
	request := func(method, path, tag string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "https://docs.example"+httpserver.ContentAPIPath+path, nil)
		if tag != "" {
			req.Header.Set("If-None-Match", tag)
		}
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, req)
		if out.Code != want {
			t.Fatalf("%s %s = %d: %s", method, path, out.Code, out.Body)
		}
		return out
	}
	logical := "/documentation/resolve?locale=en&software_release=v0.1.0&topic_id=" + topic
	initial := request("GET", logical, "", 200)
	tag := initial.Header().Get("ETag")
	markdown := request("GET", logical+"&format=markdown", "", 200)
	markdownTag := markdown.Header().Get("ETag")
	if !strings.Contains(markdown.Body.String(), "Software release: v0.1.0\n") || !strings.Contains(markdown.Body.String(), "Published documentation") || strings.Contains(markdown.Body.String(), "/v2/") {
		t.Fatal("Markdown omitted exact release context or mixed translations")
	}
	request("HEAD", logical+"&format=markdown", markdownTag, 304)
	if !strings.Contains(initial.Body.String(), `"software_release":"v0.1.0"`) || !strings.Contains(initial.Body.String(), "Published documentation") || strings.Contains(initial.Body.String(), "/v2/") {
		t.Fatal("logical resolve did not scope native translations to release/topic")
	}
	for _, key := range []string{"docs_revision", "bundle_digest", "facts_digest", "source_commit", "source_document", "override_paths"} {
		if strings.Contains(initial.Body.String(), key) {
			t.Fatalf("public detail claimed mutable import provenance %s", key)
		}
	}
	for _, method := range []string{"GET", "HEAD"} {
		request(method, logical, tag, 304)
	}
	importTopic("v0.1.0", topic, 2, "en")
	request("GET", logical, tag, 304)
	request("GET", logical+"&format=markdown", markdownTag, 304)
	publish(english, "/docs/v1/moved", "public", host)
	moved := request("GET", logical, tag, 200)
	if !strings.Contains(moved.Body.String(), "https://docs.example/docs/v1/moved") || strings.Contains(moved.Body.String(), "UNPUBLISHED-CORRECTION") {
		t.Fatal("logical identity changed publication authority after route move")
	}
	movedMarkdown := request("GET", logical+"&format=markdown", markdownTag, 200)
	if !strings.Contains(movedMarkdown.Body.String(), "(<https://docs.example/docs/v1/moved>)") || strings.Contains(movedMarkdown.Body.String(), "UNPUBLISHED") {
		t.Fatal("Markdown used a draft correction or stale canonical destination")
	}
	request("GET", "/content/resolve?path=%2Fdocs%2Fv1%2Fguide", "", 308)
	var releases struct {
		Items []struct {
			SoftwareRelease string `json:"software_release"`
			Development     bool   `json:"development"`
		} `json:"items"`
		Next string `json:"next_cursor"`
	}
	discovery := request("GET", "/documentation/releases?locale=en&limit=1", "", 200)
	must(json.Unmarshal(discovery.Body.Bytes(), &releases))
	if len(releases.Items) != 1 || releases.Items[0].SoftwareRelease != "next" || !releases.Items[0].Development || releases.Next == "" {
		t.Fatal("development release or lexical discovery order missing")
	}
	continued := request("GET", "/documentation/releases?locale=en&limit=1&after="+url.QueryEscape(releases.Next), "", 200)
	must(json.Unmarshal(continued.Body.Bytes(), &releases))
	if releases.Items[0].SoftwareRelease != "v0.1.0" {
		t.Fatal("release cursor order changed")
	}
	filtered := request("GET", "/content?locale=en&software_release=v0.1.0&limit=1", "", 200)
	var page struct {
		Items []struct {
			Documentation struct{ SoftwareRelease, TopicID string } `json:"documentation"`
		} `json:"items"`
		Next string `json:"next_cursor"`
	}
	must(json.Unmarshal(filtered.Body.Bytes(), &page))
	if len(page.Items) != 1 || !strings.Contains(filtered.Body.String(), `"software_release":"v0.1.0"`) || page.Next == "" {
		t.Fatal("pre-LIMIT release filter or cursor missing")
	}
	request("GET", "/content?locale=en&software_release=v0.2.0&after="+url.QueryEscape(page.Next), "", 400)
	exact := request("GET", "/content?locale=en&software_release=v0.1.0&topic_id="+topic, "", 200)
	if strings.Contains(exact.Body.String(), otherTopic) {
		t.Fatal("topic filter admitted another topic")
	}
	next := request("GET", "/documentation/resolve?locale=en&software_release=next&topic_id="+topic, "", 200)
	if !strings.Contains(next.Body.String(), `"development":true`) {
		t.Fatal("published next docs were not marked development")
	}
	for _, path := range []string{"/documentation/resolve?locale=en&software_release=latest&topic_id=" + topic, "/documentation/resolve?locale=en&software_release=v0.1.0", "/content?locale=en&topic_id=" + topic, "/documentation/releases?locale=en&software_release=v0.1.0"} {
		request("GET", path, "", 400)
	}
	request("GET", "/documentation/resolve?locale=en&software_release=v9.0.0&topic_id="+topic, "", 404)
	request("GET", "/documentation/resolve?locale=en&software_release=v9.0.0&topic_id="+topic+"&format=markdown", "", 404)
	request("GET", "/documentation/resolve?locale=en&software_release=v8.0.0&topic_id="+topic, "", 404)
	for _, entry := range second.Entries {
		if entry.Locale == "en" {
			status, err := store.ContentStatus(ctx, site, entry.ContentID)
			must(err)
			must(store.Unpublish(ctx, storage.PublicationChange{SiteID: site, ContentID: entry.ContentID, ActorID: actor, ExpectedVersion: status.Version}))
		}
	}
	request("GET", "/documentation/resolve?locale=en&software_release=v0.2.0&topic_id="+topic, "*", 404)
	request("GET", "/documentation/resolve?locale=en&software_release=v0.2.0&topic_id="+topic+"&format=markdown", "*", 404)
	discovery = request("GET", "/documentation/releases?locale=en", "", 200)
	if strings.Contains(discovery.Body.String(), "v0.2.0") {
		t.Fatal("withdrawn release remained discoverable in this locale")
	}
}
