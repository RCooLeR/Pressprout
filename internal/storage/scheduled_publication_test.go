package storage

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestPublicationWindowContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	now := time.Unix(1_800_000_000, 0).UTC()
	store.now = func() time.Time { return now }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want := func(err, expected error) {
		t.Helper()
		if !errors.Is(err, expected) {
			t.Fatalf("got %v, want %v", err, expected)
		}
	}
	site, kind := uuid.New(), uuid.New()
	admin, err := store.CreateSiteUser(ctx, site, "window-admin", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	publisher, err := store.CreateSiteUser(ctx, site, "window-publisher", "fixture-verifier", UserGrant{Role: "publisher", Locale: "en"}, false)
	must(err)
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "contract", Key: "window", Label: "Window"}))
	draft := func(locale, title string) Snapshot {
		t.Helper()
		d, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: admin, EditorID: admin,
			Locale: locale, Title: title, Body: []byte("[]")})
		must(err)
		return d
	}
	intent := func(d Snapshot, path string) ScheduleInput {
		t.Helper()
		status, err := store.ContentStatus(ctx, site, d.ContentID)
		must(err)
		prior, err := store.PublicationSchedule(ctx, site, d.ContentID)
		if err != nil {
			want(err, ErrNotFound)
		}
		return ScheduleInput{PublishInput: PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: d.ContentID,
			ActorID: publisher, ExpectedVersion: status.Version}, HostID: contractHost, Revision: d.Revision, Path: path, Visibility: "public"},
			DueAt: now.Add(time.Hour), ExpectedGeneration: prior.Generation}
	}
	public := func(path string) PublishedItem {
		t.Helper()
		item, _, err := store.ResolvePublic(ctx, site, contractHost, path)
		must(err)
		return item
	}
	run := func(at time.Time) PublicationSchedule {
		t.Helper()
		now = at
		result, err := store.RunSchedule(ctx, site)
		must(err)
		return result
	}

	in := intent(draft("uk", "Other locale"), "/uk/window")
	_, err = store.SchedulePublication(ctx, in)
	want(err, ErrScheduleForbidden)

	article := draft("en", "Bounded publication")
	in = intent(article, "/en/window")
	end := in.DueAt.Add(time.Hour)
	in.EndAt = &end
	initial, err := store.SchedulePublication(ctx, in)
	must(err)
	if initial.Action != "publish" || initial.EndAt == nil || !initial.EndAt.Equal(end) || initial.WindowStartedAt != nil {
		t.Fatalf("incorrect window registration: %+v", initial)
	}
	_, err = store.RunSchedule(ctx, site)
	want(err, ErrNotFound)
	armed := run(initial.DueAt)
	live := public(in.Path)
	if armed.ID != initial.ID || armed.State != "pending" || armed.Action != "withdraw" || armed.DueAt != end ||
		armed.Generation != initial.Generation+1 || armed.ExpectedPublicRevision != live.Revision ||
		armed.ExpectedPublicationGeneration != live.Generation || armed.WindowStartedAt == nil ||
		armed.WindowPublicationEventID == nil || armed.PublicationEventID != nil {
		t.Fatalf("launch did not atomically arm its exact end: %+v", armed)
	}
	read, err := store.PublicationSchedule(ctx, site, article.ContentID)
	must(err)
	if read.WindowPublicationEventID == nil || *read.WindowPublicationEventID != *armed.WindowPublicationEventID {
		t.Fatalf("launch event missing from subsequent read: %+v", read)
	}
	_, err = store.CancelSchedule(ctx, site, article.ContentID, admin, initial.Generation)
	want(err, ErrConflict)
	status, err := store.ContentStatus(ctx, site, article.ContentID)
	must(err)
	_, err = store.SaveDraft(ctx, SaveDraftInput{ContentID: article.ContentID, TypeID: kind, EditorID: admin,
		ExpectedVersion: status.Version, Title: "Newer unpublished draft", Body: []byte("[]")})
	must(err)
	_, err = store.RunSchedule(ctx, site)
	want(err, ErrNotFound)
	expired := run(end)
	_, _, err = store.ResolvePublic(ctx, site, contractHost, in.Path)
	want(err, ErrNotFound)
	read, err = store.PublicationSchedule(ctx, site, article.ContentID)
	must(err)
	if expired.State != "completed" || expired.PublicationEventID == nil || read.PublicationEventID == nil ||
		*expired.PublicationEventID != *read.PublicationEventID || read.PublicationGeneration != live.Generation+1 ||
		read.WindowPublicationEventID == nil || *read.WindowPublicationEventID == *read.PublicationEventID {
		t.Fatalf("incorrect withdrawal history: %+v", read)
	}
	_, err = store.RunSchedule(ctx, site)
	want(err, ErrNotFound)

	article = draft("en", "Stale withdrawal")
	in = intent(article, "/en/live")
	live, err = store.Publish(ctx, in.PublishInput)
	must(err)
	withdraw := intent(article, "")
	withdraw.Action, withdraw.Visibility = "withdraw", ""
	withdraw.ExpectedPublicRevision, withdraw.ExpectedPublicationGeneration = live.Revision, live.Generation
	withdrawal, err := store.SchedulePublication(ctx, withdraw)
	must(err)
	in = intent(article, "/en/live")
	newer, err := store.Publish(ctx, in.PublishInput)
	must(err)
	if newer.Revision != live.Revision || newer.Generation <= live.Generation {
		t.Fatal("fixture did not create a newer generation of the same revision")
	}
	failed := run(withdrawal.DueAt)
	if failed.State != "failed" || failed.FailureReason != "edition_changed" || public(in.Path).Generation != newer.Generation {
		t.Fatalf("expired schedule withdrew a newer edition: %+v", failed)
	}
	withdraw = intent(article, "")
	withdraw.Action, withdraw.Visibility = "withdraw", ""
	withdraw.ExpectedPublicRevision, withdraw.ExpectedPublicationGeneration = live.Revision, live.Generation
	_, err = store.SchedulePublication(ctx, withdraw)
	want(err, ErrConflict)

	replacement := intent(article, "/en/live")
	replacement.Action = "replace"
	replacement.ExpectedPublicRevision, replacement.ExpectedPublicationGeneration = newer.Revision, newer.Generation
	end = replacement.DueAt.Add(time.Minute)
	replacement.EndAt = &end
	planned, err := store.SchedulePublication(ctx, replacement)
	must(err)
	canceled, err := store.CancelSchedule(ctx, site, article.ContentID, admin, planned.Generation)
	must(err)
	now = end
	_, err = store.RunSchedule(ctx, site)
	want(err, ErrNotFound)
	if canceled.State != "canceled" || public(in.Path).Generation != newer.Generation {
		t.Fatal("canceled replacement disturbed the live edition")
	}
	replacement = intent(article, "/en/live")
	replacement.Action = "replace"
	replacement.ExpectedPublicRevision, replacement.ExpectedPublicationGeneration = newer.Revision, newer.Generation
	end = replacement.DueAt.Add(time.Minute)
	replacement.EndAt = &end
	_, err = store.SchedulePublication(ctx, replacement)
	must(err)
	expiredLaunch := run(end)
	if expiredLaunch.State != "failed" || expiredLaunch.FailureReason != "window_elapsed" ||
		expiredLaunch.WindowStartedAt != nil || public(in.Path).Generation != newer.Generation {
		t.Fatalf("late launch published or withdrew a prior edition: %+v", expiredLaunch)
	}
	replacement = intent(article, "/en/live")
	replacement.Action = "replace"
	replacement.ExpectedPublicRevision, replacement.ExpectedPublicationGeneration = newer.Revision, newer.Generation
	end = replacement.DueAt.Add(time.Minute)
	replacement.EndAt = &end
	_, err = store.SchedulePublication(ctx, replacement)
	must(err)
	armed = run(replacement.DueAt)
	if armed.Action != "withdraw" || armed.ExpectedPublicationGeneration != newer.Generation+1 {
		t.Fatalf("guarded replacement did not arm a new interval: %+v", armed)
	}
	must(store.ChangeSiteUserGrant(ctx, site, "window-publisher", UserGrant{Role: "publisher", Locale: "uk"}))
	revoked := run(end)
	if revoked.State != "failed" || revoked.FailureReason != "grant_revoked" ||
		public(in.Path).Generation != armed.ExpectedPublicationGeneration {
		t.Fatalf("revoked actor withdrew a public edition: %+v", revoked)
	}
}
