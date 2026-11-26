package storage

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/google/uuid"
)

func TestImageGalleryUpgrade(t *testing.T) {
	ctx, store, engine, dsn := openUpgradeFixture(t)
	const predecessor = 113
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
	migrateUpgradeFixture(t, ctx, engine, dsn, predecessor)
	// An already-operating v113 database finished its hybrid cutover before
	// creating content in native snapshots.
	exec("INSERT INTO storage_upgrades (upgrade_key,completed_at) VALUES (?,?)", hybridUpgradeKey, store.now().UTC())
	legacy := FieldDefinition{ID: uuid.New(), Key: "related", Kind: "reference", ReferenceEditor: "article", ReferenceList: true, Public: true}
	fields := []FieldDefinition{legacy}
	raw, err := json.Marshal(fields)
	check(err)
	exec(`INSERT INTO content_types (type_id,site_id,namespace,api_key,label,active_schema_version,provisioning_state)
		VALUES (?,?,'legacy','article','Article',1,'active')`, store.id(contractType), store.id(contractSite))
	exec("INSERT INTO schema_versions (type_id,schema_version,definition) VALUES (?,1,?)", store.id(contractType), string(raw))
	item := seedLegacyDraft(t, ctx, store, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: contractActor,
		EditorID: contractActor, Locale: "en", Title: "Legacy article", Slug: "legacy-article", Body: []byte(`[]`)})
	selection := FieldValue{ID: uuid.New(), FieldID: legacy.ID, State: "scalar", Kind: "reference", Reference: &item.ContentID}
	encoded, _, err := encodeFields(fields, []FieldValue{selection})
	check(err)
	exec("UPDATE article_revisions SET fields=?,has_public_article_links=TRUE WHERE content_id=? AND revision=1", string(encoded), store.id(item.ContentID))
	for _, version := range []uint{coreSchemaVersion, predecessor, coreSchemaVersion} {
		migrateUpgradeFixture(t, ctx, engine, dsn, version)
	}
	check(Migrate(ctx, engine, dsn))
	check(store.CheckSchema(ctx))
	retained, err := store.GetRevision(ctx, item.ContentID, item.TypeID, item.Revision)
	check(err)
	if !slices.EqualFunc(retained.Values, []FieldValue{selection}, func(a, b FieldValue) bool {
		return a.ID == b.ID && a.Ordinal == b.Ordinal && sameOccurrenceKey(a.Reference, b.Reference)
	}) {
		t.Fatalf("upgrade changed the predecessor article list: %+v", retained.Values)
	}
	for _, table := range []string{"schema_gallery_fields", "revision_gallery_images"} {
		var rows int
		check(store.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&rows))
		if rows != 0 {
			t.Fatalf("upgrade mistook a retained article list for a gallery in %s", table)
		}
	}
}
