package storage

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestFieldRowSearchContract(t *testing.T) {
	ctx, writer, engine, dsn := contractStore(t, false)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	reader, err := Open(ctx, engine, dsn)
	check(err)
	defer reader.Close()
	site, host, kind := uuid.New(), uuid.New(), uuid.New()
	actor, err := writer.CreateSiteUser(ctx, site, "field-search-operator", "fixture", UserGrant{Role: "admin"}, true)
	check(err)
	root := FieldDefinition{ID: uuid.New(), Key: "cards", Kind: "container", Layout: "flexible", OneLayout: true, Public: true}
	card := FieldDefinition{ID: uuid.New(), ParentID: root.ID, Key: "card", Kind: "container", Layout: "layout", Public: true}
	prose := FieldDefinition{ID: uuid.New(), ParentID: card.ID, Key: "description", Kind: "text", Public: true, Searchable: true}
	local := FieldDefinition{ID: uuid.New(), ParentID: card.ID, Key: "localnote", Kind: "text", Public: true}
	secret := FieldDefinition{ID: uuid.New(), ParentID: card.ID, Key: "secret", Kind: "text"}
	hidden := FieldDefinition{ID: uuid.New(), ParentID: card.ID, Key: "hidden", Kind: "text", Public: true, Searchable: true,
		EditRoles: `["editor"]`, HideWhenRestricted: true}
	definition := TypeDefinition{SiteID: site, TypeID: kind, Namespace: "search", Key: "placed", Label: "Placed",
		Fields: []FieldDefinition{root, card, prose, local, secret, hidden}}
	check(writer.ProvisionType(ctx, definition))
	row := func(field FieldDefinition, parent *uuid.UUID, ordinal int64) FieldValue {
		return FieldValue{ID: uuid.New(), FieldID: field.ID, ParentID: parent, RowID: new(uuid.New()),
			Kind: "container", State: "container", Ordinal: ordinal, Layout: &field.Layout}
	}
	text := func(field FieldDefinition, parent uuid.UUID, ordinal int64, value string) FieldValue {
		return FieldValue{ID: uuid.New(), FieldID: field.ID, ParentID: &parent, Kind: "text", State: "scalar", Ordinal: ordinal, Text: &value}
	}
	selected, neighbor := row(root, nil, 0), row(root, nil, 1)
	selectedCard, neighborCard := row(card, &selected.ID, 0), row(card, &neighbor.ID, 0)
	values := []FieldValue{selected, selectedCard, neighbor, neighborCard,
		text(prose, selectedCard.ID, 0, "roworchid"), text(prose, neighborCard.ID, 0, "rowthistle"),
		text(local, selectedCard.ID, 1, "notopted"), text(secret, selectedCard.ID, 2, "privatevalue"), text(hidden, selectedCard.ID, 3, "hiddenvalue")}
	block, paragraph := uuid.NewString(), uuid.NewString()
	body := fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"field_row_blocks":[%q],"blocks":[
		{"id":%q,"type":"core.paragraph","version":1,"attrs":{"text":"bodyrose"}},
		{"id":%q,"type":"core.field-row","version":1,"attrs":{"field_id":%q,"row_id":%q}}]}`,
		block, paragraph, block, root.ID.String(), selected.RowID.String())
	draft, err := writer.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Placed article", Slug: "placed", Body: body, Values: values})
	check(err)
	query := ArchiveQuery{SiteID: site, HostID: host, Locale: "en", Limit: 10}
	results := func(q ArchiveQuery, words string, want bool) []PublishedItem {
		t.Helper()
		found, err := reader.SearchPublished(ctx, q, words)
		check(err)
		if want && (len(found) != 1 || found[0].ContentID != draft.ContentID) || !want && len(found) != 0 {
			t.Fatalf("placement search eligibility for %q = %v", words, found)
		}
		return found
	}
	results(query, "roworchid", false)
	publish := func(snapshot Snapshot, visibility string) {
		t.Helper()
		_, err := writer.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: draft.ContentID,
			ActorID: actor, ExpectedVersion: snapshot.Version}, HostID: host, Revision: snapshot.Revision, Path: "/en/placed", Visibility: visibility})
		check(err)
	}
	publish(draft, "public")
	first := results(query, "bodyrose roworchid", true)
	if first[0].FieldPolicyVersion != 1 {
		t.Fatal("lexical result lacks its public field policy stamp")
	}
	for _, phrase := range []string{"rowthistle", "notopted", "privatevalue", "hiddenvalue"} {
		results(query, phrase, false)
	}
	foreign := query
	foreign.HostID = uuid.New()
	results(foreign, "roworchid", false)
	source := func() []PublishedItem {
		t.Helper()
		items, err := reader.PublicSearchIndexPage(ctx, site, host, "en", uuid.Nil, 10)
		check(err)
		return items
	}
	hydrate := func(items []PublishedItem, want string) {
		t.Helper()
		articles, err := reader.LoadPublishedSearchArticles(ctx, site, host, "en", items)
		check(err)
		if len(articles) != 1 || articles[0].FieldSearchText != want {
			t.Fatalf("semantic search body authorized wrong text, got %d item(s)", len(articles))
		}
	}
	hydrate(source(), "roworchid")
	deskHits, err := reader.SearchEditorial(ctx, EditorialScope{SiteID: site}, uuid.Nil, 10, "roworchid")
	check(err)
	if len(deskHits) != 0 {
		t.Fatal("field-only text entered an ordinary draft posting")
	}

	status, err := writer.ContentStatus(ctx, site, draft.ContentID)
	check(err)
	values[4].Text = new("rowaster")
	next, err := writer.SaveDraft(ctx, SaveDraftInput{ContentID: draft.ContentID, TypeID: kind, EditorID: actor,
		ExpectedVersion: status.Version, Title: draft.Title, Slug: draft.Slug, Body: body, Values: values})
	check(err)
	results(query, "rowaster", false)
	hydrate(source(), "roworchid")
	publish(next, "public")
	results(query, "roworchid", false)
	results(query, "rowaster", true)
	current := source()
	hydrate(current, "rowaster")
	previous, err := reader.LoadPublishedSearchArticles(ctx, site, host, "en", first)
	check(err)
	if len(previous) != 0 {
		t.Fatal("replaced publication still supplied field text")
	}

	definition.Fields[1].Public = false
	interrupted := errors.New("interrupted after active field policy")
	writer.provisionHook = func(point string) error {
		if point == "schema.activated" {
			return interrupted
		}
		return nil
	}
	if _, err := writer.UpdateTypeSchema(ctx, definition, 1); !errors.Is(err, interrupted) {
		t.Fatalf("did not suspend inactive projection cleanup: %v", err)
	}
	writer.provisionHook = nil
	results(query, "rowaster", false)
	candidates, err := reader.CurrentSearchItems(ctx, site, host, "en", []uuid.UUID{draft.ContentID})
	check(err)
	if len(candidates) != 1 || candidates[0].FieldPolicyVersion >= 0 || candidates[0].Generation != current[0].Generation {
		t.Fatal("active field policy did not independently make old vector hits ineligible")
	}
	previous, err = reader.LoadPublishedSearchArticles(ctx, site, host, "en", current)
	check(err)
	if len(previous) != 0 {
		t.Fatal("inactive field policy text reached semantic rebuild")
	}
	_, err = writer.UpdateTypeSchema(ctx, definition, 1)
	check(err)
	results(query, "rowaster", false)
	results(query, "bodyrose", true)
	hydrate(source(), "")
	definition.Fields[1].Public = true
	_, err = writer.UpdateTypeSchema(ctx, definition, 2)
	check(err)
	results(query, "rowaster", true)
	hydrate(source(), "rowaster")
	definition.Fields[2].Searchable = false
	_, err = writer.UpdateTypeSchema(ctx, definition, 3)
	check(err)
	results(query, "rowaster", false)
	results(query, "bodyrose", true)
	definition.Fields[2].Searchable = true
	_, err = writer.UpdateTypeSchema(ctx, definition, 4)
	check(err)
	results(query, "rowaster", true)
	status, err = writer.ContentStatus(ctx, site, draft.ContentID)
	check(err)
	check(writer.Unpublish(ctx, PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: status.Version}))
	results(query, "rowaster", false)
	if len(source()) != 0 {
		t.Fatal("withdrawn selection remained in the other store's semantic source")
	}
	status, err = writer.ContentStatus(ctx, site, draft.ContentID)
	check(err)
	next.Version = status.Version
	publish(next, "public")
	results(query, "rowaster", true)
	status, err = writer.ContentStatus(ctx, site, draft.ContentID)
	check(err)
	next.Version = status.Version
	publish(next, "private")
	results(query, "rowaster", false)
	if len(source()) != 0 {
		t.Fatal("private selection remained in semantic source")
	}
	checkFieldRowSearchDowngrade(t, writer, engine, dsn)
}

func checkFieldRowSearchDowngrade(t *testing.T, store *Store, engine Engine, dsn string) {
	t.Helper()
	ctx := t.Context()
	db, err := openPool(engine, dsn, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	driver, err := newCoreMigrationDriver(ctx, db, engine, DefaultMigrationStatementTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer driver.Close()
	source, err := newCoreMigrationSource(engine)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	down, _, err := source.ReadDown(218)
	if err != nil {
		t.Fatal(err)
	}
	defer down.Close()
	if err := driver.Run(down); err == nil || !strings.Contains(err.Error(), "retained field-row search") {
		t.Fatalf("downgrade did not guard retained opted-in schema: %v", err)
	}
	if err := store.CheckSchema(ctx); err != nil {
		t.Fatal(err)
	}
}
