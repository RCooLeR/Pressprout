package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"pressprout/internal/storage"
)

func seedPreviousReleaseExcerptSearch(t *testing.T, previous string, engine storage.Engine, credential string,
	host, actor uuid.UUID, session string, run func(string, ...string) []byte, write func(string, any) string) func(string) {
	t.Helper()
	type edition struct {
		id                                  uuid.UUID
		locale, title, published, draftWord string
	}
	slug := "excerpt-search-rehearsal"
	path := func(e edition) string { return "/" + e.locale + "/" + slug }
	english := edition{uuid.New(), "en", "Fallow plots", "Moonstone", "Garnet"}
	const wxrSource, wxrPostID = "excerpt-search-wxr", 178
	ukrainian := edition{storage.WordPressContentID(demoType.SiteID, wxrSource, wxrPostID), "uk", "Садові ділянки", "Очерет", "Барвінок"}
	editions := []edition{english, ukrainian}
	marshal := func(t *testing.T, value any) []byte {
		t.Helper()
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	blocks := func(t *testing.T, excerpt string) json.RawMessage {
		t.Helper()
		return marshal(t, struct {
			Format  string            `json:"format"`
			Version int               `json:"version"`
			Blocks  []json.RawMessage `json:"blocks"`
			Excerpt string            `json:"excerpt,omitempty"`
		}{"pressprout.blocks", 1, []json.RawMessage{}, excerpt})
	}
	draft := storage.CreateDraftInput{SiteID: demoType.SiteID, TypeID: demoType.TypeID, ContentID: english.id,
		OwnerID: actor, EditorID: actor, Locale: english.locale, Title: english.title, Slug: slug, Body: blocks(t, english.published)}
	run(previous, "content", "create", "--file", write("excerpt-search-create.json", draft))
	publication := storage.PublishInput{PublicationChange: storage.PublicationChange{
		SiteID: demoType.SiteID, ContentID: english.id, ActorID: actor, ExpectedVersion: 1},
		HostID: host, Revision: 1, Path: path(english), Visibility: "public"}
	run(previous, "content", "publish", "--file", write("excerpt-search-publish.json", publication))

	// WordPress exports post_excerpt as excerpt:encoded. The retained CLI
	// imports and publishes that value before the word-search rebuild.
	wxr := filepath.Join(t.TempDir(), "excerpt-search.xml")
	source := fmt.Sprintf(`<rss version="2.0" xmlns:wp="http://wordpress.org/export/1.2/"
	xmlns:content="http://purl.org/rss/1.0/modules/content/" xmlns:excerpt="http://wordpress.org/export/1.2/excerpt/"><channel>
	<wp:wxr_version>1.2</wp:wxr_version><item><title>%s</title><link>https://archive.example/%s</link>
	<wp:post_id>%d</wp:post_id><wp:post_type>post</wp:post_type><wp:post_name>%s</wp:post_name><wp:status>publish</wp:status>
	<content:encoded><![CDATA[<!-- wp:paragraph --><p>Перевірка джерела.</p><!-- /wp:paragraph -->]]></content:encoded>
	<excerpt:encoded><![CDATA[<strong>%s</strong>]]></excerpt:encoded></item></channel></rss>`,
		ukrainian.title, slug, wxrPostID, slug, ukrainian.published)
	if err := os.WriteFile(wxr, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	mapping := write("excerpt-search-mapping.json", map[string]any{
		"source_key": wxrSource,
		"types":      map[string]any{"post": map[string]any{"type_id": demoType.TypeID, "locale": ukrainian.locale}},
		"items":      map[int]any{wxrPostID: map[string]string{"publish_path": path(ukrainian)}},
	})
	run(previous, "import", "wordpress", "apply", "--wxr", wxr, "--mapping", mapping, "--site-id", demoType.SiteID.String(),
		"--actor-id", actor.String(), "--publish", "--host-id", host.String())
	for _, e := range editions {
		save := storage.SaveDraftInput{ContentID: e.id, TypeID: demoType.TypeID, EditorID: actor, ExpectedVersion: 2,
			Title: e.title, Slug: slug, Body: blocks(t, e.draftWord)}
		run(previous, "content", "save", "--file", write("excerpt-search-save.json", save))
	}

	public := func(t *testing.T, request func(string, string, string, string, string, string, int) (http.Header, []byte), e edition, word string, found bool) {
		t.Helper()
		route := "/_pressprout/" + e.locale + "/search?q=" + url.QueryEscape(word)
		_, raw := request(http.MethodGet, "public.example", route, "", "", "", http.StatusOK)
		assertPublicExcerptSearch(t, string(raw), "https://public.example"+path(e), e.locale, word, found)
	}
	desk := func(t *testing.T, request func(string, string, string, string, string, string, int) (http.Header, []byte), e edition, word string, wantRevision int64) {
		t.Helper()
		route := "/api/v1/content?locale=" + e.locale + "&q=" + url.QueryEscape(word)
		_, raw := request(http.MethodGet, "desk.example", route, "", "", "", http.StatusOK)
		var result struct {
			Items []storage.EditorialItem `json:"items"`
		}
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatal(err)
		}
		if wantRevision == 0 {
			if len(result.Items) != 0 {
				t.Fatalf("desk search for %q returned an article from the wrong edition", word)
			}
		} else if len(result.Items) != 1 || result.Items[0].ContentID != e.id || result.Items[0].Locale != e.locale || result.Items[0].DraftRevision != wantRevision {
			t.Fatalf("desk search for %q did not find the expected %s draft revision %d", word, e.locale, wantRevision)
		}
	}
	if !t.Run("prior_release_omits_authored_excerpt_from_keyword_search", func(t *testing.T) {
		request := releaseDesk(t, previous, engine, credential, host, session)
		for _, e := range editions {
			_, raw := request(http.MethodGet, "desk.example", "/api/v1/content/"+e.id.String()+"/revisions/1", "", "", "", http.StatusOK)
			var published struct {
				Body struct {
					Excerpt string `json:"excerpt"`
				} `json:"body"`
			}
			if err := json.Unmarshal(raw, &published); err != nil || published.Body.Excerpt != e.published {
				t.Fatalf("prior release did not retain the expected %s authored excerpt", e.locale)
			}
			public(t, request, e, strings.Fields(e.title)[0], true)
			desk(t, request, e, strings.Fields(e.title)[0], 2)
			public(t, request, e, e.published, false)
			public(t, request, e, e.draftWord, false)
			desk(t, request, e, e.published, 0)
			desk(t, request, e, e.draftWord, 0)
		}
	}) {
		t.FailNow()
	}
	return func(candidate string) {
		if !t.Run("candidate_indexes_only_the_selected_excerpt_for_each_search", func(t *testing.T) {
			request := releaseDesk(t, candidate, engine, credential, host, session)
			for _, e := range editions {
				public(t, request, e, e.published, true)
				public(t, request, e, e.draftWord, false)
				desk(t, request, e, e.published, 0)
				desk(t, request, e, e.draftWord, 2)
			}
			public(t, request, english, ukrainian.published, false)
			desk(t, request, ukrainian, english.draftWord, 0)

			item := "/api/v1/content/" + english.id.String()
			header, _ := request(http.MethodGet, "desk.example", item, "", "", "", http.StatusOK)
			publish := func(revision int64, tag string) {
				t.Helper()
				payload := marshal(t, map[string]any{"revision": revision, "path": path(english), "visibility": "public"})
				request(http.MethodPost, "desk.example", item+"/publication", string(payload), tag, "", http.StatusOK)
			}
			publish(2, header.Get("ETag"))
			public(t, request, english, english.published, false)
			public(t, request, english, english.draftWord, true)
			header, _ = request(http.MethodGet, "desk.example", item, "", "", "", http.StatusOK)
			cleared := marshal(t, map[string]any{"title": english.title, "slug": slug, "body": blocks(t, ""), "values": []storage.FieldValue{}})
			header, _ = request(http.MethodPut, "desk.example", item, string(cleared), header.Get("ETag"), "", http.StatusOK)
			desk(t, request, english, english.draftWord, 0)
			public(t, request, english, english.draftWord, true)
			publish(3, header.Get("ETag"))
			public(t, request, english, english.draftWord, false)

			item = "/api/v1/content/" + ukrainian.id.String()
			header, _ = request(http.MethodGet, "desk.example", item, "", "", "", http.StatusOK)
			request(http.MethodDelete, "desk.example", item+"/publication", "{}", header.Get("ETag"), "", http.StatusOK)
			public(t, request, ukrainian, ukrainian.published, false)
			desk(t, request, ukrainian, ukrainian.draftWord, 2)
		}) {
			t.FailNow()
		}
	}
}

func assertPublicExcerptSearch(t *testing.T, html, canonical, locale, word string, found bool) {
	t.Helper()
	empty := "No articles match your search."
	if locale == "uk" {
		empty = "За вашим запитом статей не знайдено."
	}
	hasResult := strings.Contains(html, `href="`+canonical+`"`)
	if hasResult != found || strings.Contains(html, empty) == found {
		t.Fatalf("public %s search for %q did not return the expected result for %s", locale, word, canonical)
	}
}
