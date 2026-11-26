package storage

import (
	"database/sql"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
)

func TestImageIndexPolicyUpgrade(t *testing.T) {
	ctx, store, engine, dsn := openUpgradeFixture(t)
	migrateUpgradeFixture(t, ctx, engine, dsn, 149)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := store.db.ExecContext(ctx, store.bind(query), args...)
		check(err)
	}
	for _, key := range []string{hybridUpgradeKey, searchUpgradeKey} {
		exec("INSERT INTO storage_upgrades(upgrade_key,completed_at) VALUES(?,?)", key, store.now().UTC())
	}
	exec(`INSERT INTO content_types(type_id,site_id,namespace,api_key,label,active_schema_version,provisioning_state)
		VALUES(?,?,'legacy','article','Article',1,'active')`, store.id(contractType), store.id(contractSite))
	exec("INSERT INTO schema_versions(type_id,schema_version,definition) VALUES(?,1,'[]')", store.id(contractType))
	const exclude = `{"format":"pressprout.blocks","version":1,"seo":{"noimageindex":true},"blocks":[]}`
	const allow = `{"format":"pressprout.blocks","version":1,"seo":{"noimageindex":false},"blocks":[]}`
	cases := []struct {
		body string
		want bool
	}{
		{exclude, true}, {allow, false}, {"[]", false}, {"historical body", false},
		{`{"format":"pressprout.blocks","version":1,"seo":{"title":3,"noimageindex":true}}`, true},
		{`{"format":"pressprout.blocks","version":2,"version":1,"seo":{"noimageindex":true}}`, true},
		{`{"format":"pressprout.blocks","version":1,"seo":{"noimageindex":"true"}}`, false},
	}
	expected := make(map[uuid.UUID]bool)
	var first uuid.UUID
	for i := range imagePolicyBatchSize + 3 {
		tc := cases[i%len(cases)]
		slug := fmt.Sprintf("image-policy-%d", i)
		snap := seedLegacyDraft(t, ctx, store, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: contractActor,
			EditorID: contractActor, Locale: "en", Slug: slug, Title: "Image policy", Body: []byte(tc.body)})
		seedLegacyPublication(t, ctx, store, contractSite, contractHost, snap, "/en/"+slug, store.now().UTC())
		expected[snap.ContentID] = tc.want
		if i == 0 {
			first = snap.ContentID
		}
	}
	// A newer, more permissive draft must not override the live restriction.
	exec(`INSERT INTO article_revisions(content_id,revision,type_id,schema_version,title,slug,body,fields,editor_id,created_at)
		SELECT content_id,2,type_id,schema_version,title,slug,?,fields,editor_id,created_at FROM article_revisions
		WHERE content_id=? AND revision=1`, allow, store.id(first))
	exec("UPDATE content_items SET draft_revision=2,concurrency_version=3 WHERE content_id=?", store.id(first))
	migrateUpgradeFixture(t, ctx, engine, dsn, coreSchemaVersion)
	if err := store.CheckSchema(ctx); err == nil {
		t.Fatal("partially upgraded database became ready")
	}
	stop := errors.New("interrupt after a committed batch")
	store.provisionHook = func(point string) error {
		if point == "image-index-policy.batch" {
			return stop
		}
		return nil
	}
	err := store.backfillImageIndexPolicy(ctx)
	store.provisionHook = nil
	if !errors.Is(err, stop) {
		t.Fatalf("backfill interruption: %v", err)
	}
	restoredScaleCount(t, ctx, store, "SELECT COUNT(*) FROM published_items WHERE noimageindex IS NULL", 3)
	if err := store.CheckSchema(ctx); err == nil {
		t.Fatal("interrupted upgrade became ready")
	}
	check(Migrate(ctx, engine, dsn))
	check(store.CheckSchema(ctx))
	read := func(id uuid.UUID) bool {
		t.Helper()
		var flag sql.NullBool
		check(store.db.QueryRowContext(ctx, store.bind("SELECT noimageindex FROM published_items WHERE content_id=?"), store.id(id)).Scan(&flag))
		if !flag.Valid {
			t.Fatal("published image policy still pending")
		}
		return flag.Bool
	}
	for id, want := range expected {
		if got := read(id); got != want {
			t.Fatalf("public image policy %s = %v, want %v", id, got, want)
		}
	}
	check(store.verifySelectedRevisionMetadata(ctx))
	exec("UPDATE published_items SET noimageindex=FALSE WHERE content_id=?", store.id(first))
	if err := store.verifySelectedRevisionMetadata(ctx); err == nil {
		t.Fatal("restore verification missed a permissive image indexing policy")
	}
	exec("UPDATE published_items SET noimageindex=TRUE WHERE content_id=?", store.id(first))
	// The flag is derived. A downgrade removes only the projection, and a
	// subsequent upgrade reconstructs it from the same selected revision.
	migrateUpgradeFixture(t, ctx, engine, dsn, 149)
	check(Migrate(ctx, engine, dsn))
	check(Migrate(ctx, engine, dsn))
	if !read(first) {
		t.Fatal("upgrade replay used the newer draft")
	}
}
