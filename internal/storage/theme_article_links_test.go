package storage

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"pressprout/internal/content"
)

// A warm source page must follow target visibility and route changes without
// republishing its own revision. Ordinary pages keep their original cache key.
func TestThemeArticleLinksContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	field := FieldDefinition{ID: uuid.New(), Key: "related", Kind: "reference", ReferenceEditor: "article", ReferenceList: true, Public: true}
	def := TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "related", Label: "Article", Fields: []FieldDefinition{field}}
	if err := store.ProvisionType(ctx, def); err != nil {
		t.Fatal(err)
	}
	create := func(slug, locale string, targets ...uuid.UUID) Snapshot {
		t.Helper()
		var values []FieldValue
		for i, id := range targets {
			values = append(values, FieldValue{ID: uuid.New(), FieldID: field.ID, State: "scalar", Kind: "reference", Ordinal: int64(i), Reference: &id})
		}
		draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, ContentID: uuid.New(), OwnerID: contractActor,
			EditorID: contractActor, Locale: locale, Title: slug, Slug: slug, Body: []byte("[]"), Values: values})
		if err != nil {
			t.Fatal(err)
		}
		return draft
	}
	publish := func(draft Snapshot, host uuid.UUID, version int64, path, visibility string) {
		t.Helper()
		_, err := store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: contractSite, ContentID: draft.ContentID, ActorID: contractActor,
			ExpectedVersion: version}, HostID: host, Revision: draft.Revision, Path: path, Visibility: visibility})
		if err != nil {
			t.Fatal(err)
		}
	}
	first, second := create("first", "en"), create("second", "en")
	private, foreign, otherLang := create("private", "en"), create("other-host", "en"), create("another-language", "uk")
	source := create("source", "en", second.ContentID, private.ContentID, otherLang.ContentID, foreign.ContentID, first.ContentID)
	publish(first, contractHost, first.Version, "/en/first", "public")
	publish(second, contractHost, second.Version, "/en/second", "public")
	publish(foreign, uuid.New(), foreign.Version, "/en/other-host", "public")
	publish(otherLang, contractHost, otherLang.Version, "/uk/article", "public")
	publish(source, contractHost, source.Version, "/en/source", "public")
	read := func(want ...content.ArticleLink) PublicRenderGate {
		t.Helper()
		gate, page, err := store.ReadPublicRender(ctx, contractSite, contractHost, "/en/source")
		if err != nil {
			t.Fatal(err)
		}
		var got []content.ArticleLink
		if value := page.Fields["related"]; value != nil {
			var ok bool
			if got, ok = value.Value.([]content.ArticleLink); !ok {
				t.Fatalf("unexpected link payload %T", value.Value)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("public links = %+v, want %+v", got, want)
		}
		return gate
	}
	a, b := content.ArticleLink{Title: "first", URL: "/en/first"}, content.ArticleLink{Title: "second", URL: "/en/second"}
	p := content.ArticleLink{Title: "private", URL: "/en/private"}
	before := read(b, a)
	ordinary, err := store.PublicGate(ctx, contractSite, contractHost, "/en/first")
	if err != nil || ordinary.ArticleLinksGeneration != 0 || before.ArticleLinksGeneration == 0 {
		t.Fatalf("invalid link dependencies for ordinary/source pages: %v", err)
	}
	publish(private, contractHost, private.Version, p.URL, "public")
	after := read(b, p, a)
	if before == after || after.Item != before.Item {
		t.Fatal("newly visible target did not invalidate the source")
	}
	if gate, err := store.PublicGate(ctx, contractSite, contractHost, "/en/first"); err != nil || gate != ordinary {
		t.Fatalf("unrelated target invalidated an ordinary page: %v", err)
	}
	publish(second, contractHost, second.Version+1, "/en/moved", "private")
	read(p, a)
	publish(second, contractHost, second.Version+2, "/en/moved", "public")
	b.URL = "/en/moved"
	read(b, p, a)
	def.Fields[0].Public = false
	if _, err := store.UpdateTypeSchema(ctx, def, 1); err != nil {
		t.Fatal(err)
	}
	read()
	// The old binary accepts a single occurrence per field. Even an archived
	// schema still describes revisions a restored installation can reopen.
	sourceFS, err := newCoreMigrationSource(engine)
	if err != nil {
		t.Fatal(err)
	}
	defer sourceFS.Close()
	down, _, err := sourceFS.ReadDown(98)
	if err != nil {
		t.Fatal(err)
	}
	defer down.Close()
	migrations, err := openPool(engine, dsn, true)
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	driver, err := newCoreMigrationDriver(ctx, migrations, engine, DefaultMigrationStatementTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer driver.Close()
	if err := driver.Run(down); err == nil || !strings.Contains(err.Error(), "retained ordered article fields") {
		t.Fatalf("expected populated schema to refuse the downgrade: %v", err)
	}
	read()
}
