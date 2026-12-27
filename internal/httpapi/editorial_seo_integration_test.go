package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestEditorialSEODraftHTTPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, articleType, pageType := uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: articleType, Namespace: "desk", Key: "article", Label: "Article"}))
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: pageType, Namespace: "desk", Key: "page", Label: "Page"}))
	must(store.EnableReusableSections(ctx, site))
	identity := access.New(store)
	password := uuid.NewString()
	login := func(name string, role access.Role, locale string) (uuid.UUID, string) {
		t.Helper()
		user, err := identity.CreateUser(ctx, site, name, password, role, locale, role == access.Admin)
		must(err)
		session, err := identity.SignIn(ctx, site, name, password)
		must(err)
		return user, session.Token
	}
	_, admin := login("seo-admin", access.Admin, "")
	author, cookie := login("seo-author", access.Translator, "en")
	_, publisher := login("seo-publisher", access.Publisher, "")
	_, otherLocale := login("seo-other-locale", access.Translator, "uk")
	body := json.RawMessage(`{"format":"pressprout.blocks","version":1,
		"seo":{"title":"Original SEO title","description":"Keep this description","noindex":true,"noarchive":true},
		"blocks":[{"id":"` + uuid.NewString() + `","type":"core.paragraph","version":1,"attrs":{"text":"Private draft text"}}]}`)
	create := func(typ uuid.UUID, locale, slug string, body json.RawMessage) storage.Snapshot {
		t.Helper()
		draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: author, EditorID: author,
			Locale: locale, Slug: slug, Title: "Display title", Body: body})
		must(err)
		return draft
	}
	legacy := create(pageType, "en", "legacy", json.RawMessage(`[{"type":"paragraph","text":"Legacy body"}]`))
	first := create(articleType, "en", "first", body)
	create(articleType, "uk", "uk", body)
	second := create(articleType, "en", "second", body)
	section := create(storage.SectionTypeID(site), "en", "section", body)
	origin, _ := url.Parse("https://desk.example")
	api, err := New(Config{SiteID: site, HostID: uuid.New(), Store: store, AdminOrigin: origin, PublicOrigin: origin})
	must(err)
	request := editorialAIRequest(t, &api, origin)
	const draftsURL = "/api/v1/seo/drafts"
	const filtered = draftsURL + "?locale=en&type=article&limit=1"
	var page uuidPage[storage.EditorialSEODraft]
	request("GET", draftsURL, "", "", nil, 401)
	request("GET", draftsURL, publisher, "", nil, 403)
	if reply := request("GET", draftsURL+"?locale=uk", cookie, "", nil, 200); strings.TrimSpace(reply.Body.String()) != `{"items":[]}` {
		t.Fatalf("drafts outside the account's language: %s", reply.Body)
	}
	request("GET", draftsURL+"?after=invalid", cookie, "", nil, 400)
	request("GET", draftsURL+"?type=article&type=page", cookie, "", nil, 400)
	pageReply := request("GET", filtered, admin, "", nil, 200)
	must(json.Unmarshal(pageReply.Body.Bytes(), &page))
	if len(page.Items) != 1 || page.Next != page.Items[0].ContentID || page.Next == uuid.Nil || !page.Items[0].Editable ||
		page.Items[0].Locale != "en" || page.Items[0].TypeKey != "article" || page.Items[0].Title != "Display title" ||
		page.Items[0].SEO.Title != "Original SEO title" || strings.Contains(pageReply.Body.String(), "Private draft text") {
		t.Fatal("invalid first draft SEO page")
	}
	var next uuidPage[storage.EditorialSEODraft]
	must(json.Unmarshal(request("GET", filtered+"&after="+page.Next.String(), admin, "", nil, 200).Body.Bytes(), &next))
	if len(next.Items) != 1 || next.Next != uuid.Nil ||
		!(page.Items[0].ContentID == first.ContentID && next.Items[0].ContentID == second.ContentID ||
			page.Items[0].ContentID == second.ContentID && next.Items[0].ContentID == first.ContentID) {
		t.Fatal("filtered pages did not contain the two eligible drafts")
	}
	next = uuidPage[storage.EditorialSEODraft]{}
	must(json.Unmarshal(request("GET", draftsURL+"?type=page", cookie, "", nil, 200).Body.Bytes(), &next))
	if len(next.Items) != 1 || next.Items[0].ContentID != legacy.ContentID || next.Items[0].Editable {
		t.Fatal("legacy draft should be visible as read-only")
	}
	empty := request("GET", draftsURL+"?type=Article", cookie, "", nil, 200)
	if strings.TrimSpace(empty.Body.String()) != `{"items":[]}` {
		t.Fatal("type key filter should be exact and return an empty page")
	}

	path := "/api/v1/content/" + first.ContentID.String()
	seoURL := path + "/seo"
	publication := request("POST", path+"/publication", publisher, versionTag(first.Version),
		map[string]any{"revision": first.Revision, "path": "/en/first", "visibility": "public"}, 200)
	tag := publication.Header().Get("ETag")
	patch := json.RawMessage(`{"title":"","noindex":false}`)
	request("PATCH", seoURL, cookie, "", patch, 428)
	request("PATCH", seoURL, cookie, "W/"+tag, patch, 412)
	request("PATCH", seoURL, publisher, tag, patch, 403)
	request("PATCH", seoURL, otherLocale, tag, patch, 404)
	request("PATCH", "/api/v1/content/"+section.ContentID.String()+"/seo", cookie, "", patch, 404)
	request("PATCH", "/api/v1/content/"+legacy.ContentID.String()+"/seo", cookie, versionTag(legacy.Version), patch, 422)
	crossOrigin := httptest.NewRequest(http.MethodPatch, origin.String()+seoURL, strings.NewReader(string(patch)))
	crossOrigin.AddCookie(&http.Cookie{Name: api.cookie, Value: cookie})
	crossOrigin.Header.Set("Origin", "https://foreign.example")
	crossOrigin.Header.Set("If-Match", tag)
	crossOrigin.Header.Set("Content-Type", "application/json")
	rejected := httptest.NewRecorder()
	api.ServeHTTP(rejected, crossOrigin)
	if rejected.Code != http.StatusForbidden {
		t.Fatalf("cross-origin SEO patch returned HTTP %d", rejected.Code)
	}
	for _, invalid := range []string{`{}`, `null`, `{"title":null}`, `{"noarchive":false}`, `{"title":"x","title":"y"}`, `{"title":false}`} {
		request("PATCH", seoURL, cookie, tag, json.RawMessage(invalid), 400)
	}

	savedReply := request("PATCH", seoURL, cookie, tag, patch, 200)
	var saved storage.EditorialSEODraft
	must(json.Unmarshal(savedReply.Body.Bytes(), &saved))
	if saved.ContentID != first.ContentID || saved.DraftRevision != first.Revision+1 ||
		savedReply.Header().Get("ETag") != versionTag(saved.Version) || savedReply.Header().Get("ETag") == tag ||
		saved.SEO.Title != "" || saved.SEO.NoIndex || !saved.SEO.NoArchive || saved.SEO.Description != "Keep this description" {
		t.Fatal("partial SEO patch did not preserve omitted fields or advance the draft")
	}
	stale := request("PATCH", seoURL, cookie, tag, json.RawMessage(`{"description":"Stale edit"}`), 412)
	var current storage.EditorialSEODraft
	must(json.Unmarshal(stale.Body.Bytes(), &current))
	if !reflect.DeepEqual(current, saved) || stale.Header().Get("ETag") != versionTag(saved.Version) {
		t.Fatal("stale save did not return current draft SEO")
	}
	unchanged := request("PATCH", seoURL, cookie, versionTag(saved.Version), patch, 200)
	if unchanged.Header().Get("ETag") != versionTag(saved.Version) || unchanged.Body.String() != savedReply.Body.String() {
		t.Fatal("unchanged SEO advanced the draft")
	}
	request("PATCH", "/api/v1/content/"+second.ContentID.String()+"/seo", cookie, versionTag(second.Version),
		json.RawMessage(`{"description":"Independent save"}`), 200)
	status, err := store.ContentStatus(ctx, site, first.ContentID)
	must(err)
	if status.PublishedRevision == nil || *status.PublishedRevision != first.Revision || status.DraftRevision != saved.DraftRevision {
		t.Fatal("draft SEO save changed publication")
	}
	published, err := store.GetRevision(ctx, first.ContentID, articleType, *status.PublishedRevision)
	must(err)
	if seo := content.ReadSEO(published.Body); seo.Title != "Original SEO title" || !seo.NoIndex {
		t.Fatal("published metadata changed")
	}
}
