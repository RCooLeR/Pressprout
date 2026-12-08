package storage

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/docbundle"
)

func TestPublicDocumentationContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	actor, err := store.CreateSiteUser(ctx, contractSite, "public-docs-operator", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	publicField, privateField := uuid.New(), uuid.New()
	definition := TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "documentation", Key: "article", Label: "Documentation", Fields: []FieldDefinition{{ID: publicField, Key: "public_note", Kind: "text", Public: true}, {ID: privateField, Key: "private_note", Kind: "text"}}}
	must(store.ProvisionType(ctx, definition))
	settings := defaultReadingSettings()
	settings.Locales = nil
	for _, locale := range docbundle.SupportedLocales() {
		settings.Locales = append(settings.Locales, HomepageLocale{Locale: locale})
	}
	settings.Locales = append(settings.Locales, HomepageLocale{Locale: "eo"})
	saved, err := store.SetReadingSettings(ctx, contractSite, contractHost, 0, settings)
	must(err)
	importTopic := func(release, topic string, revision int64, locales ...string) DocumentationImportReceipt {
		t.Helper()
		bundle := documentationTestBundle(revision)
		bundle.SoftwareRelease = release
		input := DocumentationImportInput{SiteID: contractSite, ActorID: actor, TypeID: contractType, Bundle: bundle, TopicID: topic, Locales: locales}
		plan, err := store.PlanDocumentationImport(ctx, input)
		must(err)
		receipt, err := store.ApplyDocumentationImport(ctx, input, uuid.New(), plan.PlanSHA256)
		must(err)
		return receipt
	}
	publish := func(entry DocumentationImportDraft, path, visibility string, host uuid.UUID) {
		t.Helper()
		status, err := store.ContentStatus(ctx, contractSite, entry.ContentID)
		must(err)
		_, err = store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: contractSite, ContentID: entry.ContentID, ActorID: actor, ExpectedVersion: status.Version}, HostID: host, Revision: entry.Revision, Path: path, Visibility: visibility})
		must(err)
	}
	first := importTopic("v0.1.0", documentationTopic, 1)
	var english DocumentationImportDraft
	for _, entry := range first.Entries {
		path := "/" + entry.Locale + "/v1/guide"
		if entry.Locale == "en" {
			path = "/v1/guide"
			selected, err := store.GetRevision(ctx, entry.ContentID, contractType, entry.Revision)
			must(err)
			visible, private := "Public documentation field", "PRIVATE-DOCUMENTATION-FIELD"
			updated, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: entry.ContentID, TypeID: contractType, EditorID: actor, ExpectedVersion: entry.Version, Title: selected.Title, Slug: selected.Slug, Body: selected.Body, Values: []FieldValue{{ID: uuid.New(), FieldID: publicField, Kind: "text", State: "scalar", Text: &visible}, {ID: uuid.New(), FieldID: privateField, Kind: "text", State: "scalar", Ordinal: 1, Text: &private}}})
			must(err)
			entry.Revision, entry.Version = updated.Revision, updated.Version
			english = entry
		}
		publish(entry, path, "public", contractHost)
	}
	// A native group member without a matching import binding is not a
	// release-aware translation, even when it is a public configured edition.
	unbound, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: actor, EditorID: actor, Locale: "eo", TranslationGroupID: english.TranslationGroupID, Title: "Unbound group member", Slug: "unbound", Body: []byte(`[]`)})
	must(err)
	publish(DocumentationImportDraft{ContentID: unbound.ContentID, Revision: unbound.Revision}, "/eo/unbound", "public", contractHost)
	second := importTopic("v0.2.0", documentationTopic, 1, "en", "uk")
	for _, entry := range second.Entries {
		path := "/" + entry.Locale + "/v2/guide"
		if entry.Locale == "en" {
			path = "/v2/guide"
		}
		publish(entry, path, "public", contractHost)
		if entry.TranslationGroupID == english.TranslationGroupID {
			t.Fatal("different releases reused a native group")
		}
	}
	development := importTopic("next", documentationTopic, 1, "en")
	publish(development.Entries[0], "/next/guide", "public", contractHost)
	hidden := importTopic("v9.0.0", documentationTopic, 1, "en")
	publish(hidden.Entries[0], "/hidden/guide", "private", contractHost)
	otherHost := importTopic("v8.0.0", documentationTopic, 1, "en")
	publish(otherHost.Entries[0], "/other-host/guide", "public", uuid.New())
	q := PublicContentQuery{SiteID: contractSite, HostID: contractHost, Locale: "en", Limit: 2}
	releases, err := store.ListPublicDocumentationReleases(ctx, q, "")
	must(err)
	if len(releases) != 2 || releases[0].SoftwareRelease != "next" || releases[1].SoftwareRelease != "v0.1.0" {
		t.Fatalf("release discovery order or visibility: %+v", releases)
	}
	releases, err = store.ListPublicDocumentationReleases(ctx, q, "v0.1.0")
	must(err)
	if len(releases) != 1 || releases[0].SoftwareRelease != "v0.2.0" {
		t.Fatal("release continuation included private/wrong-host bindings")
	}
	q.SoftwareRelease, q.TopicID = "v0.1.0", documentationTopic
	q.Limit = 1
	items, err := store.ListPublicContent(ctx, q)
	must(err)
	if len(items) != 1 || items[0].ContentID != english.ContentID || items[0].Documentation == nil || items[0].Documentation.SoftwareRelease != "v0.1.0" {
		t.Fatal("release filter was applied after LIMIT or lost identity")
	}
	_, before, err := store.ResolvePublicDocumentation(ctx, q)
	must(err)
	if len(before.Alternates) != 30 || slices.ContainsFunc(before.Alternates, func(a LanguageAlternate) bool { return a.Locale == "eo" || strings.Contains(a.Path, "/v2/") }) {
		t.Fatal("release-aware translations trusted group membership without binding")
	}
	if before.Fields["public_note"] == nil || before.Fields["private_note"] != nil {
		t.Fatal("logical resolve skipped public field projection")
	}
	for _, locale := range docbundle.SupportedLocales() {
		q.Locale = locale
		_, page, err := store.ResolvePublicDocumentation(ctx, q)
		must(err)
		if page.Locale != locale || page.Documentation.TopicID != documentationTopic {
			t.Fatal("logical identity lost a supported locale")
		}
	}
	q.Locale = "en"
	importTopic("v0.1.0", documentationTopic, 2, "en")
	_, after, err := store.ResolvePublicDocumentation(ctx, q)
	must(err)
	if after.Revision != before.Revision || string(after.Body) != string(before.Body) {
		t.Fatal("unpublished correction changed public documentation")
	}
	publish(english, "/v1/moved", "public", contractHost)
	_, after, err = store.ResolvePublicDocumentation(ctx, q)
	must(err)
	if after.Path != "/v1/moved" {
		t.Fatal("logical resolve did not follow canonical move")
	}
	definition.Fields[0].Public = false
	definition.Fields[1].Public = true
	_, err = store.UpdateTypeSchema(ctx, definition, 1)
	must(err)
	_, after, err = store.ResolvePublicDocumentation(ctx, q)
	must(err)
	if len(after.Fields) != 0 {
		t.Fatal("logical resolve ignored retained/current field intersection")
	}
	q.Namespace, q.TypeKey = "core", "post"
	items, err = store.ListPublicContent(ctx, q)
	must(err)
	if len(items) != 0 {
		t.Fatal("release filter bypassed exact content type filter")
	}
	q.Namespace, q.TypeKey = "", ""
	// Purged imports leave an identity tombstone, not a public document.
	removed := importTopic("v0.1.0", documentationOtherTopic, 2, "en").Entries[0]
	publish(removed, "/v1/remove", "public", contractHost)
	status, err := store.ContentStatus(ctx, contractSite, removed.ContentID)
	must(err)
	trashed, err := store.Trash(ctx, PublicationChange{SiteID: contractSite, ContentID: removed.ContentID, ActorID: actor, ExpectedVersion: status.Version})
	must(err)
	_, err = store.PurgeTrashedContent(ctx, PurgeContentInput{SiteID: contractSite, ContentID: removed.ContentID, ActorID: actor, ExpectedVersion: trashed.Version})
	must(err)
	q.TopicID = documentationOtherTopic
	if _, _, err = store.ResolvePublicDocumentation(ctx, q); !errors.Is(err, ErrNotFound) {
		t.Fatal("purged binding remained resolvable")
	}
	q.TopicID = documentationTopic
	saved.Locales = slices.DeleteFunc(saved.Locales, func(entry HomepageLocale) bool { return entry.Locale == "ar" })
	_, err = store.SetReadingSettings(ctx, contractSite, contractHost, saved.Version, saved)
	must(err)
	_, after, err = store.ResolvePublicDocumentation(ctx, q)
	must(err)
	if slices.ContainsFunc(after.Alternates, func(a LanguageAlternate) bool { return a.Locale == "ar" }) {
		t.Fatal("removed host locale remained a docs translation")
	}
	q.Locale = "ar"
	if _, _, err = store.ResolvePublicDocumentation(ctx, q); !errors.Is(err, ErrNotFound) {
		t.Fatal("removed locale remained resolvable")
	}
	q.Locale = "en"
	for _, entry := range second.Entries {
		if entry.Locale == "en" {
			status, err := store.ContentStatus(ctx, contractSite, entry.ContentID)
			must(err)
			must(store.Unpublish(ctx, PublicationChange{SiteID: contractSite, ContentID: entry.ContentID, ActorID: actor, ExpectedVersion: status.Version}))
		}
	}
	q.SoftwareRelease = "v0.2.0"
	if _, _, err = store.ResolvePublicDocumentation(ctx, q); !errors.Is(err, ErrNotFound) {
		t.Fatal("withdrawn release edition remained resolvable")
	}
	q.SoftwareRelease = "v0.1.0"
	q.HostID = uuid.New()
	if _, _, err = store.ResolvePublicDocumentation(ctx, q); !errors.Is(err, ErrNotFound) {
		t.Fatal("documentation escaped publication host")
	}
	must(store.VerifyDocumentationImports(ctx))
}

func TestPublicDocumentationRestored(t *testing.T) {
	ctx, store, _, _ := contractStore(t, true)
	if err := store.VerifyDocumentationImports(ctx); err != nil {
		t.Fatal(err)
	}
	q := PublicContentQuery{SiteID: contractSite, HostID: contractHost, Locale: "en", Limit: 1, SoftwareRelease: "v0.1.0", TopicID: documentationTopic}
	_, page, err := store.ResolvePublicDocumentation(ctx, q)
	if err != nil || page.Path != "/v1/moved" || page.Documentation == nil || strings.Contains(string(page.Body), "Source detail 2") {
		t.Fatalf("restore changed logical identity or exposed unselected correction: %v", err)
	}
	q.TopicID = documentationOtherTopic
	if _, _, err = store.ResolvePublicDocumentation(ctx, q); !errors.Is(err, ErrNotFound) {
		t.Fatal("restore resurrected a purged documentation binding")
	}
	q.TopicID = documentationTopic
	q.SoftwareRelease = "v9.0.0"
	if _, _, err = store.ResolvePublicDocumentation(ctx, q); !errors.Is(err, ErrNotFound) {
		t.Fatal("restore exposed private documentation")
	}
}
