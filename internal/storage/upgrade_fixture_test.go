package storage

import (
	"context"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/google/uuid"
)

// Upgrade fixtures require a dedicated fresh database, never the database
// used by ordinary contracts. Both the operator flag and actual name are checked.
func openUpgradeFixture(t *testing.T) (context.Context, *Store, Engine, string) {
	t.Helper()
	if os.Getenv("PRESSPROUT_TEST_UPGRADE") != "1" || os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" {
		t.Skip("populated upgrade requires an explicitly disposable upgrade fixture")
	}
	name := os.Getenv("PRESSPROUT_TEST_DATABASE")
	if !regexp.MustCompile(`^up_[0-9a-f]{32}$`).MatchString(name) {
		t.Fatal("upgrade fixture requires database up_<32 lowercase hex digits>")
	}
	engine, dsn := Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if dsn == "" {
		t.Fatal("missing upgrade DSN")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	s, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	query := "SELECT DATABASE()"
	if engine == PostgreSQL {
		query = "SELECT current_database()"
	}
	var actual string
	if err = s.db.QueryRowContext(ctx, query).Scan(&actual); err != nil || actual != name {
		t.Fatal("upgrade connection does not target the named disposable database")
	}
	tableQuery := "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE()"
	if engine == PostgreSQL {
		tableQuery = "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=current_schema()"
	}
	var tables int
	if err = s.db.QueryRowContext(ctx, tableQuery).Scan(&tables); err != nil || tables != 0 {
		t.Fatal("upgrade fixture must start with no tables")
	}
	return ctx, s, engine, dsn
}

func checkSearchUpgradeSelections(t *testing.T, ctx context.Context, s *Store, drafts, published int) {
	t.Helper()
	restoredScaleCount(t, ctx, s, `SELECT COUNT(*) FROM content_search_documents d
		JOIN content_items c ON c.content_id=d.content_id AND c.draft_revision=d.revision
		WHERE d.scope='draft' AND d.publication_generation=0`, drafts)
	restoredScaleCount(t, ctx, s, `SELECT COUNT(*) FROM content_search_documents d
		JOIN published_items p ON p.content_id=d.content_id AND p.revision=d.revision AND p.publication_generation=d.publication_generation
		WHERE d.scope='public' AND p.visibility='public'`, published)
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM content_search_documents", drafts+published)
}

func upgradeID(t *testing.T) uuid.UUID {
	t.Helper()
	id, err := uuid.NewV7()
	if err != nil {
		t.Fatal(err)
	}
	return id
}
