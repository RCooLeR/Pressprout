package storage

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestQualityPolicyContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return now }
	site, kind := uuid.New(), uuid.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "test", Key: "guide", Label: "Guide"}))
	editor, err := store.CreateSiteUser(ctx, site, "quality-manager", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	translator, err := store.CreateSiteUser(ctx, site, "quality-translator", "fixture-verifier", UserGrant{Role: "editor", Locale: "uk"}, false)
	must(err)
	original, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: editor, EditorID: editor, Title: "Source", Locale: "en", Body: []byte("[]")})
	must(err)
	translation, err := store.CreateTranslationDraft(ctx, TranslationDraftInput{SiteID: site, SourceContentID: original.ContentID,
		OwnerID: editor, EditorID: editor, SourceRevision: original.Revision, ExpectedSourceVersion: original.Version, Locale: "uk", Title: "Translation", Body: []byte("[]")})
	must(err)
	read := func(actor uuid.UUID) QualityPolicy {
		t.Helper()
		policy, err := store.ArticleQualityPolicy(ctx, site, translation.ContentID, actor)
		must(err)
		return policy
	}
	first := read(editor)
	if first.Version != 1 || first.SourceContentID == nil || *first.SourceContentID != original.ContentID || first.SourceRevision != 1 || first.TranslationStale {
		t.Fatalf("new translation lost its exact source: %+v", first)
	}
	deadline := now.Add(time.Hour)
	scheduled, err := store.SetArticleQualityPolicy(ctx, QualityPolicyChange{SiteID: site, ContentID: translation.ContentID, ActorID: translator, ExpectedVersion: first.Version, ReviewDueAt: &deadline})
	must(err)
	work, err := store.ClaimContentQualityWork(ctx, site, translator)
	must(err)
	must(store.ReconcileContentQualityWork(ctx, work, []string{"missing_alt"}, nil, nil, nil, false))
	now = deadline
	source, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: original.ContentID, TypeID: kind, EditorID: editor,
		ExpectedVersion: original.Version, Title: "Source changed", Body: []byte("[]")})
	must(err)
	scoped := read(translator)
	if !scoped.SourceHidden || scoped.SourceUnavailable || !scoped.TranslationStale || scoped.SourceContentID != nil || scoped.CurrentSource != 0 {
		t.Fatal("a locale-scoped translator must see the stale status without receiving the source identity")
	}
	in := QualityPolicyChange{SiteID: site, ContentID: translation.ContentID, ActorID: translator,
		ExpectedVersion: scheduled.Version, ReviewDueAt: &now, SourceContentID: original.ContentID, SourceRevision: source.Revision}
	if _, err := store.SetArticleQualityPolicy(ctx, in); !errors.Is(err, ErrQualityForbidden) {
		t.Fatalf("translator acknowledged an unreadable source: %v", err)
	}
	if _, err = store.ClaimContentQualityWork(ctx, site, translator); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unchanged translation was unexpectedly queued: %v", err)
	}
	check := QualityCheck{SiteID: site, ContentID: translation.ContentID, ActorID: translator, Revision: translation.Revision}
	result, err := store.ReconcileContentQuality(ctx, check)
	must(err)
	if result.Created != 2 {
		t.Fatalf("expected overdue review and stale translation findings at the deadline, got %+v", result)
	}
	in.SourceContentID, in.SourceRevision = uuid.Nil, 0
	due, err := store.SetArticleQualityPolicy(ctx, in)
	must(err)
	if _, err := store.SetArticleQualityPolicy(ctx, in); !errors.Is(err, ErrQualityStale) {
		t.Fatalf("stale deadline change returned %v", err)
	}
	repeated, err := store.ReconcileContentQuality(ctx, check)
	must(err)
	if repeated.Created != 0 || repeated.Retained != 2 {
		t.Fatalf("repeated scan duplicated findings: %+v", repeated)
	}
	in.ActorID, in.ExpectedVersion, in.SourceContentID, in.SourceRevision = editor, due.Version, original.ContentID, original.Revision
	if _, err := store.SetArticleQualityPolicy(ctx, in); !errors.Is(err, ErrQualityStale) {
		t.Fatalf("acknowledging a superseded source returned %v", err)
	}
	in.SourceRevision, in.ReviewDueAt = source.Revision, nil
	acknowledged, err := store.SetArticleQualityPolicy(ctx, in)
	must(err)
	if acknowledged.TranslationStale || acknowledged.ReviewDueAt != nil || acknowledged.SourceRevision != source.Revision {
		t.Fatalf("source acknowledgement/cleared deadline not retained: %+v", acknowledged)
	}
	closed, err := store.ReconcileContentQuality(ctx, check)
	must(err)
	if closed.Resolved != 0 || closed.Created != 0 || closed.Retained != 0 {
		t.Fatalf("policy save did not close both findings immediately: %+v", closed)
	}
	sibling, err := store.CreateTranslationDraft(ctx, TranslationDraftInput{SiteID: site, SourceContentID: original.ContentID,
		OwnerID: editor, EditorID: editor, SourceRevision: source.Revision, ExpectedSourceVersion: source.Version, Locale: "fr", Title: "Sibling", Body: []byte("[]")})
	must(err)
	in.ExpectedVersion, in.SourceContentID, in.SourceRevision = acknowledged.Version, sibling.ContentID, sibling.Revision
	if _, err := store.SetArticleQualityPolicy(ctx, in); !errors.Is(err, ErrQualityStale) {
		t.Fatalf("switched an active source: %v", err)
	}
	_, err = store.Trash(ctx, PublicationChange{SiteID: site, ContentID: original.ContentID, ActorID: editor, ExpectedVersion: source.Version})
	must(err)
	retired := read(editor)
	if !retired.TranslationStale || !retired.SourceUnavailable || retired.SourceContentID != nil || retired.SourceHidden {
		t.Fatalf("retired source not replaceable: %+v", retired)
	}
	_, err = store.ReconcileContentQuality(ctx, check)
	must(err)
	replaced, err := store.SetArticleQualityPolicy(ctx, in)
	must(err)
	checked, err := store.ReconcileContentQuality(ctx, check)
	must(err)
	if replaced.TranslationStale || replaced.SourceContentID == nil || *replaced.SourceContentID != sibling.ContentID || checked.Resolved+checked.Created+checked.Retained+checked.Reopened != 0 {
		t.Fatalf("replacement left stale findings: %+v, %+v", replaced, checked)
	}
}
