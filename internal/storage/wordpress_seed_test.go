package storage

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/google/uuid"
)

// v91–102 stored one local publication clock. These fixtures deliberately
// use that schema even when the current binary writes additional metadata.
func seedLegacyPublication(t *testing.T, ctx context.Context, s *Store, site, host uuid.UUID, snap Snapshot, path string, published time.Time) {
	t.Helper()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := s.db.ExecContext(ctx, s.bind(query), args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("UPDATE content_items SET publication_generation=1,concurrency_version=2 WHERE content_id=?", s.id(snap.ContentID))
	exec(`INSERT INTO published_items(content_id,site_id,type_id,locale,revision,title,host_id,canonical_path,visibility,published_at,publication_generation)
		SELECT content_id,site_id,type_id,locale,draft_revision,?,?,?,'public',?,1 FROM content_items WHERE content_id=?`,
		snap.Title, s.id(host), path, published, s.id(snap.ContentID))
	exec("INSERT INTO routes(site_id,host_id,normalized_path,content_id,kind) VALUES (?,?,?,?,'canonical')", s.id(site), s.id(host), path, s.id(snap.ContentID))
}

func seedLegacyDraft(t *testing.T, ctx context.Context, s *Store, in CreateDraftInput) Snapshot {
	t.Helper()
	if in.ContentID == uuid.Nil {
		in.ContentID = uuid.New()
	}
	group := uuid.New()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := s.db.ExecContext(ctx, s.bind(query), args...); err != nil {
			t.Fatal(err)
		}
	}
	var gardenID uuid.UUID
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var e error
		gardenID, e = s.ensureMainGardenTx(ctx, tx, in.SiteID, in.GardenID)
		return e
	})
	if err != nil {
		t.Fatal(err)
	}
	exec("INSERT INTO translation_groups(translation_group_id,site_id,type_id,source_content_id,garden_id) VALUES (?,?,?,?,?)",
		s.id(group), s.id(in.SiteID), s.id(in.TypeID), s.id(in.ContentID), s.id(gardenID))
	exec("INSERT INTO content_items(content_id,site_id,type_id,locale,translation_group_id,owner_id,draft_revision,garden_id) VALUES (?,?,?,?,?,?,1,?)",
		s.id(in.ContentID), s.id(in.SiteID), s.id(in.TypeID), in.Locale, s.id(group), s.id(in.OwnerID), s.id(gardenID))
	fields, err := encodeFieldValues(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	exec("INSERT INTO article_revisions(content_id,revision,type_id,schema_version,title,slug,body,fields,editor_id,created_at) VALUES (?,1,?,1,?,?,?,?,?,?)",
		s.id(in.ContentID), s.id(in.TypeID), in.Title, in.Slug, string(in.Body), string(fields), s.id(in.EditorID), s.now().UTC())
	return Snapshot{ContentID: in.ContentID, TypeID: in.TypeID, Revision: 1, Title: in.Title}
}
