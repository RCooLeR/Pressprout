package httpapi

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestShortAgentAnswersContract edits an article with nothing but the short IDs
// that an agent reads. A personal key still gets every member with full IDs.
func TestShortAgentAnswersContract(t *testing.T) {
	site := newAgentSite(t)
	person := site.administrator("short-answers")
	agent := person.connect("content", "publish")
	typeID, title, blocks, card, text, items, name := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	site.must(site.store.ProvisionType(site.ctx, storage.TypeDefinition{SiteID: site.installed.SiteID, TypeID: typeID, Namespace: "short", Key: "story", Label: "Story", Fields: []storage.FieldDefinition{
		{ID: title, Key: "kicker", Kind: "text", MaxLength: 80},
		{ID: blocks, Key: "blocks", Kind: "container", Layout: "flexible", OneLayout: true, MaxRows: 20},
		{ID: card, ParentID: blocks, Key: "card", Kind: "container", Layout: "layout"},
		{ID: text, ParentID: card, Key: "text", Kind: "text", MaxLength: 200},
		{ID: items, ParentID: card, Key: "items", Kind: "container", Layout: "repeater", MaxRows: 5},
		{ID: name, ParentID: items, Key: "name", Kind: "text", MaxLength: 40},
	}}))
	tail := func(id uuid.UUID) string { return id.String()[28:] }

	var schema struct {
		Data struct{ Fields string }
	}
	agent.call("typeSchema", map[string]any{"type_id": typeID}, &schema)
	for _, line := range []string{"kicker " + tail(title) + " text max 80", " card " + tail(card) + " block", "   name " + tail(name) + " text max 40"} {
		if !strings.Contains(schema.Data.Fields, line) {
			t.Fatalf("outline misses %q:\n%s", line, schema.Data.Fields)
		}
	}
	agent.call("typeSchema", map[string]any{"type_id": typeID, "under": tail(items)}, &schema)
	if schema.Data.Fields != "name "+tail(name)+" text max 40" {
		t.Fatalf("fields below items: %q", schema.Data.Fields)
	}

	// A new draft with the short ID of a field, then a block below the short ID of its list.
	var created struct {
		ContentID uuid.UUID `json:"content_id"`
	}
	agent.call("createDraft", map[string]any{"type_id": typeID, "locale": "en", "title": "Story", "slug": "story",
		"values": []any{map[string]any{"field_id": tail(title), "kind": "text", "state": "scalar", "text_value": "Before"}}}, &created)
	id := created.ContentID.String()
	read := func() map[string]any {
		t.Helper()
		var article map[string]any
		agent.call("get_article", map[string]any{"content_id": id}, &article)
		return article
	}
	article := read()
	kicker := article["kicker"].(map[string]any)
	if kicker["text"] != "Before" || len(kicker["id"].(string)) != 8 || article["draft_revision"] != 1.0 || article["content_id"] != id {
		t.Fatalf("content view: %v", article)
	}
	var receipt struct {
		ETag  string
		Added []struct {
			ValueID string `json:"value_id"`
			Field   string
		} `json:"added_values"`
		Updated int `json:"updated_count"`
	}
	agent.call("save_article", map[string]any{"content_id": id, "if_match": article["etag"], "changes": map[string]any{
		"set_values": []any{map[string]any{"value_id": kicker["id"], "text_value": "After"}},
		"add_values": []any{map[string]any{"field_id": tail(card), "children": []any{map[string]any{"field_id": tail(text), "text_value": "First"},
			map[string]any{"field_id": tail(items), "children": []any{map[string]any{"field_id": tail(name), "text_value": "One"}}}}}}}}, &receipt)
	if receipt.Updated != 1 || len(receipt.Added) < 4 || slices.ContainsFunc(receipt.Added, func(value struct {
		ValueID string `json:"value_id"`
		Field   string
	}) bool {
		return len(value.ValueID) != 8 || value.Field == ""
	}) {
		t.Fatalf("receipt: %+v", receipt)
	}

	// IDs from the first read stay valid after the article changed.
	agent.call("save_article", map[string]any{"content_id": id, "if_match": receipt.ETag, "changes": map[string]any{
		"set_values": []any{map[string]any{"value_id": kicker["id"], "text_value": "Again"}}}}, &receipt)
	article = read()
	block := article["blocks"].([]any)[0].(map[string]any)
	if article["kicker"].(map[string]any)["text"] != "Again" || block["text"].(map[string]any)["text"] != "First" {
		t.Fatalf("after two saves: %v", article)
	}
	var found struct {
		Matches []struct {
			ValueID string `json:"value_id"`
			BlockID string `json:"block_id"`
			FieldID string `json:"field_id"`
			Path    string
		}
	}
	agent.call("get_article", map[string]any{"content_id": id, "find": "one"}, &found)
	if len(found.Matches) != 1 || len(found.Matches[0].ValueID) != 8 || found.Matches[0].BlockID != block["id"] || found.Matches[0].FieldID != "" {
		t.Fatalf("search in the article: %+v", found)
	}
	agent.call("get_article", map[string]any{"content_id": id, "block": block["id"]}, nil)
	agent.refused("get_article", map[string]any{"content_id": id, "block": "deadbeef"}, "not found")
	agent.refused("save_article", map[string]any{"content_id": id, "if_match": receipt.ETag, "changes": map[string]any{"remove_values": []string{"deadbeef"}}}, `ends in "deadbeef"`)
	agent.refused("save_article", map[string]any{"content_id": uuid.New(), "if_match": `"1"`, "changes": map[string]any{"remove_values": []string{"deadbeef"}}}, "unavailable")
	agent.call("save_article", map[string]any{"content_id": id, "if_match": receipt.ETag, "changes": map[string]any{"title": "deadbeef", "remove_values": []any{block["id"]}}}, &receipt)
	if article = read(); article["blocks"] != nil || article["title"] != "deadbeef" {
		t.Fatalf("after removing the block: %v", article)
	}

	// Lists: one address for the garden, and no state for what is simply published.
	for _, slug := range []string{"one", "two", "four", "five", "six", "seven", "eight", "nine", "ten", "three"} {
		draft, err := site.store.CreateDraft(site.ctx, storage.CreateDraftInput{SiteID: site.installed.SiteID, GardenID: site.installed.HostID, TypeID: site.installed.PageTypeID,
			OwnerID: person.id, EditorID: person.id, Locale: "en", Title: slug, Slug: slug, Body: []byte(`[]`)})
		site.must(err)
		if slug == "three" {
			continue
		}
		_, err = site.store.Publish(site.ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site.installed.SiteID, ContentID: draft.ContentID, ActorID: person.id, ExpectedVersion: 1},
			HostID: site.installed.HostID, Revision: 1, Path: "/" + slug, Visibility: "public"})
		site.must(err)
	}
	var list struct {
		PublicURLs map[string]string `json:"public_urls"`
		EveryItem  map[string]any    `json:"every_item"`
		Items      []map[string]any
	}
	short := agent.call("listArticles", map[string]any{"type_key": "page"}, &list)
	states := map[any]any{}
	for _, item := range list.Items {
		states[item["title"]] = item["state"]
	}
	if len(list.Items) != 10 || states["one"] != nil || states["three"] != "draft" || list.EveryItem["type"] != "page" || list.EveryItem["type_id"] != site.installed.PageTypeID.String() || list.EveryItem["garden_id"] != site.installed.HostID.String() || len(list.PublicURLs) != 1 {
		t.Fatalf("compact list: %s", short)
	}
	full := agent.call("listArticles", map[string]any{"type_key": "page", "view": "full"}, nil)
	if len(short) >= len(full) {
		t.Errorf("the compact ten-row list has %d bytes, the full one %d", len(short), len(full))
	}
	// The shared type_id adds a fixed 49-byte dictionary entry. Keep the tiny
	// ten-row content check above and measure the twofold saving on a full page.
	for _, slug := range []string{"eleven", "twelve", "thirteen", "fourteen", "fifteen", "sixteen", "seventeen", "eighteen", "nineteen", "twenty"} {
		draft, err := site.store.CreateDraft(site.ctx, storage.CreateDraftInput{SiteID: site.installed.SiteID, GardenID: site.installed.HostID, TypeID: site.installed.PageTypeID,
			OwnerID: person.id, EditorID: person.id, Locale: "en", Title: slug, Slug: slug, Body: []byte(`[]`)})
		site.must(err)
		_, err = site.store.Publish(site.ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site.installed.SiteID, ContentID: draft.ContentID, ActorID: person.id, ExpectedVersion: 1},
			HostID: site.installed.HostID, Revision: 1, Path: "/" + slug, Visibility: "public"})
		site.must(err)
	}
	short = agent.call("listArticles", map[string]any{"type_key": "page", "limit": 20}, &list)
	full = agent.call("listArticles", map[string]any{"type_key": "page", "view": "full", "limit": 20}, nil)
	if len(list.Items) != 20 || len(short)*2 > len(full) {
		t.Errorf("the compact twenty-row list has %d items and %d bytes, the full one %d", len(list.Items), len(short), len(full))
	}

	issued, err := site.store.CreatePersonalKey(site.ctx, person.authority, "Program", storage.PersonalKeyPolicy{Capabilities: []string{"content"}, ExpiresAt: time.Now().Add(time.Hour)})
	site.must(err)
	program := testAgent{agentAccount: person, bearer: issued.Credential}
	var complete struct {
		Article struct {
			Values []storage.FieldValue
		}
	}
	program.call("get_article", map[string]any{"content_id": id}, &complete)
	if len(complete.Article.Values) != 1 || complete.Article.Values[0].FieldID != title {
		t.Fatalf("a personal key reads %+v", complete)
	}
	if text := program.call("listArticles", map[string]any{"type_key": "page"}, nil); strings.Contains(text, "every_item") || !strings.Contains(text, `"type_id"`) {
		t.Fatalf("a personal key lists %s", text)
	}
	site.desk(http.MethodGet, "/api/v1/content/"+id, person.token, "", nil, http.StatusOK)
}
