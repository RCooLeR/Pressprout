package storage

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestPublicGateModuleRefreshContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, typ := uuid.New(), uuid.New(), uuid.New()
	actor, err := s.CreateSiteUser(ctx, site, "gate-reader", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	_, err = s.SetReadingSettings(ctx, site, host, 0, defaultReadingSettings())
	must(err)
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typ, Namespace: "gate", Key: "article", Label: "Article"}))
	item, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Gate check", Body: []byte("[]")})
	must(err)
	_, err = s.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: item.ContentID, ActorID: actor, ExpectedVersion: item.Version}, HostID: host, Revision: item.Revision, Path: "/check", Visibility: "public"})
	must(err)
	want, err := s.ReadModules(ctx)
	must(err)
	s.db.SetMaxOpenConns(1)
	for _, load := range []bool{false, true} {
		s.modules.snapshot.Store(&moduleSnapshot{read: time.Now().Add(-2 * moduleSnapshotAge)})
		before := s.db.Stats()
		read, cancel := context.WithTimeout(ctx, 2*time.Second)
		start := time.Now()
		gate, page, err := s.ReadArticleRender(read, site, host, "/check", load, nil)
		cancel()
		after := s.db.Stats()
		t.Logf("load=%t elapsed=%s waits=%d wait_time=%s", load, time.Since(start), after.WaitCount-before.WaitCount, after.WaitDuration-before.WaitDuration)
		must(err)
		if after.WaitCount != before.WaitCount || gate.Modules != want || gate.Item.ContentID != item.ContentID || (load && page.Title != "Gate check") {
			t.Fatal("article read blocked or returned the wrong snapshot")
		}
	}
}
