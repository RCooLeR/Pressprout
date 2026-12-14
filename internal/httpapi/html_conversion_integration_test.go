package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestHTMLFragmentConversionHTTPContract(t *testing.T) {
	ctx := t.Context()
	store := editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, kind, host := uuid.New(), uuid.New(), uuid.New()
	identity := access.New(store)
	password := uuid.NewString()
	createUser := func(name string, role access.Role, locale string) string {
		t.Helper()
		_, err := identity.CreateUser(ctx, site, name, password, role, locale, role == access.Admin)
		must(err)
		session, err := identity.SignIn(ctx, site, name, password)
		must(err)
		return session.Token
	}
	createUser("html-conversion-admin", access.Admin, "")
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "html", Key: "article", Label: "Article"}))
	editor := createUser("html-conversion-editor", access.Editor, "en")
	readOnly := createUser("html-conversion-read-only", access.Publisher, "")
	register := func(siteID uuid.UUID, name, mime string, editorial bool) uuid.UUID {
		t.Helper()
		version, err := store.RegisterPrivateFileVersion(ctx, siteID, storage.PrivateFileVersion{
			Name: name, ContentType: mime, Size: 1, Checksum: strings.Repeat("a", 64),
		})
		must(err)
		if editorial {
			must(store.SetMediaEditorial(ctx, siteID, version.ID, true))
		}
		return version.ID
	}
	imageID := register(site, "cover.png", "image/png", true)
	privateID := register(site, "private.png", "image/png", false)
	documentID := register(site, "notes.pdf", "application/pdf", true)
	foreignID := register(uuid.New(), "foreign.png", "image/png", true)

	origin, _ := url.Parse("https://desk.example")
	publicOrigin, _ := url.Parse("https://public.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: publicOrigin})
	must(err)
	call := editorialAIRequest(t, &api, origin)
	const path = "/api/v1/content/html-conversion"
	const fragment = `<article><h2 id="start">Start</h2><p>Read <a href="/en/guide">the guide</a>.</p>
<figure><img src="images/cover.png" alt="Cover"><figcaption>The cover</figcaption></figure>
<ul><li>One</li><li>Two</li></ul><table><tr><td>left out</td></tr></table></article>`
	request := func(images ...importer.HTMLImage) map[string]any {
		return map[string]any{"html": fragment, "images": images}
	}
	call(http.MethodPost, path, "", "", request(), 401)
	call(http.MethodPost, path, readOnly, "", request(), 403)

	// Without mappings the images are listed and left out of the body.
	discovery := call(http.MethodPost, path, editor, "", request(), 200)
	var listed importer.HTMLConversion
	must(json.Unmarshal(discovery.Body.Bytes(), &listed))
	if listed.Blocks != 3 || len(listed.Images) != 1 || listed.Images[0].Src != "images/cover.png" ||
		listed.Images[0].Alt != "Cover" || listed.Images[0].Caption != "The cover" || listed.Images[0].VersionID != uuid.Nil {
		t.Fatalf("discovery: %s", discovery.Body)
	}

	mapped := call(http.MethodPost, path, editor, "", request(importer.HTMLImage{Src: "images/cover.png", VersionID: imageID}), 200)
	var conversion importer.HTMLConversion
	must(json.Unmarshal(mapped.Body.Bytes(), &conversion))
	blocks, _, err := content.ParseBlocks(conversion.Body)
	must(err)
	if conversion.Blocks != 4 || len(blocks) != 4 || blocks[0].Settings.Anchor != "start" || blocks[2].ImageVersionID != imageID ||
		blocks[3].List == nil || conversion.Images[0].VersionID != imageID {
		t.Fatalf("conversion: %s", mapped.Body)
	}
	if conversion.DroppedTotal != 2 || conversion.Dropped[0].Tag != "article" || conversion.Dropped[1].Tag != "table" ||
		conversion.Dropped[1].At != 4 || strings.Contains(mapped.Body.String(), "left out") {
		t.Fatalf("dropped: %+v", conversion.Dropped)
	}

	// The body saves through the standard draft creation.
	created := call(http.MethodPost, "/api/v1/content", editor, "", map[string]any{"type_id": kind, "locale": "en",
		"title": "Converted", "slug": "converted", "body": json.RawMessage(conversion.Body)}, 201)
	var saved article
	must(json.Unmarshal(created.Body.Bytes(), &saved))
	if savedBlocks, _, err := content.ParseBlocks(saved.Body); err != nil || len(savedBlocks) != 4 ||
		savedBlocks[0].Settings.Anchor != "start" || savedBlocks[2].ImageVersionID != imageID {
		t.Fatalf("saved draft: %s", created.Body)
	}

	for name, version := range map[string]uuid.UUID{"private": privateID, "document": documentID, "foreign": foreignID} {
		res := call(http.MethodPost, path, editor, "", request(importer.HTMLImage{Src: "images/cover.png", VersionID: version}), 422)
		if !strings.Contains(res.Body.String(), "media-reference-unavailable") {
			t.Fatalf("%s version: %s", name, res.Body)
		}
	}
	call(http.MethodPost, path, editor, "", request(importer.HTMLImage{Src: "images/cover.png"}), 400)
	call(http.MethodPost, path, editor, "", request(importer.HTMLImage{Src: "a", VersionID: imageID}, importer.HTMLImage{Src: "a", VersionID: imageID}), 400)
	call(http.MethodPost, path, editor, "", map[string]any{"html": strings.Repeat("x", importer.MaxHTMLFragmentBytes+1)}, 400)
	call(http.MethodPost, path, editor, "", map[string]any{"html": "<p>x</p>", "unknown": true}, 400)

	raw := httptest.NewRequest(http.MethodPost, origin.String()+path, bytes.NewReader([]byte(`{"html":"<p>x</p>"}`)))
	raw.Header.Set("Origin", origin.String())
	raw.Header.Set("Content-Type", "text/html")
	raw.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: editor})
	res := httptest.NewRecorder()
	api.ServeHTTP(res, raw)
	if res.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("text/html request = HTTP %d", res.Code)
	}
}
