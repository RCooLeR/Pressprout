package storage

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestArticleExcerptUpgrade(t *testing.T) {
	ctx, store, engine, dsn := openUpgradeFixture(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// Before anyone writes a new envelope the nullable projection is reversible.
	for _, version := range []uint{173, 174, 173, 174} {
		migrateUpgradeFixture(t, ctx, engine, dsn, version)
	}
	must(Migrate(ctx, engine, dsn))
	site, host, kind, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "core", Key: "post", Label: "Post"}))
	const first = "Published Україна & <tags>"
	body := func(text string) []byte {
		return fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[],"excerpt":%q}`, text)
	}
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "uk",
		Title: "Article", Body: body(first)})
	must(err)
	// The old reader rejects the new envelope even when the article is still
	// unlisted. Reject a downgrade before removing anything from the schema.
	family := "mysql"
	if engine == PostgreSQL {
		family = "postgres"
	}
	down, err := coreMigrations.ReadFile("migrations/" + family + "/000174_published_excerpt.down.sql")
	must(err)
	if engine == PostgreSQL {
		_, err = store.db.ExecContext(ctx, string(down))
	} else {
		err = (mysqlMigrationDriver{db: store.db, ctx: ctx}).Run(strings.NewReader(string(down)))
	}
	if err == nil || !strings.Contains(err.Error(), "retained article excerpts") {
		t.Fatalf("downgrade with a retained draft: %v", err)
	}
	version := func() int64 {
		t.Helper()
		status, err := store.ContentStatus(ctx, site, draft.ContentID)
		must(err)
		return status.Version
	}
	publish := func(revision int64, visibility string) {
		t.Helper()
		_, err := store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: draft.ContentID,
			ActorID: actor, ExpectedVersion: version()}, HostID: host, Path: "/uk/article", Revision: revision, Visibility: visibility})
		must(err)
	}
	archive := func(want string) {
		t.Helper()
		rows, err := store.ListPublished(ctx, ArchiveQuery{SiteID: site, HostID: host, Locale: "uk"})
		must(err)
		if len(rows) != 1 || rows[0].Excerpt != want {
			t.Fatalf("archive did not use the selected article excerpt: %+v", rows)
		}
		must(store.verifySelectedRevisionMetadata(ctx))
	}
	publish(draft.Revision, "public")
	archive(first)
	second, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: draft.ContentID, TypeID: kind, EditorID: actor,
		Title: "Article", Body: body("New"), ExpectedVersion: version()})
	must(err)
	archive(first)
	publish(second.Revision, "public")
	archive("New")
	publish(draft.Revision, "private")
	must(store.verifySelectedRevisionMetadata(ctx))
	publish(draft.Revision, "public")
	archive(first)
	_, err = store.db.ExecContext(ctx, store.bind("UPDATE published_items SET excerpt=? WHERE content_id=?"), "mismatch", store.id(draft.ContentID))
	must(err)
	if err := store.verifySelectedRevisionMetadata(ctx); err == nil || !strings.Contains(err.Error(), "published article excerpt") {
		t.Fatalf("restore accepted a different public summary: %v", err)
	}
}
