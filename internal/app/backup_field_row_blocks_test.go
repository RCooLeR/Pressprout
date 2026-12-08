package app

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func prepareFieldRowBlockBackup(t *testing.T, ctx context.Context, source *storage.Store, site, host, operator uuid.UUID) func(*storage.Store) {
	t.Helper()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const route = "/en/field-row-recovery"
	flex, layout, publicText, privateText := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	kind := uuid.New()
	check(source.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "restore", Key: "field-row", Label: "Field rows",
		Fields: []storage.FieldDefinition{
			{ID: flex, Key: "sections", Kind: "container", Layout: "flexible", OneLayout: true, Public: true},
			{ID: layout, ParentID: flex, Key: "card", Label: "Fixture card", Kind: "container", Layout: "layout", Public: true},
			{ID: publicText, ParentID: layout, Key: "copy", Kind: "text", Public: true, Searchable: true},
			{ID: privateText, ParentID: layout, Key: "internal", Kind: "text"},
		}}))
	root, rowID, row, innerID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	flexible, card := "flexible", "layout"
	text, secret := "Restored <field> rowledgerorchid", "Sensitive rowledgersecret"
	values := []storage.FieldValue{
		{ID: root, FieldID: flex, RowID: &rowID, Kind: "container", State: "container", Layout: &flexible},
		{ID: row, FieldID: layout, RowID: &innerID, ParentID: &root, Kind: "container", State: "container", Layout: &card},
		{ID: uuid.New(), FieldID: publicText, ParentID: &row, Kind: "text", State: "scalar", Text: &text},
		{ID: uuid.New(), FieldID: privateText, ParentID: &row, Kind: "text", State: "scalar", Text: &secret, Ordinal: 1},
	}
	body := fieldRowArticleBody(flex, rowID)
	draft, err := source.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: operator, EditorID: operator,
		Locale: "en", Title: "Native field-row recovery", Slug: "field-row-recovery", Body: body, Values: values})
	check(err)
	_, err = source.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{
		SiteID: site, ContentID: draft.ContentID, ActorID: operator, ExpectedVersion: draft.Version},
		Revision: draft.Revision, HostID: host, Path: route, Visibility: "public"})
	check(err)
	return func(restored *storage.Store) {
		t.Helper()
		_, page, err := restored.ReadArticleRender(ctx, site, host, route, true, nil)
		check(err)
		if page.ContentID != draft.ContentID || page.Revision != draft.Revision || len(page.Fields.RootFlexibleRows()) != 1 {
			t.Fatal("restored immutable publication lost its field-row identity")
		}
		renderer, err := rendering.Load("")
		check(err)
		var output strings.Builder
		check(renderer.Render(&output, rendering.Page{Body: page.Body, Fields: page.Fields, Locale: page.Locale}))
		html := output.String()
		if strings.Count(html, "Restored &lt;field&gt; rowledgerorchid") != 1 || strings.Contains(html, secret) {
			t.Fatal("restored field-row rendering lost public text or exposed a private sibling")
		}
		query := storage.ArchiveQuery{SiteID: site, HostID: host, Locale: "en", Limit: 2}
		found, err := restored.SearchPublished(ctx, query, "rowledgerorchid")
		check(err)
		if len(found) != 1 || found[0].ContentID != draft.ContentID {
			t.Fatal("restored placed text lost its authorized search selection")
		}
		found, err = restored.SearchPublished(ctx, query, "rowledgersecret")
		check(err)
		if len(found) != 0 {
			t.Fatal("restored search exposed a private sibling")
		}
	}
}
