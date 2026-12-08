package app

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Check both the restored grant and its audit event. A matching current role
// alone would miss a dump or restore that discarded the operator's history.
func prepareManagedGrantBackup(t *testing.T, ctx context.Context, source *storage.Store, site, actor uuid.UUID) func(*storage.Store) {
	t.Helper()
	subject, err := source.CreateSiteUser(ctx, site, "restored-grant-translator", "fixture-verifier", storage.UserGrant{Role: "editor"}, false)
	if err != nil {
		t.Fatal(err)
	}
	translation := storage.UserGrant{Role: "translator", Locale: "uk"}
	saved, err := source.SetManagedSiteUserGrant(ctx, site, actor, subject, 1, translation)
	if err != nil {
		t.Fatal(err)
	}
	original, err := source.ManagedUserGrantHistory(ctx, site, actor, subject, 0, 2)
	if err != nil || len(original) != 1 {
		t.Fatalf("read source grant history: %v, %d events", err, len(original))
	}
	return func(restored *storage.Store) {
		t.Helper()
		users, err := restored.ListManagedSiteUsers(ctx, site, actor, "", saved.Username, 2)
		if err != nil || len(users) != 1 || users[0] != saved {
			t.Fatalf("restored grant differed from saved version: %v", err)
		}
		_, err = restored.SetManagedSiteUserGrant(ctx, site, actor, subject, 1, storage.UserGrant{Role: "publisher"})
		if !errors.Is(err, storage.ErrConflict) {
			t.Fatalf("restored account accepted a stale grant decision: %v", err)
		}
		events, err := restored.ManagedUserGrantHistory(ctx, site, actor, subject, 0, 2)
		if err != nil || len(events) != 1 {
			t.Fatalf("read restored grant history: %v, %d events", err, len(events))
		}
		event := events[0]
		if event.Version != saved.Version || event.ActorID != actor || !event.ChangedAt.Equal(original[0].ChangedAt) ||
			event.Before != (storage.UserGrant{Role: "editor"}) || event.After != translation {
			t.Fatal("restored grant event lost its actor, timestamp, version or scope")
		}
	}
}
