package storage

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

// TestStorageScaleRestored verifies a completed TestStorageScale backup after
// restoring it elsewhere. It performs reads only: no migrate, provision, save,
// publication, analyze or cleanup. Select exactly this test with RESTORED=1,
// SCALE_TYPES=5|100 and SCALE_ITEMS matching the source fixture.
func TestStorageScaleRestored(t *testing.T) {
	if os.Getenv("PRESSPROUT_TEST_RESTORED") != "1" || os.Getenv("PRESSPROUT_SCALE_TYPES") == "" {
		t.Skip("set PRESSPROUT_TEST_RESTORED=1 and PRESSPROUT_SCALE_TYPES for restored scale verification")
	}
	types := scaleEnvInt(t, "PRESSPROUT_SCALE_TYPES", 5, 5, 100)
	if types != 5 && types != 100 {
		t.Fatal("PRESSPROUT_SCALE_TYPES must be 5 or 100")
	}
	items := scaleEnvInt(t, "PRESSPROUT_SCALE_ITEMS", 100000, types*2, 1000000)
	ctx, s, _, _ := contractStore(t, true)
	rows, err := s.db.QueryContext(ctx, `SELECT type_id,site_id,namespace,api_key,active_schema_version,provisioning_state
		FROM content_types WHERE namespace='scale' OR (namespace='core' AND api_key IN ('page','post'))
		ORDER BY CASE WHEN namespace='scale' THEN 0 WHEN api_key='page' THEN 1 ELSE 2 END,api_key`)
	if err != nil {
		t.Fatal(err)
	}
	type definition struct {
		typeID, siteID uuid.UUID
		namespace      string
		key, state     string
		version        int64
	}
	definitions := make([]definition, 0, types)
	for rows.Next() {
		var d definition
		if err = rows.Scan(&d.typeID, &d.siteID, &d.namespace, &d.key, &d.version, &d.state); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		definitions = append(definitions, d)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		t.Fatal(err)
	}
	if err = rows.Close(); err != nil {
		t.Fatal(err)
	}
	if len(definitions) != types {
		t.Fatalf("restored original types=%d want=%d", len(definitions), types)
	}
	site := definitions[0].siteID
	var host uuid.UUID
	allSnapshots, allGroups, allPublic := 0, 0, 0
	for index, d := range definitions {
		activeVersion := int64(1)
		if index == 0 {
			activeVersion = 3
		}
		namespace, key := scaleFixtureType(index, types)
		if d.siteID != site || d.namespace != namespace || d.key != key || d.state != "active" || d.version != activeVersion {
			t.Fatalf("invalid restored type %d: %+v", index, d)
		}
		count := items / types
		if index < items%types {
			count++
		}
		snapshots := count/3*6 + (count%3)*(count%3+1)/2
		allSnapshots += snapshots
		allGroups += (count + 1) / 2
		allPublic += count - count/10
		restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM content_items WHERE type_id=?", count, s.id(d.typeID))
		restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM published_items WHERE type_id=?", count, s.id(d.typeID))
		restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM published_items WHERE type_id=? AND noimageindex=FALSE", count, s.id(d.typeID))
		restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM published_items WHERE type_id=? AND visibility='public'", count-count/10, s.id(d.typeID))
		restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM published_items WHERE type_id=? AND excerpt IS NOT NULL", count/5*2+min(count%5, 2), s.id(d.typeID))
		restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM content_items WHERE type_id=? AND locale='en'", (count+1)/2, s.id(d.typeID))
		restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM content_items WHERE type_id=? AND locale='uk'", count/2, s.id(d.typeID))
		restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM article_revisions WHERE type_id=?", snapshots, s.id(d.typeID))
		restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM published_field_values WHERE type_id=?", (count-count/10)*3, s.id(d.typeID))
		// The first public English item in every original type has revision 1.
		selection, err := s.ListPublished(ctx, ArchiveQuery{SiteID: site, TypeID: d.typeID, Locale: "en", Limit: 1})
		if err != nil || len(selection) != 1 {
			t.Fatalf("restored type %d listing: rows=%d err=%v", index, len(selection), err)
		}
		articles, err := s.LoadPublishedArticles(ctx, site, selection)
		if err != nil || len(articles) != 1 {
			t.Fatalf("restored type %d hydration: rows=%d err=%v", index, len(articles), err)
		}
		article := articles[0]
		if index == 0 {
			host = article.HostID
		}
		text := fmt.Sprintf("Fixture %d 0 revision 1", index)
		authoredExcerpt := "Authored field notes for " + text
		publicExcerpt := authoredExcerpt
		path := scaleFixturePath(index, 0)
		if d.namespace == "core" && d.key == "page" {
			path = scaleBlogPath
			if items/types >= minStickyScalePosts {
				publicExcerpt = ""
			}
		}
		if article.Title != text || article.Path != path || article.Revision != 1 || article.Generation != 1 || article.SchemaVersion != 1 {
			t.Fatalf("restored type %d projection mismatch: %+v", index, article.PublishedItem)
		}
		blocks := content.PublicBlocks(article.Body)
		if len(blocks) != 1 || blocks[0].Text != text || article.Excerpt != publicExcerpt ||
			selection[0].Excerpt != publicExcerpt || content.ReadExcerpt(article.Body) != authoredExcerpt {
			t.Fatalf("restored type %d body mismatch: %s (%v)", index, article.Body, err)
		}
		snapshot, err := s.GetRevision(ctx, article.ContentID, d.typeID, 1)
		if err != nil || len(snapshot.Values) != 3 || snapshot.Title != text {
			t.Fatalf("restored type %d immutable snapshot mismatch: values=%d err=%v", index, len(snapshot.Values), err)
		}
		if index == 0 {
			status, err := s.TypeSchemaStatus(ctx, site, d.typeID)
			if err != nil || status.Update != nil || len(status.Definition.Fields) != 3 || !status.Definition.Fields[2].Filterable || snapshot.SchemaVersion != 1 {
				t.Fatalf("restored schema update or retained revision mismatch: %v", err)
			}
			fields := status.Definition.Fields
			filter := FilterExpr{Op: "any", FieldID: fields[1].ID, Children: []FilterExpr{{Op: "eq", FieldID: fields[2].ID, Value: int64(2000)}}}
			results, err := s.ListPublished(ctx, ArchiveQuery{SiteID: site, TypeID: d.typeID, Locale: "en", Filter: &filter, Limit: 1})
			if err != nil || len(results) != 1 || results[0].ContentID != article.ContentID {
				t.Fatalf("restored nested filter lost its selected revision: %v", err)
			}
		}
	}
	for _, locale := range []string{"en", "uk"} {
		profile, err := s.PublicSiteProfile(ctx, site, host, locale)
		if err != nil || profile != scaleSiteProfile(locale) {
			t.Fatalf("restored %s profile=%+v: %v", locale, profile, err)
		}
	}
	gate, _, err := s.ReadArticleRender(ctx, site, host, scaleFixturePath(0, 0), false, nil)
	if err != nil || gate.SiteProfile != scaleSiteProfile("en") {
		t.Fatalf("restored article gate profile=%+v: %v", gate.SiteProfile, err)
	}
	t.Log("native restore preserved exact English and Ukrainian profiles and the localized article gate")
	postCount := items / types
	pins := postCount/scalePinInterval*4 + max(0, min(postCount%scalePinInterval-20, 4))
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM published_items WHERE type_id=? AND visibility='public' AND sticky=TRUE",
		pins, s.id(definitions[types-1].typeID))
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM published_items WHERE sticky=TRUE", pins)
	if postCount >= minStickyScalePosts {
		verifyScaleStickyArchives(t, ctx, s, site, host, definitions[types-1].typeID, types-1, postCount, false)
	}
	writeModes := [...]string{"display", "indexed"}
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM article_revisions", allSnapshots+len(writeModes)*(scaleWriteSamples+1))
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM content_types", types+len(writeModes))
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM content_items", items+len(writeModes))
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM published_items", items+len(writeModes))
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM translation_groups", allGroups+len(writeModes))
	checkSearchUpgradeSelections(t, ctx, s, items+len(writeModes), allPublic+len(writeModes))
	verifyRestoredScaleSearch(t, ctx, s, site, host)
	menu, err := s.NavigationMenu(ctx, site, "en", "primary")
	if err != nil || menu.Version != 1 || len(menu.Entries) == 0 {
		t.Fatalf("restored navigation definition: version=%d entries=%d err=%v", menu.Version, len(menu.Entries), err)
	}
	links, err := s.PublicNavigation(ctx, site, host, "en", "primary")
	if err != nil || len(links) != len(menu.Entries) {
		t.Fatalf("restored navigation resolved %d of %d links: %v", len(links), len(menu.Entries), err)
	}
	for i, entry := range menu.Entries {
		if links[i].Label != entry.Label || links[i].URL == "" || entry.ContentID == nil {
			t.Fatal("restored menu lost an article link or its editorial order")
		}
	}
	for _, mode := range writeModes {
		verifyScaleWriteSample(t, ctx, s, site, mode)
	}
	t.Logf("restored scale fixture verified original_types=%d localized_items=%d immutable_snapshots=%d", types, items, allSnapshots)
}

func verifyRestoredScaleSearch(t *testing.T, ctx context.Context, s *Store, site, host uuid.UUID) {
	t.Helper()
	publicQuery := ArchiveQuery{SiteID: site, HostID: host, Locale: "uk", Limit: 2}
	public, err := s.SearchPublished(ctx, publicQuery, scalePublicSearchNeedle)
	if err != nil || len(public) != 1 {
		t.Fatalf("restored selective public search: rows=%d err=%v", len(public), err)
	}
	item := public[0]
	if item.Revision != 1 || item.Generation != 1 || item.Path != "/fixture-0-1" {
		t.Fatal("restored search returned a different publication selection")
	}
	resolved, redirect, err := s.ResolvePublic(ctx, site, host, item.Path)
	if err != nil || redirect || resolved.ContentID != item.ContentID || resolved.Revision != item.Revision || resolved.Generation != item.Generation {
		t.Fatalf("restored search route mismatch: redirect=%t err=%v", redirect, err)
	}
	scope := EditorialScope{SiteID: site, Reach: LocaleReach("uk")}
	drafts, err := s.SearchEditorial(ctx, scope, uuid.Nil, 2, scaleDraftSearchNeedle)
	if err != nil || len(drafts) != 1 || drafts[0].ContentID != item.ContentID || drafts[0].DraftRevision != 2 {
		t.Fatalf("restored search did not select the current draft: rows=%d err=%v", len(drafts), err)
	}
	if results, err := s.SearchPublished(ctx, publicQuery, scaleDraftSearchNeedle); err != nil || len(results) != 0 {
		t.Fatalf("restored public search matched a draft-only word: rows=%d err=%v", len(results), err)
	}
	if results, err := s.SearchEditorial(ctx, scope, uuid.Nil, 2, scalePublicSearchNeedle); err != nil || len(results) != 0 {
		t.Fatalf("restored editorial search matched a prior-revision word: rows=%d err=%v", len(results), err)
	}
}

func verifyScaleWriteSample(t *testing.T, ctx context.Context, s *Store, site uuid.UUID, mode string) {
	t.Helper()
	var writeType uuid.UUID
	if err := s.db.QueryRowContext(ctx, s.bind("SELECT type_id FROM content_types WHERE site_id=? AND namespace='scale-writes' AND api_key=? AND provisioning_state='active' AND active_schema_version=1"), s.id(site), mode).Scan(&writeType); err != nil {
		t.Fatalf("restored production write sample type: %v", err)
	}
	selection, err := s.ListPublished(ctx, ArchiveQuery{SiteID: site, TypeID: writeType, Locale: "en", Limit: 2})
	if err != nil || len(selection) != 1 {
		t.Fatalf("restored production write sample listing: rows=%d err=%v", len(selection), err)
	}
	articles, err := s.LoadPublishedArticles(ctx, site, selection)
	if err != nil || len(articles) != 1 {
		t.Fatalf("restored production write sample hydration: rows=%d err=%v", len(articles), err)
	}
	article := articles[0]
	const lastRevision = scaleWriteSamples + 1 // Includes the initial unpublished draft.
	wantExcerpt := scaleWriteExcerpt(scaleWriteSamples - 1)
	if article.Revision != lastRevision || article.Generation != scaleWriteSamples || article.Title != fmt.Sprintf("Large draft %d", scaleWriteSamples-1) ||
		selection[0].Excerpt != wantExcerpt || article.Excerpt != wantExcerpt || content.ReadExcerpt(article.Body) != wantExcerpt {
		t.Fatalf("restored production write selection mismatch: %+v body=%s", article.PublishedItem, article.Body)
	}
	resolved, redirect, err := s.ResolvePublic(ctx, site, article.HostID, article.Path)
	if err != nil || redirect || resolved.ContentID != article.ContentID || resolved.Revision != article.Revision || resolved.Generation != article.Generation {
		t.Fatalf("restored production route does not select current publication: redirect=%t err=%v", redirect, err)
	}
	snapshot, err := s.GetRevision(ctx, article.ContentID, writeType, lastRevision)
	if err != nil || len(snapshot.Values) != 1000 {
		t.Fatalf("restored large draft metadata: values=%d err=%v", len(snapshot.Values), err)
	}
	facts := 0
	if mode == "indexed" {
		facts = 1000
		// All hundred publications changed the same integer. A correct row
		// count alone would miss a restored index retaining its old payload.
		const finalYear = 2000 + scaleWriteSamples
		var edited FieldValue
		for _, value := range snapshot.Values {
			if value.Integer != nil && *value.Integer == finalYear {
				edited = value
				break
			}
		}
		if edited.ParentID == nil {
			t.Fatal("restored revision lost the edited repeater value")
		}
		restoredScaleCount(t, ctx, s, `SELECT COUNT(*) FROM published_field_values v
			JOIN published_field_values parent ON parent.content_id=v.content_id AND parent.value_id=v.parent_value_id
			WHERE v.content_id=? AND v.revision=? AND v.publication_generation=? AND v.value_id=?
			AND v.parent_value_id=? AND v.integer_value=? AND parent.state='container' AND parent.ordinal=0`,
			1, s.id(article.ContentID), lastRevision, scaleWriteSamples, s.id(edited.ID), s.id(*edited.ParentID), finalYear)
	}
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM article_revisions WHERE type_id=?", lastRevision, s.id(writeType))
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM published_field_values WHERE type_id=?", facts, s.id(writeType))
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM audit_entries WHERE content_id=?", scaleWriteSamples, s.id(article.ContentID))
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM outbox WHERE content_id=?", scaleWriteSamples, s.id(article.ContentID))
}

func restoredScaleCount(t *testing.T, ctx context.Context, s *Store, query string, want int, args ...any) {
	t.Helper()
	var got int
	if err := s.db.QueryRowContext(ctx, s.bind(query), args...).Scan(&got); err != nil {
		t.Fatalf("read restored fixture count: %v", err)
	}
	if got != want {
		t.Fatalf("restored fixture count=%d want=%d for %s", got, want, query)
	}
}
