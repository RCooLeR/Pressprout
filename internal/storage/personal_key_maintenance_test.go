package storage

import (
	"crypto/sha256"
	"database/sql"
	"testing"
	"time"
)

func TestPersonalKeyMaintenanceContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	now := personalKeyClock
	store.now = func() time.Time { return now }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	owner, err := store.CreateSiteUser(ctx, contractSite, "maintenance-owner", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	digest := sha256.Sum256([]byte("maintenance session"))
	must(store.CreateUserSession(ctx, contractSite, owner, 1, digest, now.Add(24*time.Hour)))
	authority := EditorialAuthority{Kind: EditorialSession, SiteID: contractSite, ActorID: owner, SessionDigest: digest}
	issued, err := store.CreatePersonalKey(ctx, authority, "retired fixture", PersonalKeyPolicy{Capabilities: keyCapabilities([]string{PersonalKeyArticle}), ExpiresAt: now.Add(time.Hour)})
	must(err)
	// Both pools enforce hard independent caps. A request flood cannot evict a
	// lifecycle row, and the capacity drop counter describes actual evictions.
	appendEvents := func(pool string, n int) {
		t.Helper()
		for n > 0 {
			size := min(n, 512)
			events := make([]PersonalKeyEvent, size)
			for i := range events {
				if pool == "request" {
					events[i] = PersonalKeyEvent{Pool: pool, KeyID: issued.Key.ID, OwnerID: owner, Operation: PersonalKeyArticle, Action: "refused", Outcome: "refused", Reason: "invalid", Version: 1}
				} else {
					events[i] = PersonalKeyEvent{Pool: pool, KeyID: issued.Key.ID, OwnerID: owner, ActorID: owner, Action: "rotated", Outcome: "committed", Version: 1}
				}
			}
			must(store.runWrite(ctx, func(tx *sql.Tx) error { return store.writePersonalKeyEvents(ctx, tx, contractSite, pool, events) }))
			n -= size
		}
	}
	appendEvents("lifecycle", PersonalKeyLifecycleEventLimit+3)
	appendEvents("request", PersonalKeyRequestEventLimit+5)
	for _, pool := range []string{"lifecycle", "request"} {
		limit := int64(PersonalKeyLifecycleEventLimit)
		expectedDrop := int64(4)
		if pool == "request" {
			limit = PersonalKeyRequestEventLimit
			expectedDrop = 5
		}
		var count, dropped int64
		must(store.db.QueryRowContext(ctx, store.bind("SELECT event_count,dropped_count FROM site_api_key_admission WHERE site_id=? AND kind=?"), store.id(contractSite), pool).Scan(&count, &dropped))
		if count != limit || dropped != expectedDrop {
			t.Fatal("pool quota/eviction accounting", pool, count, dropped)
		}
	}
	must(store.VerifyPersonalKeys(ctx))
	now = now.Add(PersonalKeyRetention + 2*time.Hour)
	more, err := store.PrunePersonalKeyHistory(ctx, contractSite)
	must(err)
	if !more {
		t.Fatal("expired audit backlog stranded")
	}
	for passes := 0; more; passes++ {
		if passes > 50 {
			t.Fatal("prune failed to drain bounded backlog")
		}
		more, err = store.PrunePersonalKeyHistory(ctx, contractSite)
		must(err)
	}
	var remaining int
	must(store.db.QueryRowContext(ctx, store.bind("SELECT COUNT(*) FROM site_api_key_events WHERE site_id=? AND created_at<?"), store.id(contractSite), now.Add(-PersonalKeyRetention)).Scan(&remaining))
	if remaining != 0 {
		t.Fatal("worker backlog did not drain")
	}
	// Retirement removes the verifier first; later metadata deletion never
	// cascades away the bare identity lifecycle event.
	now = now.Add(PersonalKeyRetention + time.Hour)
	for range 3 {
		_, err = store.PrunePersonalKeyHistory(ctx, contractSite)
		must(err)
	}
	must(store.db.QueryRowContext(ctx, store.bind("SELECT COUNT(*) FROM site_api_keys WHERE site_id=? AND key_id=?"), store.id(contractSite), store.id(issued.Key.ID)).Scan(&remaining))
	if remaining != 0 {
		t.Fatal("aged key metadata not removed")
	}
	must(store.VerifyPersonalKeys(ctx))
}
