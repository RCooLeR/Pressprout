package storage

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestTaxonomyDeletionSchedulesContract covers pending schedules when a term
// is deleted: a scheduled revision with the term moves to its copy without it,
// a replacement schedule follows the republished live edition, both get a new
// schedule version, and both still run when due.
func TestTaxonomyDeletionSchedulesContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// The clock moves with the database clock; offset jumps past the due times.
	var offset time.Duration
	store.now = func() time.Time { return time.Now().UTC().Add(offset) }
	now := time.Now().UTC().Truncate(time.Second)
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "scheduled", Label: "Scheduled"}))
	admin, err := store.CreateSiteUser(ctx, contractSite, "term-schedule-admin", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	term, err := store.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: contractSite, Kind: "tag", Locale: "en", Label: "Seasonal", Slug: "seasonal"})
	must(err)
	keep, err := store.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: contractSite, Kind: "tag", Locale: "en", Label: "Keep", Slug: "keep"})
	must(err)
	draft := func(slug string, terms ...uuid.UUID) Snapshot {
		t.Helper()
		snap, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: admin, EditorID: admin,
			Locale: "en", Title: slug, Slug: slug, Body: json.RawMessage(`[]`), TermIDs: terms})
		must(err)
		return snap
	}
	save := func(snap Snapshot, terms ...uuid.UUID) Snapshot {
		t.Helper()
		current, err := store.ContentStatus(ctx, contractSite, snap.ContentID)
		must(err)
		next, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: snap.ContentID, TypeID: contractType, EditorID: admin,
			ExpectedVersion: current.Version, Title: snap.Title + " edited", Slug: "edited", Body: json.RawMessage(`[]`), TermIDs: append([]uuid.UUID{}, terms...)})
		must(err)
		return next
	}

	// A live article with a scheduled replacement; both revisions have the term.
	live := draft("live", term.ID, keep.ID)
	published, err := store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: contractSite, ContentID: live.ContentID,
		ActorID: admin, ExpectedVersion: live.Version}, HostID: contractHost, Revision: live.Revision, Path: "/en/live", Visibility: "public"})
	must(err)
	replacement := save(live, term.ID, keep.ID)
	replace, err := store.SchedulePublication(ctx, ScheduleInput{PublishInput: PublishInput{
		PublicationChange: PublicationChange{SiteID: contractSite, ContentID: live.ContentID, ActorID: admin, ExpectedVersion: replacement.Version},
		HostID:            contractHost, Revision: replacement.Revision, Path: "/en/live", Visibility: "public"},
		DueAt: now.Add(time.Hour), Timezone: "Europe/Kyiv", Action: "replace",
		ExpectedPublicRevision: published.Revision, ExpectedPublicationGeneration: published.Generation})
	must(err)
	// An unpublished article whose scheduled revision has the term and whose
	// newer draft does not.
	later := draft("later", term.ID)
	newer := save(later, keep.ID)
	first, err := store.SchedulePublication(ctx, ScheduleInput{PublishInput: PublishInput{
		PublicationChange: PublicationChange{SiteID: contractSite, ContentID: later.ContentID, ActorID: admin, ExpectedVersion: newer.Version},
		HostID:            contractHost, Revision: later.Revision, Path: "/en/later", Visibility: "public"},
		DueAt: now.Add(2 * time.Hour), Timezone: "UTC"})
	must(err)

	usage, err := store.TaxonomyTermUsage(ctx, contractSite, term.ID, "en")
	if err != nil || usage.Articles != 2 || usage.Published != 1 || usage.Schedules != 2 {
		t.Fatalf("usage = %+v, %v", usage, err)
	}
	deleted, err := store.DeleteTaxonomyLocalization(ctx, contractSite, contractActor, term.ID, "en")
	if err != nil || deleted.Articles != 2 || deleted.Published != 1 || deleted.Schedules != 2 {
		t.Fatalf("deleted = %+v, %v", deleted, err)
	}

	withoutTerm := func(content uuid.UUID, revision int64) {
		t.Helper()
		snap, err := store.GetRevision(ctx, content, contractType, revision)
		must(err)
		if slices.Contains(snap.TermIDs, term.ID) || !slices.Contains(snap.TermIDs, keep.ID) {
			t.Fatalf("revision %d terms %v", revision, snap.TermIDs)
		}
	}
	rewritten, err := store.PublicationSchedule(ctx, contractSite, live.ContentID)
	must(err)
	status, err := store.ContentStatus(ctx, contractSite, live.ContentID)
	must(err)
	if rewritten.Generation != replace.Generation+1 || rewritten.State != "pending" || rewritten.Revision != status.DraftRevision ||
		rewritten.ExpectedPublicRevision != *status.PublishedRevision || rewritten.ExpectedPublicRevision == published.Revision ||
		!rewritten.DueAt.Equal(replace.DueAt) || rewritten.Timezone != "Europe/Kyiv" || rewritten.ActorID != admin {
		t.Fatalf("replacement schedule after deletion = %+v (status %+v)", rewritten, status)
	}
	withoutTerm(live.ContentID, rewritten.Revision)
	moved, err := store.PublicationSchedule(ctx, contractSite, later.ContentID)
	must(err)
	if moved.Generation != first.Generation+1 || moved.Revision == later.Revision || moved.State != "pending" {
		t.Fatalf("first publication schedule after deletion = %+v", moved)
	}
	snap, err := store.GetRevision(ctx, later.ContentID, contractType, moved.Revision)
	must(err)
	if len(snap.TermIDs) != 0 || snap.Title != "later" {
		t.Fatalf("scheduled copy = %+v", snap)
	}
	if latest, err := store.ContentStatus(ctx, contractSite, later.ContentID); err != nil || latest.DraftRevision <= moved.Revision {
		t.Fatalf("the draft is no longer the newest revision: %+v, %v", latest, err)
	}

	// Both schedules run when due instead of failing on a changed edition.
	offset = 3 * time.Hour
	for range 2 {
		done, err := store.RunSchedule(ctx, contractSite)
		if err != nil || done.State != "completed" {
			t.Fatalf("due schedule = %+v, %v", done, err)
		}
	}
	if status, err = store.ContentStatus(ctx, contractSite, later.ContentID); err != nil || status.PublishedRevision == nil || *status.PublishedRevision != moved.Revision {
		t.Fatalf("scheduled copy was not published: %+v, %v", status, err)
	}
	if status, err = store.ContentStatus(ctx, contractSite, live.ContentID); err != nil || *status.PublishedRevision != rewritten.Revision {
		t.Fatalf("replacement was not published: %+v, %v", status, err)
	}
}
