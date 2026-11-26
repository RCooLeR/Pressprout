package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestStorageSearchProjectionPopulated(t *testing.T) {
	ctx, s, engine, dsn := openUpgradeFixture(t)
	const fixtureSchemaVersion = 77
	migrateUpgradeFixture(t, ctx, engine, dsn, fixtureSchemaVersion)
	site, actor, host := upgradeID(t), upgradeID(t), upgradeID(t)
	number, group, year := upgradeID(t), upgradeID(t), upgradeID(t)
	def := TypeDefinition{SiteID: site, TypeID: upgradeID(t), Namespace: "scale", Key: "backfill", Label: "Backfill search",
		Fields: []FieldDefinition{
			{ID: number, Key: "number", Kind: "integer", Filterable: true},
			{ID: group, Key: "rows", Kind: "container", Layout: "repeater"},
			{ID: year, ParentID: group, Key: "year", Kind: "integer", Filterable: true},
		}}
	definition, err := json.Marshal(def.Fields)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, s.bind(`INSERT INTO content_types
		(type_id,site_id,namespace,api_key,label,active_schema_version,provisioning_state) VALUES(?,?,?,?,?,1,'active')`),
		s.id(def.TypeID), s.id(site), def.Namespace, def.Key, def.Label); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, s.bind("INSERT INTO schema_versions(type_id,schema_version,definition) VALUES(?,1,?)"),
		s.id(def.TypeID), string(definition)); err != nil {
		t.Fatal(err)
	}
	const items = 1000
	first, revisions, _ := scaleLoadType(t, ctx, s, def, items, 0, actor, host, number, group, year, fixtureSchemaVersion)
	migrateUpgradeFixture(t, ctx, engine, dsn, coreSchemaVersion)
	// This synthetic installation already has canonical shared revisions.
	if _, err := s.db.ExecContext(ctx, s.bind("INSERT INTO storage_upgrades(upgrade_key,completed_at) VALUES (?,?)"), hybridUpgradeKey, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	stop := errors.New("interrupt committed search batch")
	s.provisionHook = func(point string) error {
		if point == "search-upgrade.batch" {
			return stop
		}
		return nil
	}
	err = s.UpgradeSearch(ctx)
	s.provisionHook = nil
	if !errors.Is(err, stop) {
		t.Fatalf("search backfill interruption: %v", err)
	}
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM content_search_documents WHERE scope='draft'", searchUpgradeBatch)
	if err = s.CheckSchema(ctx); err == nil {
		t.Fatal("partial search projection became ready")
	}

	// Simulate a selection changing after interruption. Resumption must use the
	// new selection and keep the older publication independently visible.
	original, err := s.GetRevision(ctx, first, def.TypeID, 1)
	if err != nil {
		t.Fatal(err)
	}
	const latest = "Newsearchselection"
	edit, err := s.SaveDraft(ctx, SaveDraftInput{ContentID: first, TypeID: def.TypeID, EditorID: actor,
		ExpectedVersion: 1, Title: latest, Body: []byte(`[]`), Values: original.Values})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.UpgradeSearch(ctx); err != nil {
		t.Fatal(err)
	}
	if err = s.UpgradeSearch(ctx); err != nil {
		t.Fatal(err)
	}
	if err = s.backfillImageIndexPolicy(ctx); err != nil {
		t.Fatal(err)
	}
	if err = s.CheckSchema(ctx); err != nil {
		t.Fatal(err)
	}
	checkSearchUpgradeSelections(t, ctx, s, items, items-items/10)
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM article_revisions", revisions+1)
	drafts, err := s.SearchEditorial(ctx, EditorialScope{SiteID: site, Locale: "en", ContentID: first}, uuid.Nil, 2, latest)
	if err != nil || len(drafts) != 1 || drafts[0].DraftRevision != edit.Revision {
		t.Fatalf("backfill lost a newer draft selection: rows=%d error=%v", len(drafts), err)
	}
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM content_search_documents WHERE content_id=? AND scope='public' AND revision=1 AND publication_generation=1", 1, s.id(first))
	t.Logf("search_backfill engine=%s localized_items=%d first_batch=%d drafts=%d public=%d immutable_revisions=%d", engine, items, searchUpgradeBatch, items, items-items/10, revisions+1)

	t.Run("long one word edit", func(t *testing.T) {
		testLongSearchProjection(t, ctx, s, site, actor, host)
	})
	t.Run("native list", func(t *testing.T) {
		testNativeListSearchProjection(t, ctx, s, site, actor, host)
	})
}

func testLongSearchProjection(t *testing.T, ctx context.Context, s *Store, site, actor, host uuid.UUID) {
	t.Helper()
	typeID := upgradeID(t)
	if err := s.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typeID, Namespace: "scale", Key: "long-search", Label: "Long search"}); err != nil {
		t.Fatal(err)
	}
	const wordCount = 1024
	words := make([]string, wordCount)
	for i := range words {
		words[i] = fmt.Sprintf("sprout%04d", i)
	}
	removed, retained := words[512], words[511]
	const added = "новийпагін"
	body := func() []byte {
		return []byte(fmt.Sprintf(`{"format":"pressprout.blocks","version":1,"blocks":[{"id":"019ab080-0000-8000-8000-00000000ed01","type":"core.paragraph","version":1,"attrs":{"text":%q}}]}`, strings.Join(words, " ")))
	}
	const title = "Canopy"
	original, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: typeID, OwnerID: actor, EditorID: actor, Locale: "uk", Title: title, Body: body()})
	if err != nil {
		t.Fatal(err)
	}
	publish := func(snap Snapshot, path string, expected int64) PublishedItem {
		t.Helper()
		item, err := s.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: snap.ContentID, ActorID: actor, ExpectedVersion: expected},
			HostID: host, Revision: snap.Revision, Path: path, Visibility: "public"})
		if err != nil {
			t.Fatal(err)
		}
		return item
	}
	firstPublication := publish(original, "/uk/long-search", original.Version)
	words[512] = added
	started := time.Now()
	edit, err := s.SaveDraft(ctx, SaveDraftInput{ContentID: original.ContentID, TypeID: typeID, EditorID: actor, ExpectedVersion: original.Version + 1, Title: title, Body: body()})
	saveElapsed := time.Since(started)
	if err != nil {
		t.Fatal(err)
	}
	query := ArchiveQuery{SiteID: site, HostID: host, TypeID: typeID, Locale: "uk", Limit: 2}
	scope := EditorialScope{SiteID: site, Locale: "uk", ContentID: edit.ContentID}
	assertPublic := func(term string, expected *PublishedItem) {
		t.Helper()
		rows, err := s.SearchPublished(ctx, query, term)
		if err != nil {
			t.Fatal(err)
		}
		if expected == nil {
			if len(rows) != 0 {
				t.Fatal("public search matched a term outside its selected revision")
			}
		} else if len(rows) != 1 || rows[0].ContentID != expected.ContentID || rows[0].Revision != expected.Revision ||
			rows[0].Generation != expected.Generation || rows[0].Path != expected.Path {
			t.Fatal("public search returned an incorrect projection")
		}
	}
	drafts, err := s.SearchEditorial(ctx, scope, uuid.Nil, 2, added)
	if err != nil || len(drafts) != 1 || drafts[0].DraftRevision != edit.Revision {
		t.Fatalf("long edit did not gain new draft term: matches=%d error=%v", len(drafts), err)
	}
	drafts, err = s.SearchEditorial(ctx, scope, uuid.Nil, 2, removed)
	if err != nil || len(drafts) != 0 {
		t.Fatalf("long edit retained word in current draft: matches=%d error=%v", len(drafts), err)
	}
	assertPublic(removed, &firstPublication)
	assertPublic(added, nil)
	started = time.Now()
	current := publish(edit, "/uk/long-search-updated", edit.Version)
	publishElapsed := time.Since(started)
	assertPublic(removed, nil)
	assertPublic(added, &current)
	assertPublic(retained, &current)
	selected, redirect, err := s.ResolvePublic(ctx, site, host, current.Path)
	if err != nil || redirect || selected.ContentID != current.ContentID || selected.Revision != current.Revision || selected.Generation != current.Generation {
		t.Fatalf("long document canonical selection mismatch: redirect=%t error=%v", redirect, err)
	}
	for _, scope := range []string{searchDraftScope, searchPublicScope} {
		restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM content_search_terms WHERE content_id=? AND scope=?", wordCount+1, s.id(edit.ContentID), scope)
	}
	t.Logf("search_long_document body_unique_words=%d edit_save=%s edit_publish=%s", wordCount, saveElapsed, publishElapsed)
}
