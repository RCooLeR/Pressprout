package httpapi

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

type unpreparedList []storage.UnpreparedPicture

// TestUnpreparedPicturesHTTPContract tells an editor before the publication, and
// everybody who publishes in the answer, which pictures visitors will not see.
func TestUnpreparedPicturesHTTPContract(t *testing.T) {
	site := newAgentSite(t)
	admin := site.administrator("pictures-admin")
	file, err := site.store.RegisterPrivateFileVersion(site.ctx, site.installed.SiteID, storage.PrivateFileVersion{Checksum: strings.Repeat("a", 64), Size: 12, ContentType: "image/jpeg", Name: "harbour.jpg"})
	site.must(err)
	site.must(site.store.SetMediaEditorial(site.ctx, site.installed.SiteID, file.ID, true))
	draft, err := site.store.CreateDraft(site.ctx, storage.CreateDraftInput{SiteID: site.installed.SiteID, TypeID: site.installed.PageTypeID, OwnerID: admin.id, EditorID: admin.id, Locale: "en",
		Title: "Harbour", Slug: "harbour", Body: []byte(`[]`), FeaturedImageVersionID: &file.ID, ReferenceScope: &storage.EditorialScope{SiteID: site.installed.SiteID, Reach: storage.LocaleReach("en")}})
	site.must(err)
	article := "/api/v1/content/" + draft.ContentID.String()
	list := func(who agentAccount) unpreparedList {
		t.Helper()
		var page struct{ Items unpreparedList }
		site.must(json.Unmarshal(site.desk(http.MethodGet, article+"/revisions/1/unprepared-pictures", who.token, "", nil, 200).Body.Bytes(), &page))
		return page.Items
	}
	expected := storage.UnpreparedPicture{VersionID: file.ID, Placement: "cover", CanPrepare: true, Name: "harbour.jpg"}
	if got := list(admin); len(got) != 1 || got[0] != expected {
		t.Fatalf("pictures: %+v", got)
	}
	viewer := site.person("pictures-viewer", grantIn("viewer", nil))
	if got := list(viewer); len(got) != 1 || got[0].CanPrepare || got[0].Name != "harbour.jpg" {
		t.Fatalf("pictures for a viewer: %+v", got)
	}
	foreign := site.person("pictures-foreign", grantIn("viewer", nil, "ja"))
	site.desk(http.MethodGet, article+"/revisions/1/unprepared-pictures", foreign.token, "", nil, 404)
	site.desk(http.MethodGet, article+"/revisions/0/unprepared-pictures", admin.token, "", nil, 404)

	// An agent's request to publish names them, so that the agent can tell its person.
	type pictureRequest struct {
		Status  string
		Warning string
		Missing unpreparedList `json:"unprepared_pictures"`
	}
	var request, limited pictureRequest
	arguments := map[string]any{"content_id": draft.ContentID, "if_match": `"1"`, "revision": 1, "path": "/harbour", "visibility": "public"}
	admin.connect("content", "publish", "media").call("publish", arguments, &request)
	if request.Status != "pending" || request.Warning == "" || len(request.Missing) != 1 || request.Missing[0] != expected {
		t.Fatalf("request: %+v", request)
	}
	// An agent without the media area cannot prepare it, whatever its person may do.
	admin.connect("content", "publish").call("publish", arguments, &limited)
	if len(limited.Missing) != 1 || limited.Missing[0].CanPrepare {
		t.Fatalf("request without media: %+v", limited.Missing)
	}

	publish := func(version string) unpreparedList {
		t.Helper()
		var published struct {
			Missing unpreparedList `json:"unprepared_pictures"`
		}
		body := map[string]any{"revision": 1, "path": "/harbour", "visibility": "public"}
		site.must(json.Unmarshal(site.desk(http.MethodPost, article+"/publication", admin.token, version, body, 200).Body.Bytes(), &published))
		return published.Missing
	}
	if got := publish(`"1"`); len(got) != 1 || got[0] != expected {
		t.Fatalf("published without a warning: %+v", got)
	}
	site.must(site.store.SetFeaturedRendition(site.ctx, site.installed.SiteID, file.ID, &storage.FeaturedRendition{Checksum: strings.Repeat("b", 64), Size: 32, Width: 8, Height: 4, MediaType: "image/jpeg"}))
	if got := publish(`"2"`); len(got) != 0 || len(list(admin)) != 0 {
		t.Fatalf("warned about a prepared picture: %+v", got)
	}
}

// TestTranslatableLanguagesContract names the languages in which each account may
// add a version of an article, also when its rights end at some languages.
func TestTranslatableLanguagesContract(t *testing.T) {
	site := newAgentSite(t)
	admin := site.administrator("languages-admin")
	host := site.installed.HostID
	settings, err := site.store.ReadingSettings(site.ctx, site.installed.SiteID, host)
	site.must(err)
	settings.DefaultLocale, settings.Locales = "en", []storage.HomepageLocale{{Locale: "en"}, {Locale: "ja"}, {Locale: "uk"}}
	_, err = site.store.SetReadingSettings(site.ctx, site.installed.SiteID, host, settings.Version, settings)
	site.must(err)
	english := site.page(admin.id, host, "en", "original")
	site.role("writer", "content", "agents")
	site.role("agent-reader", "view", "agents")
	languages := func(who agentAccount) []string {
		t.Helper()
		var page struct {
			Locales []string `json:"translatable_locales"`
		}
		site.must(json.Unmarshal(site.desk(http.MethodGet, "/api/v1/content/"+english.ContentID.String()+"/translations", who.token, "", nil, 200).Body.Bytes(), &page))
		return page.Locales
	}
	translator := site.person("languages-ja", grantIn("custom:writer", nil, "ja"), grantIn("custom:agent-reader", nil, "en"))
	for name, fixture := range map[string]struct {
		who  agentAccount
		want []string
	}{
		"administrator":                {admin, []string{"en", "ja", "uk"}},
		"translator into Japanese":     {translator, []string{"ja"}},
		"viewer":                       {site.person("languages-viewer", grantIn("viewer", nil)), nil},
		"editor of a different garden": {site.person("languages-other", grantIn("custom:writer", []uuid.UUID{site.garden(admin, "north")}), grantIn("viewer", nil, "en")), nil},
	} {
		if got := languages(fixture.who); !slices.Equal(got, fixture.want) {
			t.Errorf("%s: %v, want %v", name, got, fixture.want)
		}
	}
	// The list agrees with what the server then accepts.
	create := func(locale string, status int) {
		t.Helper()
		site.desk(http.MethodPost, "/api/v1/content/"+english.ContentID.String()+"/translations", translator.token, `"1"`,
			map[string]any{"locale": locale, "title": locale, "slug": locale, "source_revision": 1, "body": []any{}, "values": []any{}, "term_ids": []any{}}, status)
	}
	create("uk", 403)
	create("ja", 201)
	var page struct {
		Locales []string `json:"translatable_locales"`
	}
	translator.connect("content").call("listTranslations", map[string]any{"content_id": english.ContentID}, &page)
	if !slices.Equal(page.Locales, []string{"ja"}) {
		t.Errorf("agent: %v", page.Locales)
	}
}
