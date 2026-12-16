package httpapi

import (
	"encoding/json"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestSiteSEOHTTPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, post := uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: post, Namespace: "desk", Key: "post", Label: "Posts"}))
	identity := access.New(store)
	login := func(name string, role access.Role, locale string) (uuid.UUID, string) {
		t.Helper()
		password := uuid.NewString()
		id, err := identity.CreateUser(ctx, site, name, password, role, locale, role == access.Admin)
		must(err)
		session, err := identity.SignIn(ctx, site, name, password)
		must(err)
		return id, session.Token
	}
	actor, operator := login("seo-operator", access.Admin, "")
	_, editor := login("seo-editor", access.Editor, "en")
	_, publisher := login("seo-publisher", access.Publisher, "")
	origin, _ := url.Parse("https://desk.example")
	api, err := New(Config{SiteID: site, HostID: uuid.New(), Store: store, AdminOrigin: origin, PublicOrigin: origin})
	must(err)
	request := editorialAIRequest(t, &api, origin)
	digest := strings.Repeat("b", 64)
	register := func(name string, public bool) string {
		t.Helper()
		version, err := store.RegisterPrivateFileVersion(ctx, site, storage.PrivateFileVersion{Name: name, Size: 64, ContentType: "image/jpeg", Checksum: digest})
		must(err)
		if public {
			must(store.SetFeaturedRendition(ctx, site, version.ID, &storage.FeaturedRendition{Checksum: digest, Size: 64, Width: 1200, Height: 630, MediaType: "image/jpeg"}))
		}
		return version.ID.String()
	}
	shareable, private := register("share.jpg", true), register("private.jpg", false)

	t.Run("settings", func(t *testing.T) {
		const path = "/api/v1/site/seo"
		var current storage.SiteSEOSettings
		request("GET", path, "", "", nil, 401)
		request("GET", path, editor, "", nil, 403)
		initial := request("GET", path, operator, "", nil, 200)
		must(json.Unmarshal(initial.Body.Bytes(), &current))
		if initial.Header().Get("ETag") != versionTag(0) || current.Version != 0 || !current.Settings.Equal(content.SiteSEO{}) ||
			strings.TrimSpace(initial.Body.String()) != `{"version":0,"settings":{}}` {
			t.Fatalf("unexpected built-in defaults %s", initial.Body)
		}
		settings := map[string]any{
			"title_pattern": "{title} | Library", "description": "Site default", "x_username": "library_news",
			"social_image": shareable, "organization_name": "Library", "organization_url": "https://library.example/",
			"organization_same_as": []string{"https://social.example/library"},
			"types":                map[string]any{"post": map[string]string{"title_pattern": "{title} post | Library"}},
		}
		request("PUT", path, editor, versionTag(0), settings, 403)
		request("PUT", path, operator, "", settings, 428)
		request("PUT", path, operator, `"x"`, settings, 412)
		request("PUT", path, operator, versionTag(0), map[string]any{"title_pattern": "{title}", "robots": "noindex"}, 400)
		for _, invalid := range []map[string]any{
			{"title_pattern": "Library"}, {"x_username": "@library"}, {"social_image": "not-a-version"},
			{"organization_logo": shareable}, {"types": map[string]any{"post": map[string]string{"title_pattern": "{title} {page}"}}},
		} {
			reply := request("PUT", path, operator, versionTag(0), invalid, 422)
			if !strings.Contains(reply.Body.String(), "invalid-seo-settings") {
				t.Fatalf("expected a validation problem, got %s", reply.Body)
			}
		}
		unavailable := map[string]any{"organization_name": "Library", "organization_url": "https://library.example/", "organization_logo": private}
		if reply := request("PUT", path, operator, versionTag(0), unavailable, 422); !strings.Contains(reply.Body.String(), "seo-image-unavailable") {
			t.Fatalf("expected the public rendition problem, got %s", reply.Body)
		}
		saved := request("PUT", path, operator, versionTag(0), settings, 200)
		must(json.Unmarshal(saved.Body.Bytes(), &current))
		if saved.Header().Get("ETag") != versionTag(1) || current.Version != 1 || current.Settings.SocialImage != shareable ||
			current.Settings.TitlePatternFor("post") != "{title} post | Library" || current.Settings.XUsername != "library_news" {
			t.Fatalf("unexpected saved settings %s", saved.Body)
		}
		var read storage.SiteSEOSettings
		must(json.Unmarshal(request("GET", path, operator, "", nil, 200).Body.Bytes(), &read))
		if read.Version != 1 || !read.Settings.Equal(current.Settings) {
			t.Fatalf("the saved settings did not round-trip: %+v", read)
		}
		settings["types"] = map[string]any{"post": map[string]string{"title_pattern": "{title} post | Library"}, "page": map[string]string{}}
		if same := request("PUT", path, operator, versionTag(1), settings, 200); same.Header().Get("ETag") != versionTag(1) {
			t.Fatal("an unchanged save must keep the version")
		}
		stale := request("PUT", path, operator, versionTag(0), map[string]any{}, 409)
		if stale.Header().Get("ETag") != versionTag(1) || !strings.Contains(stale.Body.String(), "urn:pressprout:problem:stale") {
			t.Fatal("a stale save must report the current version")
		}
		// The shared image stays valid after its rendition is withdrawn, so the
		// other defaults can still be saved; choosing it anew is refused.
		must(store.SetFeaturedRendition(ctx, site, uuid.MustParse(shareable), nil))
		settings["description"] = "Changed default"
		request("PUT", path, operator, versionTag(1), settings, 200)
		cleared := request("PUT", path, operator, versionTag(2), map[string]any{}, 200)
		var restored storage.SiteSEOSettings
		must(json.Unmarshal(cleared.Body.Bytes(), &restored))
		if restored.Version != 3 || !restored.Settings.Equal(content.SiteSEO{}) {
			t.Fatalf("clearing did not restore built-in defaults: %s", cleared.Body)
		}
		request("PUT", path, operator, versionTag(3), map[string]any{"social_image": shareable}, 422)

		// Title placeholders, verification codes, robots.txt rules and the
		// robots and schema of a type.
		full := map[string]any{
			"title_pattern": "{title} {sep} {site}", "title_separator": "|",
			"verification": map[string]string{"google": "abc_DEF-123", "bing": "0123ABCD"},
			"robots_txt":   "User-agent: *\r\nDisallow: /drafts/\r\n\r\n",
			"types": map[string]any{"post": map[string]any{
				"description": "Post summary", "robots": map[string]bool{"noindex": true, "nosnippet": true}, "schema_type": "NewsArticle"}},
		}
		for _, invalid := range []map[string]any{
			{"title_separator": " | "}, {"title_pattern": "{site} {sep}"},
			{"verification": map[string]string{"facebook": "abc"}},
			{"verification": map[string]string{"google": `<meta name="google-site-verification" content="abc">`}},
			{"robots_txt": strings.Repeat("a", 8193)},
			{"types": map[string]any{"post": map[string]string{"schema_type": "Recipe"}}},
		} {
			request("PUT", path, operator, versionTag(3), invalid, 422)
		}
		request("PUT", path, operator, versionTag(3), map[string]any{"types": map[string]any{"post": map[string]any{"robots": map[string]bool{"index": true}}}}, 400)
		var typed storage.SiteSEOSettings
		must(json.Unmarshal(request("PUT", path, operator, versionTag(3), full, 200).Body.Bytes(), &typed))
		if typed.Version != 4 || typed.Settings.RobotsTxt != "User-agent: *\nDisallow: /drafts/" || typed.Settings.TitleSeparator != "|" ||
			!typed.Settings.Types["post"].Robots.NoIndex || !typed.Settings.Types["post"].Robots.NoSnippet ||
			typed.Settings.SchemaTypeFor("post") != content.SchemaNewsArticle || typed.Settings.Verification["bing"] != "0123ABCD" {
			t.Fatalf("unexpected typed settings: %+v", typed)
		}
		var session struct {
			Preview json.RawMessage `json:"seo_preview"`
		}
		must(json.Unmarshal(request("GET", "/api/v1/session", editor, "", nil, 200).Body.Bytes(), &session))
		preview := string(session.Preview)
		if !strings.Contains(preview, "Post summary") || !strings.Contains(preview, "{title} {sep} {site}") ||
			strings.Contains(preview, "verification") || strings.Contains(preview, "robots") {
			t.Fatal("editor preview must include public defaults only")
		}
		var reread storage.SiteSEOSettings
		must(json.Unmarshal(request("GET", path, operator, "", nil, 200).Body.Bytes(), &reread))
		if reread.Version != 4 || !reread.Settings.Equal(typed.Settings) {
			t.Fatalf("the typed settings did not round-trip: %+v", reread)
		}
	})

	t.Run("overview", func(t *testing.T) {
		const path = "/api/v1/seo/overview"
		create := func(locale, slug, body string) storage.Snapshot {
			t.Helper()
			draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: post, OwnerID: actor, EditorID: actor,
				Locale: locale, Slug: slug, Title: "Draft " + slug, Body: json.RawMessage(body)})
			must(err)
			return draft
		}
		blocks := func(seo string) string {
			return `{"format":"pressprout.blocks","version":1,"seo":` + seo + `,"blocks":[]}`
		}
		described := create("en", "described", blocks(`{"title":"Own title","description":"Own description"}`))
		create("en", "hidden", blocks(`{"noindex":true}`))
		create("en", "legacy", `[{"type":"paragraph","text":"Legacy body"}]`)
		create("uk", "other-locale", blocks(`{}`))
		_, err := store.SetArticleSEOFocus(ctx, site, described.ContentID, actor, 0, []string{"rain garden"})
		must(err)
		_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site,
			ContentID: described.ContentID, ActorID: actor, ExpectedVersion: described.Version}, HostID: api.hostID,
			Revision: described.Revision, Path: "/en/described", Visibility: "public"})
		must(err)

		request("GET", path, "", "", nil, 401)
		request("GET", path, publisher, "", nil, 403)
		request("GET", path+"?locale=en", editor, "", nil, 400)
		var overview storage.SEOOverview
		must(json.Unmarshal(request("GET", path, editor, "", nil, 200).Body.Bytes(), &overview))
		want := storage.SEOOverview{Drafts: 3, Uneditable: 1, MissingTitle: 2, MissingDescription: 2, MissingFocus: 2, NoIndex: 1,
			NeverPublished: 2, Complete: true}
		quality := overview.Quality
		overview.Quality = nil
		if !reflect.DeepEqual(overview, want) || quality == nil {
			t.Fatalf("unexpected English overview %+v (quality %v)", overview, quality)
		}
		must(json.Unmarshal(request("GET", path, operator, "", nil, 200).Body.Bytes(), &overview))
		if overview.Drafts != 4 || overview.MissingFocus != 3 || !overview.Complete {
			t.Fatalf("the operator's overview did not span every locale: %+v", overview)
		}
	})
}
