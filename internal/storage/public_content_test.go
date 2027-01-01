package storage

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/password"
)

func TestPublicContentContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, kind, privateKind := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	publicField, privateField := uuid.New(), uuid.New()
	def := TypeDefinition{SiteID: site, TypeID: kind, Namespace: "Library/Team", Key: "Guide Part", Label: "Guide", Fields: []FieldDefinition{{ID: publicField, Key: "subtitle", Kind: "text", Public: true}, {ID: privateField, Key: "secret", Kind: "text"}}}
	must(store.ProvisionType(ctx, def))
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: privateKind, Namespace: "library", Key: "private", Label: "Private registry label"}))
	actor, err := store.CreateSiteUser(ctx, site, "content-api-operator", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	settings := defaultReadingSettings()
	settings.Locales = append(settings.Locales, HomepageLocale{Locale: "uk"}, HomepageLocale{Locale: "ar"})
	saved, err := store.SetReadingSettings(ctx, site, host, 0, settings)
	must(err)
	image := registerEditorialTestMedia(t, ctx, store, site, uuid.Nil, "Original private image", "image/jpeg")
	rendition := FeaturedRendition{Checksum: strings.Repeat("b", 64), Size: 212, Width: 18, Height: 9, MediaType: "image/jpeg"}
	must(store.SetInlineRendition(ctx, site, image.ID, &rendition))
	visible, secret := "Pinned public value", "PRIVATE-FIELD-PAYLOAD"
	values := []FieldValue{{ID: uuid.New(), FieldID: publicField, Kind: "text", State: "scalar", Text: &visible}, {ID: uuid.New(), FieldID: privateField, Kind: "text", State: "scalar", Ordinal: 1, Text: &secret}}
	translationGroup := uuid.Nil
	makeItem := func(typ uuid.UUID, locale, path, visibility string, publicationHost uuid.UUID) Snapshot {
		t.Helper()
		input := CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: locale, Title: "Public title", Slug: uuid.NewString(), Body: []byte(`[]`)}
		if typ == kind {
			input.Values = values
			input.Body = inlineImageBody(image.ID)
			if locale != "en" {
				input.TranslationGroupID = translationGroup
			}
		}
		draft, err := store.CreateDraft(ctx, input)
		must(err)
		if visibility != "draft" {
			_, err = store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version}, HostID: publicationHost, Revision: draft.Revision, Path: path, Visibility: visibility})
			must(err)
		}
		return draft
	}
	first := makeItem(kind, "en", "/guide", "public", host)
	translationGroup = first.TranslationGroupID
	_ = makeItem(kind, "uk", "/uk/guide", "public", host)
	_ = makeItem(kind, "ar", "/ar/guide", "public", host)
	_ = makeItem(kind, "en", "/unpublished", "draft", host)
	protected := makeItem(privateKind, "en", "/private", "private", host)
	_ = makeItem(kind, "en", "/other-host", "public", uuid.New())
	verifier, err := password.NewVerifier("fixture article password")
	must(err)
	must(store.SetArticlePassword(ctx, PublicationChange{SiteID: site, ContentID: protected.ContentID, ActorID: actor, ExpectedVersion: protected.Version + 1}, verifier))
	q := PublicContentQuery{SiteID: site, HostID: host, Locale: "en", Limit: 2}
	types, err := store.ListPublicContentTypes(ctx, q, uuid.Nil)
	must(err)
	if len(types) != 1 || types[0].ID != kind {
		t.Fatal("type discovery exposed a private-only or wrong-host type")
	}
	items, err := store.ListPublicContent(ctx, q)
	must(err)
	if len(items) != 1 || items[0].ContentID != first.ContentID || items[0].Type.Key != def.Key {
		t.Fatal("listing escaped public locale/host scope")
	}
	_, page, err := store.ReadPublicContent(ctx, site, host, "/guide")
	must(err)
	if page.Fields["secret"] != nil || page.Fields["subtitle"].Value != visible || len(page.InlineImages) != 1 {
		t.Fatal("public detail did not use approved fields/media")
	}
	saved.Locales = []HomepageLocale{{Locale: "en"}, {Locale: "uk"}}
	saved, err = store.SetReadingSettings(ctx, site, host, saved.Version, saved)
	must(err)
	_, page, err = store.ReadPublicContent(ctx, site, host, "/guide")
	must(err)
	for _, alternate := range page.Alternates {
		if alternate.Locale == "ar" {
			t.Fatal("detail exposed an unconfigured translation")
		}
	}
	later, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: first.ContentID, TypeID: kind, EditorID: actor, ExpectedVersion: first.Version + 1, Title: "PRIVATE-DRAFT-TITLE", Slug: "guide", Body: []byte(`[]`), Values: values})
	must(err)
	_, page, err = store.ReadPublicContent(ctx, site, host, "/guide")
	must(err)
	if page.Title == "PRIVATE-DRAFT-TITLE" || page.Revision != first.Revision {
		t.Fatal("detail read the editable draft")
	}
	def.Fields[0].Public = false
	def.Fields[1].Public = true
	_, err = store.UpdateTypeSchema(ctx, def, 1)
	must(err)
	_, page, err = store.ReadPublicContent(ctx, site, host, "/guide")
	must(err)
	if len(page.Fields) != 0 {
		t.Fatal("retained/current schema intersection leaked revoked or historically private fields")
	}
	must(store.SetInlineRendition(ctx, site, image.ID, nil))
	_, page, err = store.ReadPublicContent(ctx, site, host, "/guide")
	must(err)
	if len(page.InlineImages) != 0 {
		t.Fatal("revoked rendition remained eligible")
	}
	for _, path := range []string{"/private", "/unpublished", "/other-host"} {
		if _, _, err = store.ReadPublicContent(ctx, site, host, path); !errors.Is(err, ErrNotFound) {
			t.Fatalf("ineligible detail %s: %v", path, err)
		}
	}
	must(store.Unpublish(ctx, PublicationChange{SiteID: site, ContentID: first.ContentID, ActorID: actor, ExpectedVersion: later.Version}))
	if _, _, err = store.ReadPublicContent(ctx, site, host, "/guide"); !errors.Is(err, ErrNotFound) {
		t.Fatal("withdrawn detail remained public")
	}
	q.Locale = "uk"
	q.Namespace = def.Namespace
	q.TypeKey = def.Key
	items, err = store.ListPublicContent(ctx, q)
	must(err)
	if len(items) != 1 {
		t.Fatal("exact type filter lost publication")
	}
	ukUpdated := items[0].UpdatedAt
	qSince := q
	qSince.UpdatedSince = ukUpdated
	items, err = store.ListPublicContent(ctx, qSince)
	must(err)
	if len(items) != 1 {
		t.Fatalf("inclusive updated_since missed publication updated at %v", ukUpdated)
	}
	qSince.UpdatedSince = ukUpdated.Add(time.Second)
	items, err = store.ListPublicContent(ctx, qSince)
	must(err)
	if len(items) != 0 {
		t.Fatalf("future updated_since returned %d stale publications", len(items))
	}
	if _, err = store.ListPublicContentTypes(ctx, qSince, uuid.Nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("ListPublicContentTypes accepted updated_since: %v", err)
	}
	saved.Locales = []HomepageLocale{{Locale: "en"}}
	_, err = store.SetReadingSettings(ctx, site, host, saved.Version, saved)
	must(err)
	if _, err = store.ListPublicContent(ctx, q); !errors.Is(err, ErrNotFound) {
		t.Fatal("removed language remained listable")
	}
	if _, _, err = store.ReadPublicContent(ctx, site, host, "/uk/guide"); !errors.Is(err, ErrNotFound) {
		t.Fatal("removed language remained resolvable")
	}
}
