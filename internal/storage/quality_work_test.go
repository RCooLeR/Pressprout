package storage

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestContentQualityWorkContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	site, typ := uuid.New(), uuid.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typ, Namespace: "fixture", Key: "quality-work", Label: "Quality work"}))
	admin, err := store.CreateSiteUser(ctx, site, "work-admin", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	editor, err := store.CreateSiteUser(ctx, site, "work-editor", "fixture-verifier", UserGrant{Role: "translator", Locale: "en"}, false)
	must(err)
	draft := func(locale string) Snapshot {
		t.Helper()
		snap, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: editor, EditorID: editor, Locale: locale,
			Title: "Quality work", Slug: "quality-work", Body: []byte(`[{"type":"paragraph","text":"Stored draft"}]`)})
		must(err)
		return snap
	}
	en, uk := draft("en"), draft("uk")
	status := func(want string, revision int64) {
		t.Helper()
		got, err := store.ContentQualityWorkStatus(ctx, site, admin, en.ContentID)
		must(err)
		if want == "" && got == nil {
			return
		}
		if got == nil || got.State != want || got.Revision != revision {
			t.Fatalf("wanted %s for revision %d, got %+v", want, revision, got)
		}
	}
	claim := func(pool *Store, actor uuid.UUID) QualityWork {
		t.Helper()
		work, err := pool.ClaimContentQualityWork(ctx, site, actor)
		must(err)
		return work
	}
	save := func(prior Snapshot) Snapshot {
		t.Helper()
		updated, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: prior.ContentID, TypeID: typ, EditorID: editor,
			ExpectedVersion: prior.Version, Title: prior.Title, Slug: prior.Slug, Body: prior.Body})
		must(err)
		return updated
	}
	complete := func(work QualityWork, retry bool, findings ...QualityCandidate) error {
		return store.ReconcileContentQualityWork(ctx, work, []string{"missing_alt"}, findings, nil, nil, retry)
	}
	setAvailable := func(at time.Time) {
		t.Helper()
		_, err := store.db.ExecContext(ctx, store.bind("UPDATE content_quality_pending SET available_at=? WHERE site_id=? AND content_id=?"),
			at, store.id(site), store.id(en.ContentID))
		must(err)
	}
	expire := func() { setAvailable(time.Now().UTC().Add(-time.Minute)) }
	// A restored queue can contain a first attempt stamped by a later clock.
	setAvailable(time.Now().UTC().Add(time.Hour))
	if _, err = store.ClaimContentQualityWork(ctx, site, editor); !errors.Is(err, ErrNotFound) {
		t.Fatalf("first attempt became eligible before its available time: %v", err)
	}
	status("queued", en.Revision)
	expire()
	initial := claim(store, editor)
	status("checking", en.Revision)
	if initial.Item.ContentID != en.ContentID || initial.Item.DraftRevision != en.Revision || initial.Attempts != 1 {
		t.Fatalf("unexpected original work: %+v", initial)
	}
	if _, err = store.ClaimContentQualityWork(ctx, site, editor); !errors.Is(err, ErrNotFound) {
		t.Fatalf("scope or live lease did not exclude remaining jobs: %v", err)
	}
	next := save(save(en))
	if err = complete(initial, false); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale claim could clear a newer save: %v", err)
	}
	current := claim(store, editor)
	if current.Item.DraftRevision != next.Revision || current.SavedVersion != next.Version || current.Attempts != 1 {
		t.Fatalf("coalesced work carried an old revision or retry: %+v", current)
	}
	must(complete(current, true, QualityCandidate{Rule: "missing_alt", Occurrence: "current"}))
	status("retry", next.Revision)
	if _, err = store.ClaimContentQualityWork(ctx, site, editor); !errors.Is(err, ErrNotFound) {
		t.Fatalf("failed check became eligible before its backoff: %v", err)
	}

	second, err := Open(ctx, engine, dsn)
	must(err)
	t.Cleanup(func() { _ = second.Close() })
	expire()
	abandoned := claim(store, editor)
	expire()
	if err = complete(abandoned, false); !errors.Is(err, ErrConflict) {
		t.Fatalf("expired lease could reconcile findings: %v", err)
	}
	recovered := claim(second, editor)
	if recovered.Item.DraftRevision != next.Revision || recovered.Token == abandoned.Token || recovered.Attempts != 3 {
		t.Fatalf("restart did not recover the exact outstanding revision: %+v", recovered)
	}
	if err = complete(abandoned, false); !errors.Is(err, ErrConflict) {
		t.Fatalf("older process reconciled findings after lease takeover: %v", err)
	}
	must(store.ChangeSiteUserGrant(ctx, site, "work-editor", UserGrant{Role: "translator", Locale: "uk"}))
	if err = complete(recovered, false); !errors.Is(err, ErrQualityForbidden) {
		t.Fatalf("revoked editor could reconcile old work: %v", err)
	}
	if _, err = store.ContentQualityWorkStatus(ctx, site, editor, en.ContentID); !errors.Is(err, ErrQualityForbidden) {
		t.Fatalf("revoked editor could see old work: %v", err)
	}
	findings, err := store.ContentQualityFindings(ctx, QualityQuery{SiteID: site, ActorID: admin, ContentID: en.ContentID, State: "open", Limit: 5})
	must(err)
	if len(findings) != 1 || findings[0].Occurrence != "current" {
		t.Fatalf("expired or revoked lease altered findings: %+v", findings)
	}
	must(complete(claim(store, editor), false))
	expire()
	last := claim(second, admin)
	if last.Item.ContentID != en.ContentID || last.Item.ContentID == uk.ContentID || last.Item.DraftRevision != next.Revision {
		t.Fatalf("administrator failed to finish the exact remaining article: %+v", last)
	}
	must(complete(last, false))
	status("", next.Revision)
	if _, err = second.ClaimContentQualityWork(ctx, site, admin); !errors.Is(err, ErrNotFound) {
		t.Fatalf("completed work stayed ready: %v", err)
	}
	transition := PublicationChange{SiteID: site, ContentID: en.ContentID, ActorID: admin, ExpectedVersion: next.Version}
	trashed, err := store.Trash(ctx, transition)
	must(err)
	transition.ExpectedVersion = trashed.Version
	restored, err := store.RestoreTrash(ctx, transition)
	must(err)
	status("queued", restored.DraftRevision)
	restoredWork := claim(second, admin)
	if restoredWork.Item.ContentID != en.ContentID || restoredWork.SavedVersion != restored.Version {
		t.Fatalf("restore did not enqueue its current draft: %+v", restoredWork)
	}
}
