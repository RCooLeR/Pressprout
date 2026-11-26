package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"pressprout/internal/content"
	"pressprout/internal/importer"
	"pressprout/internal/storage"
)

const releaseClassicPath = "/en/release-classic"
const releaseClassicQuote = "Quoted note from the retained release."
const releaseClassicDescription = "Cerulean fishing vessels beside the breakwater."
const releaseClassicLinkHref = "/en/release-notes?part=1&view=full"
const releaseClassicHTML = `<blockquote><p>` + releaseClassicQuote + ` CO<sub>2</sub> per m<sup>3</sup>. <a href="/en/release-notes?part=1&amp;view=full" target="_blank" rel="NOFOLLOW ugc nofollow">Release notes</a></p></blockquote><figure><img src="https://source.example/classic-harbor.png?retained-reference=1" alt="Harbor photograph"><figcaption>At sunrise</figcaption></figure>`
const releaseClassicLegacyPath = "/en/legacy-native-link"
const releaseClassicLegacyHref = "/en/legacy-guide"
const releaseClassicLegacyLink = `<a href="/en/legacy-guide">Legacy link</a>`

type previousReleaseClassic struct {
	article, asset, actor, host uuid.UUID
	files                       string
	priorBody                   json.RawMessage
	legacyArticle               uuid.UUID
	legacyBody                  json.RawMessage
}

type releaseClassicArticle struct {
	storage.ContentStatus
	Title string
	Slug  string
	Body  json.RawMessage
}

func seedPreviousReleaseClassic(t *testing.T, previous string, engine storage.Engine, credential, session string, actor, host uuid.UUID, approve bool,
	run func(string, ...string) []byte, write func(string, any) string) previousReleaseClassic {
	t.Helper()
	item := previousReleaseClassic{article: uuid.New(), actor: actor, host: host, files: t.TempDir()}
	raw, err := json.Marshal(map[string]any{"format": "pressprout.blocks", "version": 1, "blocks": []any{map[string]any{
		"id": uuid.New(), "type": "wordpress.source", "version": 1,
		"attrs": map[string]string{"post_id": "155", "source_html": releaseClassicHTML},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	run(previous, "content", "create", "--file", write("classic-source.json", storage.CreateDraftInput{
		SiteID: demoType.SiteID, TypeID: demoType.TypeID, ContentID: item.article, Locale: "en",
		Title: "Prior Classic source", Slug: "release-classic", OwnerID: actor, EditorID: actor, Body: raw,
	}))
	item.legacyArticle = uuid.New()
	legacyBody := json.RawMessage(fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[
		{"id":"%s","type":"core.rich-text","version":1,"attrs":{"document":{"type":"doc","content":[
			{"type":"paragraph","content":[{"type":"text","text":"Legacy link","marks":[{"type":"link","attrs":{"href":"%s"}}]}]}
		]}}}]}`, uuid.New(), releaseClassicLegacyHref))
	run(previous, "content", "create", "--file", write("classic-legacy-link.json", storage.CreateDraftInput{
		SiteID: demoType.SiteID, TypeID: demoType.TypeID, ContentID: item.legacyArticle, Locale: "en",
		Title: "Prior native link", Slug: "legacy-native-link", OwnerID: actor, EditorID: actor, Body: legacyBody,
	}))
	run(previous, "content", "publish", "--file", write("classic-legacy-link-publication.json", storage.PublishInput{
		PublicationChange: storage.PublicationChange{SiteID: demoType.SiteID, ContentID: item.legacyArticle, ActorID: actor, ExpectedVersion: 1},
		HostID:            host, Revision: 1, Path: releaseClassicLegacyPath, Visibility: "public",
	}))
	var pngBytes bytes.Buffer
	if err := png.Encode(&pngBytes, image.NewGray(image.Rect(0, 0, 8, 6))); err != nil {
		t.Fatal(err)
	}
	pngPath := filepath.Join(t.TempDir(), "destination.png")
	if err := os.WriteFile(pngPath, pngBytes.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	var media storage.PrivateFileVersion
	if err := json.Unmarshal(run(previous, "download", "import", "--site-id", demoType.SiteID.String(),
		"--file", pngPath, "--private-files-dir", item.files), &media); err != nil || media.ID == uuid.Nil {
		t.Fatal("prior CLI did not import the destination image")
	}
	item.asset = media.ID
	if !t.Run("prior_binary_saves_unpublished_classic_source", func(t *testing.T) {
		call := releaseDesk(t, previous, engine, credential, host, session, "--private-files-dir", item.files)
		header, data := call(http.MethodGet, "desk.example", "/api/v1/content/"+item.article.String(), "", "", "", http.StatusOK)
		var prior releaseClassicArticle
		if json.Unmarshal(data, &prior) != nil || prior.DraftRevision != 1 || prior.Version != 1 || prior.PublishedRevision != nil ||
			header.Get("ETag") != `"1"` || !bytes.Contains(prior.Body, []byte(`"wordpress.source"`)) {
			t.Fatal("prior release did not persist an unpublished source-only draft at revision 1")
		}
		call(http.MethodGet, "public.example", releaseClassicPath, "", "", "", http.StatusNotFound)
		_, legacy := call(http.MethodGet, "desk.example", "/api/v1/content/"+item.legacyArticle.String(), "", "", "", http.StatusOK)
		var native releaseClassicArticle
		if err := json.Unmarshal(legacy, &native); err != nil || native.PublishedRevision == nil || *native.PublishedRevision != 1 {
			t.Fatal("prior CLI did not publish its href-only native revision")
		}
		requireNativeMark(t, native.Body, "Legacy link", "link", map[string]string{"href": releaseClassicLegacyHref})
		item.legacyBody = native.Body
		_, page := call(http.MethodGet, "public.example", releaseClassicLegacyPath, "", "", "", http.StatusOK)
		if !bytes.Contains(page, []byte(releaseClassicLegacyLink)) {
			t.Fatal("prior CLI did not render the native href-only link")
		}
		if approve {
			call(http.MethodPut, "desk.example", "/api/v1/media/versions/"+item.asset.String()+"/inline-rendition",
				`{"enabled":true}`, "", "", http.StatusOK)
		}
		item.priorBody = prior.Body
	}) {
		t.FailNow()
	}
	return item
}

func (item previousReleaseClassic) rehearse(t *testing.T, candidate string, engine storage.Engine, credential, session string, store *storage.Store, descriptions bool,
	run func(string, ...string) []byte, write func(string, any) string) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	call := releaseDesk(t, candidate, engine, credential, item.host, session, "--private-files-dir", item.files)
	articlePath := "/api/v1/content/" + item.article.String()
	previewPath := articlePath + "/wordpress-classic-preview"
	read := func() releaseClassicArticle {
		t.Helper()
		_, data := call(http.MethodGet, "desk.example", articlePath, "", "", "", http.StatusOK)
		var current releaseClassicArticle
		must(json.Unmarshal(data, &current))
		return current
	}
	unchanged := func() releaseClassicArticle {
		t.Helper()
		current := read()
		if current.DraftRevision != 1 || current.Version != 1 || current.PublishedRevision != nil || !bytes.Equal(current.Body, item.priorBody) {
			t.Fatal("candidate changed the prior source-only draft before saving")
		}
		call(http.MethodGet, "public.example", releaseClassicPath, "", "", "", http.StatusNotFound)
		return current
	}
	original := unchanged()
	requireClassicSource(t, original.Body, releaseClassicHTML)
	legacy, err := store.GetRevision(t.Context(), item.legacyArticle, demoType.TypeID, 1)
	must(err)
	var beforeLegacy, afterLegacy bytes.Buffer
	must(json.Compact(&beforeLegacy, item.legacyBody))
	must(json.Compact(&afterLegacy, legacy.Body))
	if !bytes.Equal(beforeLegacy.Bytes(), afterLegacy.Bytes()) {
		t.Fatal("candidate changed the retained href-only native revision")
	}
	_, legacyPage := call(http.MethodGet, "public.example", releaseClassicLegacyPath, "", "", "", http.StatusOK)
	if !bytes.Contains(legacyPage, []byte(releaseClassicLegacyLink)) {
		t.Fatal("candidate omitted the prior href-only public link")
	}
	_, discovered := call(http.MethodPost, "desk.example", previewPath, "{}", `"1"`, "", http.StatusOK)
	var review importer.ClassicReview
	must(json.Unmarshal(discovered, &review))
	if review.Held != "image_mapping_required" || len(review.Images) != 1 || len(review.Body) != 0 ||
		review.Images[0].Filename != "classic-harbor.png" || review.Images[0].Caption != "At sunrise" {
		t.Fatal("candidate did not hold the source for the editor to map its image")
	}
	mapping, err := json.Marshal(map[string]any{"images": []map[string]uuid.UUID{{"id": review.Images[0].ID, "version_id": item.asset}}})
	must(err)
	_, mapped := call(http.MethodPost, "desk.example", previewPath, string(mapping), `"1"`, "", http.StatusOK)
	var proposal importer.ClassicReview
	must(json.Unmarshal(mapped, &proposal))
	if proposal.Held != "" || proposal.Blocks != 2 || len(proposal.Body) == 0 {
		t.Fatal("candidate did not propose both native blocks after explicit mapping")
	}
	unchanged()
	update, err := json.Marshal(map[string]any{"title": original.Title, "slug": original.Slug, "body": proposal.Body})
	must(err)
	header, data := call(http.MethodPut, "desk.example", articlePath, string(update), `"1"`, "", http.StatusOK)
	var saved releaseClassicArticle
	must(json.Unmarshal(data, &saved))
	if header.Get("ETag") != `"2"` || saved.Version != 2 || saved.DraftRevision != 2 || saved.PublishedRevision != nil {
		t.Fatal("the candidate save did not create an unpublished revision 2")
	}
	blocks, native, err := content.ParseBlocks(saved.Body)
	must(err)
	if !native || len(blocks) != 2 || blocks[1].ImageVersionID != item.asset || blocks[1].Alt != "Harbor photograph" ||
		blocks[1].Caption != "At sunrise" || !bytes.Contains(saved.Body, []byte(`"wordpress.source"`)) {
		t.Fatal("saved revision did not retain the image mapping and opaque source")
	}
	requireClassicSource(t, saved.Body, releaseClassicHTML)
	requireNativeMark(t, saved.Body, "Release notes", "link", map[string]string{"href": releaseClassicLinkHref, "target": "_blank", "rel": "nofollow ugc"})
	requireNativeMark(t, saved.Body, "2", "subscript", nil)
	requireNativeMark(t, saved.Body, "3", "superscript", nil)
	call(http.MethodPost, "desk.example", previewPath, string(mapping), `"1"`, "", http.StatusPreconditionFailed)
	call(http.MethodGet, "public.example", releaseClassicPath, "", "", "", http.StatusNotFound)
	if descriptions {
		item.rehearseDescription(t, call, store)
	} else {
		call(http.MethodPut, "desk.example", "/api/v1/media/versions/"+item.asset.String()+"/inline-rendition",
			`{"enabled":true}`, "", "", http.StatusOK)
	}
	assetPath := content.InlineImagePath(item.article, item.asset)
	call(http.MethodGet, "public.example", assetPath, "", "", "", http.StatusNotFound)

	const newerTitle = "Unpublished Classic rehearsal edit"
	run(candidate, "content", "save", "--file", write("classic-newer-draft.json", storage.SaveDraftInput{
		ContentID: item.article, TypeID: demoType.TypeID, EditorID: item.actor,
		ExpectedVersion: saved.Version, Title: newerTitle, Slug: saved.Slug, Body: saved.Body,
	}))
	newer := read()
	if newer.DraftRevision != 3 || newer.Version != 3 || newer.PublishedRevision != nil || newer.Title != newerTitle {
		t.Fatal("candidate did not retain a newer unpublished revision")
	}
	run(candidate, "content", "publish", "--file", write("classic-publication.json", storage.PublishInput{
		PublicationChange: storage.PublicationChange{SiteID: demoType.SiteID, ContentID: item.article, ActorID: item.actor, ExpectedVersion: newer.Version},
		HostID:            item.host, Revision: saved.DraftRevision, Path: releaseClassicPath, Visibility: "public",
	}))
	published, redirect, err := store.ResolvePublic(t.Context(), demoType.SiteID, item.host, releaseClassicPath)
	must(err)
	if redirect || published.ContentID != item.article || published.Revision != 2 {
		t.Fatal("candidate CLI published the wrong revision")
	}
	// The reader searches for ordinary digits. Formatting a single digit must
	// not split the indexed term at the boundary between rich-text runs.
	results, err := store.SearchPublished(t.Context(), storage.ArchiveQuery{
		SiteID: demoType.SiteID, HostID: item.host, TypeID: demoType.TypeID, Locale: "en", Limit: 5,
	}, "CO2 m3")
	must(err)
	if len(results) != 1 || results[0].ContentID != item.article || results[0].Revision != published.Revision {
		t.Fatal("public search did not find the selected revision by its formatted chemical formula and unit")
	}
	_, page := call(http.MethodGet, "public.example", releaseClassicPath, "", "", "", http.StatusOK)
	html := string(page)
	for _, marker := range []string{"<blockquote ", releaseClassicQuote, `src="` + assetPath + `"`,
		"CO<sub>2</sub> per m<sup>3</sup>.",
		`<a href="/en/release-notes?part=1&amp;view=full" target="_blank" rel="nofollow ugc noopener">Release notes</a>`,
		`alt="Harbor photograph"`, "<figcaption>At sunrise</figcaption>"} {
		if !strings.Contains(html, marker) {
			t.Fatalf("candidate public output is missing %q", marker)
		}
	}
	if strings.Contains(html, "source.example") || strings.Contains(html, newerTitle) || strings.Contains(html, releaseClassicDescription) {
		t.Fatal("candidate public output exposed the original source URL, a newer draft, or the library description")
	}
	_, asset := call(http.MethodGet, "public.example", assetPath, "", "", "", http.StatusOK)
	config, err := jpeg.DecodeConfig(bytes.NewReader(asset))
	must(err)
	if config.Width != 8 || config.Height != 6 {
		t.Fatal("candidate did not serve the mapped image's approved rendition")
	}
	history, err := store.GetRevision(t.Context(), item.article, demoType.TypeID, 1)
	must(err)
	var originalBody, historicalBody bytes.Buffer
	must(json.Compact(&originalBody, item.priorBody))
	must(json.Compact(&historicalBody, history.Body))
	if !bytes.Equal(originalBody.Bytes(), historicalBody.Bytes()) {
		t.Fatal("candidate mapping or publication changed prior revision 1")
	}
	t.Log("prior publication remained intact, and the converted revision retained scientific notation, the native link and approved image while revision 3 stayed unpublished")
}

func (item previousReleaseClassic) rehearseDescription(t *testing.T,
	call func(string, string, string, string, string, string, int) (http.Header, []byte), store *storage.Store) {
	t.Helper()
	ctx, site := t.Context(), demoType.SiteID
	approved, err := store.AssistantMediaCandidate(ctx, site, item.asset, "inline", true)
	if err != nil || approved.VersionID != item.asset {
		t.Fatalf("migration lost the prior inline approval: %v", err)
	}
	path := "/api/v1/media/versions/" + item.asset.String() + "/description"
	readDescription := func(headers http.Header, data []byte, revision int64, want string) {
		t.Helper()
		var got struct {
			VersionID uuid.UUID `json:"version_id"`
			storage.ImageDescription
		}
		if err := json.Unmarshal(data, &got); err != nil || got.VersionID != item.asset ||
			got.Revision != revision || got.Description != want || headers.Get("ETag") != strconv.Quote(strconv.FormatInt(revision, 10)) {
			t.Fatalf("unexpected description response at revision %d: %v", revision, err)
		}
	}
	header, data := call(http.MethodGet, "desk.example", path, "", "", "", http.StatusOK)
	readDescription(header, data, 0, "")
	update, err := json.Marshal(map[string]string{"description": releaseClassicDescription})
	if err != nil {
		t.Fatal(err)
	}
	header, data = call(http.MethodPut, "desk.example", path, string(update), `"0"`, "", http.StatusOK)
	readDescription(header, data, 1, releaseClassicDescription)
	header, data = call(http.MethodGet, "desk.example", path, "", "", "", http.StatusOK)
	readDescription(header, data, 1, releaseClassicDescription)
	candidates, err := store.SearchAssistantMediaCandidates(ctx, site, "destination", "cerulean breakwater", "inline", true, 1)
	if err != nil || len(candidates) != 1 || candidates[0].VersionID != item.asset {
		t.Fatalf("candidate did not index the existing approved image's description: %v", err)
	}
	t.Log("schema 155 image retained its inline approval and gained a searchable library description through the candidate editor API")
}
