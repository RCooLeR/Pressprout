package storage

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/google/uuid"
)

func TestPreviewContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	now := time.Now().UTC().Truncate(time.Microsecond)
	publicField, privateField := uuid.New(), uuid.New()
	def := TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "resource", Label: "Preview resource",
		Fields: []FieldDefinition{
			{ID: publicField, Key: "subtitle", Kind: "text", Public: true, TextEditor: "html_source"},
			{ID: privateField, Key: "internal", Kind: "text"},
		}}
	if err := store.ProvisionType(ctx, def); err != nil {
		t.Fatal(err)
	}
	values := func(public, private string) []FieldValue {
		return []FieldValue{
			{ID: uuid.New(), FieldID: publicField, Kind: "text", State: "scalar", Text: &public},
			{ID: uuid.New(), FieldID: privateField, Kind: "text", State: "scalar", Text: &private, Ordinal: 1},
		}
	}
	cover := registerEditorialTestMedia(t, ctx, store, contractSite, uuid.Nil, "issued.png", "image/png")
	laterCover := registerEditorialTestMedia(t, ctx, store, contractSite, uuid.Nil, "later.png", "image/png")
	rendition := FeaturedRendition{Checksum: strings.Repeat("d", 64), Size: 128, Width: 16, Height: 8, MediaType: "image/jpeg"}
	for _, version := range []uuid.UUID{cover.ID, laterCover.ID} {
		if err := store.SetFeaturedRendition(ctx, contractSite, version, &rendition); err != nil {
			t.Fatal(err)
		}
		if err := store.SetInlineRendition(ctx, contractSite, version, &rendition); err != nil {
			t.Fatal(err)
		}
	}
	first, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: contractSite, TypeID: contractType, ContentID: contractContent,
		OwnerID: contractActor, EditorID: contractActor, Locale: "uk", Title: "First draft", Slug: "draft",
		LayoutKey: "feature",
		Body:      inlineImageBody(cover.ID),
		Values:    values("Pinned subtitle", "Confidential note"), FeaturedImageVersionID: &cover.ID, CanSelectPrivateMedia: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	user, err := store.CreateSiteUser(ctx, contractSite, "preview-user", "preview-fixture", UserGrant{
		Role: "translator", Locale: "en",
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	session := [32]byte{1}
	if err := store.CreateUserSession(ctx, contractSite, user, 1, session, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PreviewTarget(ctx, contractSite, session, contractContent, 1, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("English translator opened Ukrainian draft: %v", err)
	}
	if err := store.ChangeSiteUserGrant(ctx, contractSite, "preview-user", UserGrant{
		Role: "translator", Locale: "uk",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateUserSession(ctx, contractSite, user, 2, session, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PreviewTarget(ctx, contractSite, session, contractContent, 2, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("resolved a revision that does not exist: %v", err)
	}
	target, err := store.PreviewTarget(ctx, contractSite, session, contractContent, 1, now)
	if err != nil || target.Locale != "uk" || target.User.UserID != user {
		t.Fatalf("unexpected preview target %+v, %v", target, err)
	}

	theme := &ThemeReference{ID: "fixture.theme", Version: "1.0.0", Digest: strings.Repeat("a", 64)}
	pinned := SiteProfile{SiteTitle: "Українське видання", Tagline: "Перший підпис"}
	reading := ReadingSettings{DefaultLocale: "en", Locales: []HomepageLocale{
		{Locale: "en", SiteProfile: SiteProfile{SiteTitle: "English edition"}},
		{Locale: "uk", SiteProfile: pinned},
	}}
	reading, err = store.SetReadingSettings(ctx, contractSite, first.GardenID, 0, reading)
	if err != nil {
		t.Fatal(err)
	}
	grant := PreviewGrant{
		ID: uuid.New(), SiteID: contractSite, HostID: contractHost, ContentID: contractContent, SessionDigest: session,
		TokenDigest: [32]byte{2}, Revision: 1, ExpiresAt: now.Add(time.Minute), Theme: theme, ThemeGeneration: 3,
	}
	if err := store.CreatePreview(ctx, grant, now); err != nil {
		t.Fatal(err)
	}
	reading.Locales[1].SiteProfile = SiteProfile{}
	if _, err := store.SetReadingSettings(ctx, contractSite, first.GardenID, reading.Version, reading); err != nil {
		t.Fatal(err)
	}
	unconfigured := grant
	unconfigured.ID, unconfigured.TokenDigest = uuid.New(), [32]byte{4}
	if err := store.CreatePreview(ctx, unconfigured, now); err != nil {
		t.Fatal(err)
	}
	if page, err := store.PreviewPage(ctx, contractSite, contractHost, unconfigured.TokenDigest, now); err != nil || page.SiteProfile != (SiteProfile{}) {
		t.Fatalf("a fresh Ukrainian preview inherited the English profile: %+v, %v", page.SiteProfile, err)
	}
	settings := content.SiteSEO{TitlePattern: "{title} | Preview site"}
	if _, err := store.SetSiteSEOSettings(ctx, contractSite, 0, settings); err != nil {
		t.Fatal(err)
	}
	empty := ""
	saved, err := store.SaveDraft(ctx, SaveDraftInput{
		ContentID: contractContent, TypeID: contractType, EditorID: user, ExpectedVersion: first.Version,
		Title: "Second draft", Slug: "draft", LayoutKey: &empty, Body: inlineImageBody(laterCover.ID),
		Values: values("Later subtitle", "Confidential edit"), FeaturedImageVersionID: &laterCover.ID, CanSelectPrivateMedia: true,
	})
	if err != nil || saved.LayoutKey != "" {
		t.Fatalf("explicit empty key did not clear the draft layout: %v", err)
	}
	page, err := store.PreviewPage(ctx, contractSite, contractHost, grant.TokenDigest, now)
	if err != nil || page.Revision != 1 || page.Title != "First draft" || page.TypeKey != "resource" || page.LayoutKey != first.LayoutKey ||
		!bytes.Equal(page.Body, first.Body) || page.Locale != "uk" ||
		page.Theme == nil || *page.Theme != *theme || page.ThemeGeneration != 3 || !page.SEOSettings.Equal(settings) || page.SiteProfile != pinned {
		t.Fatalf("preview lost its exact snapshot: %+v, %v", page, err)
	}
	if len(page.Fields) != 1 || page.Fields["subtitle"] == nil || page.Fields["subtitle"].Value != "Pinned subtitle" || !page.Fields["subtitle"].RichText {
		t.Fatal("signed preview did not expose only the pinned public field")
	}
	if page.FeaturedImage == nil || page.FeaturedImage.VersionID != cover.ID || page.FeaturedImage.Rendition != rendition {
		t.Fatal("signed preview did not resolve the approved rendition pinned by the granted revision")
	}
	if len(page.InlineImages) != 1 || page.InlineImages[cover.ID] != rendition {
		t.Fatal("signed preview did not include the approved inline image pinned by the granted revision")
	}
	asset, err := store.PreviewFeaturedRendition(ctx, contractSite, grant.TokenDigest, cover.ID, now)
	if err != nil || asset.ContentID != contractContent || asset.Locale != "uk" ||
		asset.User.UserID != user || !asset.User.Access().Item(CapPreview, TargetFor(asset.GardenID, asset.Locale, asset.TypeID, asset.OwnerID)) || asset.Rendition != rendition {
		t.Fatalf("featured image lookup did not return the pinned rendition and scoped user: %+v, %v", asset, err)
	}
	inline, err := store.PreviewInlineRendition(ctx, contractSite, grant.TokenDigest, cover.ID, now)
	if err != nil || inline.ContentID != asset.ContentID || inline.Locale != asset.Locale || inline.Rendition != asset.Rendition || inline.User.UserID != asset.User.UserID || !inline.User.Access().Equal(asset.User.Access()) {
		t.Fatalf("inline lookup lost the exact grant and scope: %+v, %v", inline, err)
	}
	for _, tc := range []struct {
		name    string
		site    uuid.UUID
		digest  [32]byte
		version uuid.UUID
		at      time.Time
	}{
		{"later revision", contractSite, grant.TokenDigest, laterCover.ID, now},
		{"foreign site", uuid.New(), grant.TokenDigest, cover.ID, now},
		{"wrong token", contractSite, [32]byte{7}, cover.ID, now},
		{"expired grant", contractSite, grant.TokenDigest, cover.ID, grant.ExpiresAt},
	} {
		if _, err := store.PreviewFeaturedRendition(ctx, tc.site, tc.digest, tc.version, tc.at); !errors.Is(err, ErrNotFound) {
			t.Fatalf("featured image lookup accepted %s: %v", tc.name, err)
		}
		if _, err := store.PreviewInlineRendition(ctx, tc.site, tc.digest, tc.version, tc.at); !errors.Is(err, ErrNotFound) {
			t.Fatalf("inline image lookup accepted %s: %v", tc.name, err)
		}
	}
	if err := store.SetInlineRendition(ctx, contractSite, cover.ID, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PreviewInlineRendition(ctx, contractSite, grant.TokenDigest, cover.ID, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("inline lookup returned a withdrawn rendition despite remaining cover approval: %v", err)
	}
	if _, err := store.PreviewFeaturedRendition(ctx, contractSite, grant.TokenDigest, cover.ID, now); err != nil {
		t.Fatalf("inline withdrawal revoked an independent cover approval: %v", err)
	}
	if err := store.SetFeaturedRendition(ctx, contractSite, cover.ID, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PreviewFeaturedRendition(ctx, contractSite, grant.TokenDigest, cover.ID, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("featured image lookup returned a withdrawn rendition: %v", err)
	}
	page, err = store.PreviewPage(ctx, contractSite, contractHost, grant.TokenDigest, now)
	if err != nil || page.FeaturedImage != nil {
		t.Fatalf("signed preview resolved a revoked rendition despite the unrelated approval: %v", err)
	}
	if err := store.SetFeaturedRendition(ctx, contractSite, cover.ID, &rendition); err != nil {
		t.Fatal(err)
	}
	def.Fields[0].TextEditor = "textarea"
	if version, err := store.UpdateTypeSchema(ctx, def, 1); err != nil || version != 2 {
		t.Fatalf("update preview text editor returned version %d, %v", version, err)
	}
	page, err = store.PreviewPage(ctx, contractSite, contractHost, grant.TokenDigest, now)
	if err != nil || page.Fields["subtitle"] == nil || page.Fields["subtitle"].RichText ||
		page.Fields["subtitle"].Value != "Pinned subtitle" || page.Revision != 1 {
		t.Fatalf("preview kept outdated rich rendering permission: %v", err)
	}
	def.Fields[0].Public, def.Fields[1].Public = false, true
	if version, err := store.UpdateTypeSchema(ctx, def, 2); err != nil || version != 3 {
		t.Fatalf("changing preview disclosure policy returned version %d, %v", version, err)
	}
	page, err = store.PreviewPage(ctx, contractSite, contractHost, grant.TokenDigest, now)
	if err != nil || len(page.Fields) != 0 || page.Revision != 1 {
		t.Fatalf("updated policy exposed a revoked field or a historically private value: %v", err)
	}
	if _, err := store.PreviewPage(ctx, uuid.New(), contractHost, grant.TokenDigest, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("preview crossed its site boundary: %v", err)
	}
	if _, err := store.PreviewPage(ctx, contractSite, contractHost, grant.TokenDigest, grant.ExpiresAt); !errors.Is(err, ErrNotFound) {
		t.Fatalf("preview stayed available at expiry: %v", err)
	}
	for _, check := range []struct {
		digest [32]byte
		at     time.Time
		count  int
	}{{session, now, 2}, {session, grant.ExpiresAt, 0}, {[32]byte{9}, now, 0}} {
		items, err := store.ListPreviews(ctx, contractSite, check.digest, contractContent, check.at)
		if err != nil || len(items) != check.count {
			t.Fatalf("preview list count %d want %d: %v", len(items), check.count, err)
		}
		for _, item := range items {
			if item.Revision != grant.Revision || item.ThemeID != theme.ID || item.ThemeVersion != theme.Version || item.FlexibleRowID != nil {
				t.Fatalf("wrong preview metadata: %+v", item)
			}
		}
	}
	if err := store.RevokePreview(ctx, contractSite, [32]byte{9}, contractContent, grant.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PreviewPage(ctx, contractSite, contractHost, grant.TokenDigest, now); err != nil {
		t.Fatalf("another session could revoke the preview: %v", err)
	}
	if err := store.RevokePreview(ctx, contractSite, session, contractContent, grant.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PreviewPage(ctx, contractSite, contractHost, grant.TokenDigest, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoked preview stayed available: %v", err)
	}
	if items, err := store.ListPreviews(ctx, contractSite, session, contractContent, now); err != nil || len(items) != 1 || items[0].ID != unconfigured.ID {
		t.Fatalf("other preview missing after revoke: %v", err)
	}
	if _, err := store.PreviewPage(ctx, contractSite, contractHost, unconfigured.TokenDigest, now); err != nil {
		t.Fatalf("other preview no longer opens: %v", err)
	}
	if err := store.CreatePreview(ctx, grant, now); err != nil {
		t.Fatal(err)
	}
	change := PublicationChange{SiteID: contractSite, ContentID: contractContent, ActorID: contractActor, ExpectedVersion: saved.Version}
	trashed, err := store.Trash(ctx, change)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.PreviewTarget(ctx, contractSite, session, contractContent, 1, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("preview resolved a trashed target: %v", err)
	}
	if err := store.CreatePreview(ctx, grant, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("preview authorized before trash could issue after it: %v", err)
	}
	change.ExpectedVersion = trashed.Version
	if _, err := store.RestoreTrash(ctx, change); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PreviewPage(ctx, contractSite, contractHost, grant.TokenDigest, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("restoring content revived a preview grant: %v", err)
	}
	grant.ID, grant.TokenDigest = uuid.New(), [32]byte{3}
	if err := store.CreatePreview(ctx, grant, now); err != nil {
		t.Fatalf("could not issue a fresh grant after restore: %v", err)
	}
	if err := store.RecoverSiteUser(ctx, contractSite, "preview-user", "new-preview-fixture"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PreviewPage(ctx, contractSite, contractHost, grant.TokenDigest, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("password recovery left preview available: %v", err)
	}
	if _, err := store.PreviewFeaturedRendition(ctx, contractSite, grant.TokenDigest, cover.ID, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("password recovery left preview rendition available: %v", err)
	}
	if err := store.CreatePreview(ctx, grant, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stale session issued a fresh preview: %v", err)
	}
}
