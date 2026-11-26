package storage

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

// seedPreFeedPublication creates the first edition on schemas 150–168.
// Current publication code requires the subscriber membership projection.
func seedPreFeedPublication(t *testing.T, ctx context.Context, s *Store, in PublishInput) PublishedItem {
	t.Helper()
	path, err := normalizedPublishPath(in)
	if err != nil {
		t.Fatal(err)
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	const generation = 1
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, s.bind(`UPDATE content_items SET publication_generation=?,concurrency_version=concurrency_version+1
			WHERE site_id=? AND content_id=?`), generation, s.id(in.SiteID), s.id(in.ContentID)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO published_items
			(content_id,site_id,type_id,locale,revision,title,host_id,canonical_path,visibility,published_at,updated_at,publication_generation,noimageindex)
			SELECT c.content_id,c.site_id,c.type_id,c.locale,r.revision,r.title,?,?,?,?,?,?,FALSE
			FROM content_items c JOIN article_revisions r ON r.content_id=c.content_id AND r.revision=?
			WHERE c.site_id=? AND c.content_id=?`),
			s.id(in.HostID), path, in.Visibility, now, now, generation, in.Revision, s.id(in.SiteID), s.id(in.ContentID)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, s.bind("INSERT INTO routes(site_id,host_id,normalized_path,content_id,kind) VALUES (?,?,?,?,'canonical')"),
			s.id(in.SiteID), s.id(in.HostID), path, s.id(in.ContentID))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return PublishedItem{ContentID: in.ContentID, SiteID: in.SiteID, HostID: in.HostID, Revision: in.Revision, Generation: generation, Path: path}
}
