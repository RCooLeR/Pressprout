package storage

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

// TestEditorSearchTargetsPreviewContract verifies F6 (Desk draft field search
// without leaking private fields to public search), F8 (target_types reference
// validation & multi-type list filtering), F30 (numeric min/max persistence),
// and F17 (preview unpublished-link notice collection) across all 3 SQL engines.
func TestEditorSearchTargetsPreviewContract(t *testing.T) {
	ctx, store, engine, _ := contractStore(t, false)
	now := time.Date(2026, 12, 26, 8, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return now }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("[%s] %v", engine, err)
		}
	}

	installed, err := store.InstallSite(ctx, "f6-admin", "fixture-verifier", builtinmodules.Defaults())
	must(err)
	site := installed.SiteID
	adminCred, err := store.SiteUserCredential(ctx, site, "f6-admin")
	must(err)
	adminID := adminCred.UserID
	sess := [32]byte{1, 2, 3}
	must(store.CreateUserSession(ctx, site, adminID, 1, sess, now.Add(time.Hour)))

	// Create 2 content types: "news" (target) and "brief" (disallowed target) plus "report" (source).
	newsType := uuid.New()
	must(store.ProvisionType(ctx, TypeDefinition{
		SiteID: site, TypeID: newsType, Namespace: "contract", Key: "news", Label: "News",
	}))
	briefType := uuid.New()
	must(store.ProvisionType(ctx, TypeDefinition{
		SiteID: site, TypeID: briefType, Namespace: "contract", Key: "brief", Label: "Brief",
	}))

	targetNewsOnly, err := NewFieldTargetTypes([]string{"news"})
	must(err)
	privNoteField := uuid.New()
	richField := uuid.New()
	minutesField := uuid.New()
	relatedField := uuid.New()
	reportType := uuid.New()
	must(store.ProvisionType(ctx, TypeDefinition{
		SiteID: site, TypeID: reportType, Namespace: "contract", Key: "report", Label: "Report",
		Fields: []FieldDefinition{
			{ID: privNoteField, Key: "internal_note", Kind: "text", Visibility: FieldVisibilityPrivate},
			{ID: richField, Key: "rich_summary", Kind: "text", TextEditor: "html_source", Visibility: FieldVisibilityPrivate},
			{ID: minutesField, Key: "reading_minutes", Kind: "integer", MinValue: "1", MaxValue: "60", Visibility: FieldVisibilityPublicAPI},
			{ID: relatedField, Key: "related_news", Kind: "reference", ReferenceEditor: "article", ReferenceList: true, TargetTypes: targetNewsOnly, Visibility: FieldVisibilityPublicAPI},
		},
	}))

	emptyBody := json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[]}`)

	// Seed one published news item, one draft news item, and one page item.
	pubNews, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, ContentID: uuid.New(), TypeID: newsType, Locale: "en",
		OwnerID: adminID, EditorID: adminID, Title: "Published News Item", Slug: "pub-news", Body: emptyBody,
	})
	must(err)
	_, err = store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: site, ContentID: pubNews.ContentID, ActorID: adminID, ExpectedVersion: pubNews.Version},
		HostID:            installed.HostID, Revision: pubNews.Revision, Path: "/news/pub", Visibility: "public",
	})
	must(err)

	draftNews, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, ContentID: uuid.New(), TypeID: newsType, Locale: "en",
		OwnerID: adminID, EditorID: adminID, Title: "Upcoming Draft News", Slug: "draft-news", Body: emptyBody,
	})
	must(err)

	otherPage, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, ContentID: uuid.New(), TypeID: briefType, Locale: "en",
		OwnerID: adminID, EditorID: adminID, Title: "Company About Page", Slug: "about", Body: emptyBody,
	})
	must(err)

	// F8: Referencing a "page" in a target_types=["news"] field MUST be refused!
	badRef := otherPage.ContentID
	if _, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, ContentID: uuid.New(), TypeID: reportType, Locale: "en",
		OwnerID: adminID, EditorID: adminID, Title: "Bad Ref Report", Slug: "bad-ref", Body: emptyBody,
		Values: []FieldValue{{ID: uuid.New(), FieldID: relatedField, Kind: "reference", State: "scalar", Ordinal: 0, Reference: &badRef}},
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("[%s] referencing page in news-only field returned %v, want ErrInvalid", engine, err)
	}

	// F30: Numeric bound violation on CreateDraft MUST be refused!
	zeroMin := int64(0)
	if _, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, ContentID: uuid.New(), TypeID: reportType, Locale: "en",
		OwnerID: adminID, EditorID: adminID, Title: "Bad Minutes Report", Slug: "bad-min", Body: emptyBody,
		Values: []FieldValue{{ID: uuid.New(), FieldID: minutesField, Kind: "integer", State: "scalar", Ordinal: 0, Integer: &zeroMin}},
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("[%s] reading_minutes=0 returned %v, want ErrInvalid", engine, err)
	}

	// Create valid Report with private text, HTML text, valid minutes, and 2 news refs (1 published, 1 draft).
	privText := "Confidential zebra telemetry"
	richText := "<p>Highlight <strong>cobalt</strong> milestone</p>"
	validMin := int64(12)
	ref1, ref2 := pubNews.ContentID, draftNews.ContentID
	report, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, ContentID: uuid.New(), TypeID: reportType, Locale: "en",
		OwnerID: adminID, EditorID: adminID, Title: "Annual Report", Slug: "annual-report", Body: emptyBody,
		Values: []FieldValue{
			{ID: uuid.New(), FieldID: privNoteField, Kind: "text", State: "scalar", Ordinal: 0, Text: &privText},
			{ID: uuid.New(), FieldID: richField, Kind: "text", State: "scalar", Ordinal: 1, Text: &richText},
			{ID: uuid.New(), FieldID: minutesField, Kind: "integer", State: "scalar", Ordinal: 2, Integer: &validMin},
			{ID: uuid.New(), FieldID: relatedField, Kind: "reference", State: "scalar", Ordinal: 3, Reference: &ref1},
			{ID: uuid.New(), FieldID: relatedField, Kind: "reference", State: "scalar", Ordinal: 4, Reference: &ref2},
		},
	})
	must(err)

	// F6: Desk editorial search finds BOTH private plain text AND stripped rich HTML field text!
	scope := EditorialScope{SiteID: site, Reach: EverythingReach()}
	hitsPlain, err := store.SearchEditorial(ctx, scope, uuid.Nil, 10, "zebra")
	must(err)
	if len(hitsPlain) != 1 || hitsPlain[0].ContentID != report.ContentID {
		t.Fatalf("[%s] SearchEditorial(zebra) = %+v, want report", engine, hitsPlain)
	}
	hitsRich, err := store.SearchEditorial(ctx, scope, uuid.Nil, 10, "cobalt")
	must(err)
	if len(hitsRich) != 1 || hitsRich[0].ContentID != report.ContentID {
		t.Fatalf("[%s] SearchEditorial(cobalt) = %+v, want report", engine, hitsRich)
	}

	// F6 SECURITY CHECK: Publishing the report MUST NOT leak private field text into public search!
	_, err = store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: site, ContentID: report.ContentID, ActorID: adminID, ExpectedVersion: report.Version},
		HostID:            installed.HostID, Revision: report.Revision, Path: "/reports/annual", Visibility: "public",
	})
	must(err)
	pubHits, err := store.SearchPublished(ctx, ArchiveQuery{SiteID: site, HostID: installed.HostID, Locale: "en", Limit: 10}, "zebra")
	must(err)
	if len(pubHits) != 0 {
		t.Fatalf("[%s] private draft field leaked into public search: %+v", engine, pubHits)
	}
	pubTitleHits, err := store.SearchPublished(ctx, ArchiveQuery{SiteID: site, HostID: installed.HostID, Locale: "en", Limit: 10}, "Annual")
	must(err)
	if len(pubTitleHits) != 1 || pubTitleHits[0].ContentID != report.ContentID {
		t.Fatalf("[%s] public title search missed published report: %+v", engine, pubTitleHits)
	}

	// F8: EditorialList with TypeKeys filters cleanly across multiple types.
	filtered, err := store.EditorialList(ctx, EditorialScope{SiteID: site, Reach: EverythingReach(), TypeKeys: []string{"news", "report"}}, uuid.Nil, 20)
	must(err)
	if len(filtered) != 3 {
		t.Fatalf("[%s] EditorialList(TypeKeys=[news,report]) = %d items, want 3 (excluding page)", engine, len(filtered))
	}

	// F17: PreviewPage reports ONLY the unpublished draft link ("Upcoming Draft News") as omitted!
	token := [32]byte{7, 8, 9}
	must(store.CreatePreview(ctx, PreviewGrant{
		ID: uuid.New(), SiteID: site, HostID: installed.HostID, ContentID: report.ContentID,
		SessionDigest: sess, TokenDigest: token, Revision: report.Revision, ExpiresAt: now.Add(10 * time.Minute),
	}, now))
	page, err := store.PreviewPage(ctx, site, installed.HostID, token, now)
	must(err)
	if len(page.UnpublishedLinks) != 1 || page.UnpublishedLinks[0].ContentID != draftNews.ContentID || page.UnpublishedLinks[0].Title != "Upcoming Draft News" {
		t.Fatalf("[%s] PreviewPage UnpublishedLinks = %+v, want [Upcoming Draft News]", engine, page.UnpublishedLinks)
	}
}
