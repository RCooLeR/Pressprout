package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func grantIn(role string, gardens []uuid.UUID, locales ...string) storage.Grant {
	return storage.Grant{Role: role, AllGardens: len(gardens) == 0, Gardens: gardens, AllLocales: len(locales) == 0, Locales: locales, AllTypes: true}
}

// TestGardenTermsContract lets an account manage the categories and tags of its
// own garden, in the desk, with a key and as an agent, and of no other.
func TestGardenTermsContract(t *testing.T) {
	site := newAgentSite(t)
	admin := site.administrator("terms-admin")
	north, south := site.garden(admin, "north"), site.garden(admin, "south")
	site.role("terms", "content", "taxonomy", "agents")
	person := site.person("terms-north", grantIn("custom:terms", []uuid.UUID{north}))
	limited := site.person("terms-ja", grantIn("custom:terms", []uuid.UUID{north}, "ja"))
	term := func(garden uuid.UUID, kind, slug string) uuid.UUID {
		t.Helper()
		created, err := site.store.RegisterTaxonomyTerm(site.ctx, storage.TaxonomyTermInput{SiteID: site.installed.SiteID, GardenID: garden, Kind: kind, Locale: "en", Label: slug, Slug: slug})
		site.must(err)
		return created.ID
	}
	foreign, main := term(south, "tag", "southern"), term(uuid.Nil, "tag", "central")

	var created storage.TaxonomyTerm
	body := map[string]any{"garden_id": north, "kind": "category", "locale": "en", "label": "Reports", "slug": "reports"}
	site.must(json.Unmarshal(site.desk(http.MethodPost, "/api/v1/taxonomy/terms", person.token, "", body, 201).Body.Bytes(), &created))
	if created.GardenID != north {
		t.Fatalf("new category: %+v", created)
	}
	for name, garden := range map[string]any{"another garden": south, "the main garden": site.installed.HostID} {
		body["garden_id"], body["slug"] = garden, "elsewhere"
		if answer := site.desk(http.MethodPost, "/api/v1/taxonomy/terms", person.token, "", body, 403); !json.Valid(answer.Body.Bytes()) {
			t.Errorf("%s: %s", name, answer.Body)
		}
	}
	delete(body, "garden_id")
	site.desk(http.MethodPost, "/api/v1/taxonomy/terms", person.token, "", body, 422)
	body["garden_id"] = north
	site.desk(http.MethodPost, "/api/v1/taxonomy/terms", limited.token, "", body, 403)

	state := func(label, slug string) map[string]any {
		return map[string]any{"label": label, "slug": slug, "description": "", "parent_id": uuid.Nil}
	}
	rename := func(id uuid.UUID, kind, from, slug string) map[string]any {
		return map[string]any{"kind": kind, "locale": "en", "label": "Renamed", "slug": slug, "expected_state": state(from, slug)}
	}
	site.desk(http.MethodPut, "/api/v1/taxonomy/terms/"+created.ID.String(), person.token, "", rename(created.ID, "category", "Reports", "reports"), 200)
	for _, id := range []uuid.UUID{foreign, main, uuid.New()} {
		path := "/api/v1/taxonomy/terms/" + id.String()
		site.desk(http.MethodPut, path, person.token, "", rename(id, "tag", "x", "x"), 404)
		site.desk(http.MethodDelete, path+"?locale=en", person.token, "", map[string]any{"expected_state": state("x", "x")}, 404)
		for _, part := range []string{"/usage?locale=en", "/aliases?locale=en", "/translations"} {
			site.desk(http.MethodGet, path+part, person.token, "", nil, 404)
		}
		site.desk(http.MethodPost, path+"/translations", person.token, "", map[string]any{"locale": "uk", "label": "Копія", "slug": "copy"}, 404)
	}
	site.desk(http.MethodPost, "/api/v1/taxonomy/terms/"+created.ID.String()+"/translations", person.token, "", map[string]any{"locale": "uk", "label": "Звіти", "slug": "zvity"}, 201)

	agent := person.connect("content", "taxonomy")
	if tools := agent.tools(""); !tools["createTaxonomyTerm"] || !tools["deleteTaxonomyTerm"] {
		t.Fatal("the agent has no tools for terms")
	}
	agent.call("createTaxonomyTerm", map[string]any{"garden_id": north, "kind": "tag", "locale": "en", "label": "Fresh", "slug": "fresh"}, nil)
	agent.refused("createTaxonomyTerm", map[string]any{"garden_id": south, "kind": "tag", "locale": "en", "label": "Fresh", "slug": "fresh"}, "needs the taxonomy capability")
	agent.refused("deleteTaxonomyTerm", map[string]any{"term_id": foreign, "locale": "en", "expected_state": state("southern", "southern")}, "")
	if tools := limited.connect("content").tools(""); tools["createTaxonomyTerm"] {
		t.Fatal("an account of one language got tools for terms")
	}

	// A menu of another garden links the category, so deleting it would change that menu.
	entry := storage.NavigationEntry{Label: "Reports", TermID: &created.ID}
	_, err := site.store.SaveNavigationMenuInGarden(site.ctx, site.installed.SiteID, south, admin.id, "en", "footer", 0, []storage.NavigationEntry{entry})
	site.must(err)
	remove := map[string]any{"expected_state": state("Renamed", "reports")}
	path := "/api/v1/taxonomy/terms/" + created.ID.String() + "?locale=en"
	site.desk(http.MethodDelete, path, person.token, "", remove, 409)
	_, err = site.store.SaveNavigationMenuInGarden(site.ctx, site.installed.SiteID, south, admin.id, "en", "footer", 1, nil)
	site.must(err)
	if status := site.desk(http.MethodDelete, path, person.token, "", remove, 200); status.Code != 200 {
		t.Fatal(status.Body)
	}
}

// TestDelegatedReadingContract connects agents and keys for people who may only
// read, or only edit their own articles. Each connection does what its person
// may do, and nothing else.
func TestDelegatedReadingContract(t *testing.T) {
	site := newAgentSite(t)
	admin := site.administrator("reading-admin")
	host := site.installed.HostID
	site.role("writer", "content", "agents")
	site.role("reader", "view", "agents")
	site.role("columnist", "own_content", "agents")
	english := site.page(admin.id, host, "en", "original")
	read := func(id uuid.UUID) map[string]any { return map[string]any{"content_id": id} }
	edit := func(id uuid.UUID) map[string]any {
		return map[string]any{"content_id": id, "if_match": `"1"`, "changes": map[string]any{"title": "Changed"}}
	}

	// A translator writes Japanese and may read English.
	translator := site.person("translator-ja", grantIn("custom:writer", nil, "ja"), grantIn("custom:reader", nil, "en"))
	agent := translator.connect("content")
	agent.call("get_article", read(english.ContentID), nil)
	agent.refused("save_article", edit(english.ContentID), "")
	agent.call("createTranslation", map[string]any{"content_id": english.ContentID, "expected_version": 1, "locale": "ja", "title": "原文", "slug": "original", "source_revision": 1, "body": map[string]any{"format": "pressprout.blocks", "version": 1, "blocks": []any{}}, "values": []any{}, "term_ids": []any{}}, nil)

	// Somebody who may only view gets a connection that only reads.
	reader := site.person("reader", grantIn("custom:reader", nil))
	agent = reader.connect("content")
	agent.call("get_article", read(english.ContentID), nil)
	agent.refused("save_article", edit(english.ContentID), "")
	tools := agent.tools("")
	for _, name := range []string{"createDraft", "publish", "trashArticle", "createTaxonomyTerm", "upload_media", "saveEditorialSEO"} {
		if tools[name] {
			t.Errorf("a reader's agent has %s", name)
		}
	}
	for _, scope := range []string{"seo", "publish", "media", "settings"} {
		if slices.Contains(storage.AgentEligibleScopes(storage.UserGrant{UserID: reader.id, Grants: []storage.Grant{{Role: "custom:reader", Capabilities: 0, AllGardens: true, AllLocales: true, AllTypes: true}}}), scope) {
			t.Errorf("a reader is offered %s", scope)
		}
	}
	issued, err := site.store.CreatePersonalKey(site.ctx, reader.authority, "Reader", storage.PersonalKeyPolicy{Capabilities: []string{"content"}, ExpiresAt: time.Now().Add(time.Hour)})
	site.must(err)
	key := testAgent{agentAccount: reader, bearer: issued.Credential}
	key.call("get_article", read(english.ContentID), nil)
	key.refused("save_article", edit(english.ContentID), "")
	if _, err := site.store.CreatePersonalKey(site.ctx, reader.authority, "Too much", storage.PersonalKeyPolicy{Capabilities: []string{"publish"}, ExpiresAt: time.Now().Add(time.Hour)}); err == nil {
		t.Error("a reader made a key that publishes")
	}

	// An author edits the own article and does not even see others.
	author := site.person("columnist", grantIn("custom:columnist", nil))
	own := site.page(author.id, host, "en", "column")
	agent = author.connect("content")
	agent.call("save_article", edit(own.ContentID), nil)
	agent.refused("get_article", read(english.ContentID), "unavailable")
	agent.refused("save_article", edit(english.ContentID), "unavailable")
	var list struct {
		Items []struct {
			ContentID uuid.UUID `json:"content_id"`
		}
	}
	agent.call("listArticles", map[string]any{}, &list)
	if len(list.Items) != 1 || list.Items[0].ContentID != own.ContentID {
		t.Fatalf("an author's agent lists %+v", list)
	}
	if tools := agent.tools(""); tools["publish"] || !tools["createDraft"] {
		t.Fatalf("an author's agent: publish %v, createDraft %v", tools["publish"], tools["createDraft"])
	}

	// Read-only viewers cannot comment on reviews unless granted the comment capability.
	site.role("commenter", "view", "comment", "agents")
	commenter := site.person("commenter", grantIn("custom:commenter", nil))
	reviewed, err := site.store.SubmitEditorialReview(site.ctx, storage.EditorialReviewRequest{SiteID: site.installed.SiteID, ContentID: english.ContentID, Revision: 1, ActorID: admin.id, ExpectedVersion: 1})
	site.must(err)
	comments := fmt.Sprintf("/api/v1/content/%s/reviews/%d/comments", english.ContentID, reviewed.Revision)
	comment := func() map[string]any {
		return map[string]any{"request_id": uuid.New(), "body": "The second figure is from last year."}
	}
	site.desk(http.MethodPost, comments, reader.token, "", comment(), 403)
	site.desk(http.MethodPost, comments, commenter.token, "", comment(), 201)
	site.desk(http.MethodPost, comments, author.token, "", comment(), 404)
	other := site.person("reader-ja", grantIn("custom:reader", nil, "ja"))
	site.desk(http.MethodPost, comments, other.token, "", comment(), 404)
	readers := reader.connect("content")
	if readers.tools("")["decideEditorialReview"] {
		t.Error("a reader's agent may decide a review")
	}
	if readers.tools("")["appendEditorialReviewComment"] {
		t.Error("a read-only reader's agent may comment on a review")
	}
	readers.refused("appendEditorialReviewComment", map[string]any{"content_id": english.ContentID, "revision": 1, "request_id": uuid.New(), "body": "Blocked."}, "")
	commenters := commenter.connect("content")
	if commenters.tools("")["decideEditorialReview"] {
		t.Error("a commenter's agent may decide a review")
	}
	commenters.call("appendEditorialReviewComment", map[string]any{"content_id": english.ContentID, "revision": 1, "request_id": uuid.New(), "body": "Checked."}, nil)
}
