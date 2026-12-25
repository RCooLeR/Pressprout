package storage

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

func TestRevisionPruneRequiresBounds(t *testing.T) {
	s := Store{now: time.Now}
	for _, in := range []PruneRevisionsInput{{KeepLatest: 1}, {Before: time.Now().Add(time.Hour), KeepLatest: 1}, {Before: time.Now().Add(-time.Hour)}} {
		if _, err := s.PruneRevisions(context.Background(), in); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid bounds: %v", err)
		}
	}
}

func TestRevisionPruneContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	owner := analyticsOperationSession(t, s, contractSite, "prune-owner", UserGrant{Role: "admin"}, true)
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "prune", Key: "article", Label: "Article"}))
	now := time.Now().UTC().Truncate(time.Second)
	s.now = func() time.Time { return now }
	draft, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: owner.ActorID, EditorID: owner.ActorID, Locale: "en", Title: "Original", Body: []byte("[]")})
	must(err)
	for i := 2; i <= 5; i++ {
		now = now.Add(time.Second)
		draft, err = s.SaveDraft(ctx, SaveDraftInput{ContentID: draft.ContentID, TypeID: contractType, EditorID: owner.ActorID, ExpectedVersion: draft.Version, Title: "Later", Body: []byte("[]")})
		must(err)
	}
	in := PruneRevisionsInput{PublicationChange: PublicationChange{SiteID: contractSite, ActorID: owner.ActorID, ContentID: draft.ContentID, ExpectedVersion: draft.Version}, Before: now.Add(-2 * time.Second), KeepLatest: 2}
	preview, err := s.PruneRevisions(ctx, in)
	must(err)
	if preview.Removed != 0 || !slices.Equal(preview.Eligible, []int64{2, 1}) || preview.Protected["recent"] != 1 || preview.Protected["latest"] != 1 {
		t.Fatalf("unexpected preview %+v", preview)
	}
	in.Keep = []int64{2}
	preserved, err := s.PruneRevisions(ctx, in)
	must(err)
	if !slices.Equal(preserved.Eligible, []int64{1}) || preserved.Protected["kept"] != 1 {
		t.Fatalf("explicit keep: %+v", preserved)
	}
	in.Keep = nil
	_, err = s.db.ExecContext(ctx, s.bind(`INSERT INTO editing_presence
		(presence_id,site_id,content_id,actor_id,actor_kind,credential_id,saved_revision,expires_at)
		VALUES (?,?,?,?,'key',?,2,?)`), s.id(contractHost), s.id(contractSite), s.id(draft.ContentID), s.id(owner.ActorID), s.id(contractType), now.Add(EditingSaveLease))
	must(err)
	active, err := s.PruneRevisions(ctx, in)
	must(err)
	if !slices.Equal(active.Eligible, []int64{1}) || active.Protected["editing"] != 1 {
		t.Fatalf("live hold: %+v", active)
	}
	now = now.Add(EditingSaveLease)
	in.Confirm = active.Eligible
	if _, err := s.PruneRevisions(ctx, in); !errors.Is(err, ErrConflict) {
		t.Fatalf("lease expiration did not invalidate selection: %v", err)
	}
	in.Confirm = nil
	expired, err := s.PruneRevisions(ctx, in)
	must(err)
	if !slices.Equal(preview.Eligible, expired.Eligible) {
		t.Fatalf("expired hold: %+v", expired)
	}
	in.Confirm = preview.Eligible
	_, err = s.Publish(ctx, PublishInput{PublicationChange: in.PublicationChange, HostID: contractHost, Revision: 1, Path: "/en/original", Visibility: "public"})
	must(err)
	if _, err = s.PruneRevisions(ctx, in); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale version: %v", err)
	}
	in.ExpectedVersion++
	must(s.Unpublish(ctx, in.PublicationChange))
	in.ExpectedVersion++
	if _, err = s.PruneRevisions(ctx, in); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale selection: %v", err)
	}
	in.Confirm = nil
	preview, err = s.PruneRevisions(ctx, in)
	must(err)
	if !slices.Equal(preview.Eligible, []int64{2}) || preview.Protected["audited"] != 1 {
		t.Fatalf("former publication: %+v", preview)
	}
	in.Confirm = preview.Eligible
	applied, err := s.PruneRevisions(ctx, in)
	must(err)
	if applied.Removed != 1 {
		t.Fatalf("confirmation: %+v", applied)
	}
	in.Confirm = nil
	again, err := s.PruneRevisions(ctx, in)
	must(err)
	if again.EligibleCount != 0 || again.Removed != 0 {
		t.Fatalf("repeat: %+v", again)
	}
	scope := EditorialScope{SiteID: contractSite, ContentID: draft.ContentID, Reach: LocaleReach("en")}
	if _, err = s.EditorialRevision(ctx, scope, draft.ContentID, 2); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removed revision: %v", err)
	}
	restored, err := s.RestoreRevision(ctx, RestoreRevisionInput{Scope: scope, ContentID: draft.ContentID, EditorID: owner.ActorID, Revision: 3, ExpectedVersion: in.ExpectedVersion})
	must(err)
	if restored.Revision != 6 {
		t.Fatalf("restored as %d", restored.Revision)
	}
}
