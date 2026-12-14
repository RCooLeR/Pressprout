package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/jpeg"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/editorialai"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type mediaTestAssistant struct {
	editorialAITestAssistant
	recommend func(editorialai.MediaInput) editorialai.MediaChoice
}

func (p mediaTestAssistant) RecommendMedia(_ context.Context, in editorialai.MediaInput) (editorialai.MediaChoice, error) {
	return p.recommend(in), nil
}

func TestAIMediaHTTPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, typ := uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "desk", Key: "article", Label: "Article"}))
	identity := access.New(store)
	password := uuid.NewString()
	login := func(name string, role access.Role, locale string) (uuid.UUID, string) {
		t.Helper()
		id, err := identity.CreateUser(ctx, site, name, password, role, locale, role == access.Admin)
		must(err)
		s, err := identity.SignIn(ctx, site, name, password)
		must(err)
		return id, s.Token
	}
	_, admin := login("media-operator", access.Admin, "")
	author, translator := login("image-translator", access.Translator, "uk")
	_, english := login("other-language", access.Translator, "en")
	_, disabled := login("other-role", access.Publisher, "")
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: author, EditorID: author,
		Locale: "uk", Slug: "library", Title: "Private article title", Body: json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[]}`)})
	must(err)
	digest := strings.Repeat("a", 64)
	rendition := &storage.FeaturedRendition{Checksum: digest, Size: 80, Height: 8, Width: 10, MediaType: "image/jpeg"}
	register := func(site uuid.UUID, name string, share, inline, cover bool) uuid.UUID {
		t.Helper()
		v, err := store.RegisterPrivateFileVersion(ctx, site, storage.PrivateFileVersion{Name: name, Size: 32, ContentType: "image/jpeg", Checksum: digest})
		must(err)
		if share {
			must(store.SetMediaEditorial(ctx, site, v.ID, true))
		}
		if inline {
			must(store.SetInlineRendition(ctx, site, v.ID, rendition))
		}
		if cover {
			must(store.SetFeaturedRendition(ctx, site, v.ID, rendition))
		}
		return v.ID
	}
	const filename = "book-library.jpg"
	shared := register(site, filename, true, true, false)
	register(uuid.New(), "book-foreign.jpg", true, true, true)
	register(site, "book-operator.jpg", false, true, true)
	register(site, "book-proof.jpg", true, false, false)
	cover := register(site, "book-cover.jpg", true, false, true)
	var captured editorialai.MediaInput
	var concurrent func()
	calls, choice := 0, 1
	provider := mediaTestAssistant{recommend: func(in editorialai.MediaInput) editorialai.MediaChoice {
		calls++
		captured = in
		if concurrent != nil {
			concurrent()
		}
		return editorialai.MediaChoice{Choice: choice}
	}}
	origin, _ := url.Parse("https://desk.example")
	public, _ := url.Parse("https://site.example")
	dir := t.TempDir()
	api, err := New(Config{SiteID: site, HostID: uuid.New(), Store: store, AdminOrigin: origin, PublicOrigin: public, PrivateFilesDir: dir,
		TextAssistant: provider})
	must(err)
	call := editorialAIRequest(t, &api, origin)
	path, tag := "/api/v1/content/"+draft.ContentID.String(), versionTag(draft.Version)
	endpoint := path + "/ai-media-suggestions"
	input := map[string]any{"brief": "Обери фото бібліотеки", "prefix": "book-", "placement": "inline"}
	call("POST", endpoint, "", tag, input, 401)
	call("POST", endpoint, disabled, tag, input, 403)
	call("POST", endpoint, english, tag, input, 404)
	call("POST", endpoint, translator, "", input, 428)
	call("POST", endpoint, translator, versionTag(draft.Version+1), input, 412)
	call("POST", endpoint, translator, tag, map[string]any{"brief": " ", "prefix": "none", "placement": "inline"}, 422)
	type reply struct {
		Revision  int64
		Placement string
		Image     *struct {
			VersionID uuid.UUID `json:"version_id"`
			Name      string
		}
	}
	propose := func(cookie string) reply {
		t.Helper()
		r := call("POST", endpoint, cookie, tag, input, 200)
		if r.Header().Get("ETag") != tag {
			t.Fatal("recommendation lost its draft version")
		}
		var out reply
		must(json.Unmarshal(r.Body.Bytes(), &out))
		return out
	}
	before := call("GET", path, translator, "", nil, 200).Body.Bytes()
	out := propose(translator)
	if calls != 1 || len(captured.Candidates) != 1 || captured.Candidates[0] != (editorialai.MediaCandidate{Choice: 1, Name: filename}) ||
		captured.Brief != input["brief"] || captured.Placement != "inline" || captured.Locale != "uk" || out.Revision != draft.Revision ||
		out.Placement != "inline" || out.Image == nil || out.Image.VersionID != shared || out.Image.Name != filename {
		t.Fatal("translator selection included inaccessible data or returned the wrong version")
	}
	propose(admin)
	if len(captured.Candidates) != 2 {
		t.Fatal("operator candidate scope mismatch")
	}
	input["placement"] = "featured"
	if r := propose(translator); r.Image == nil || r.Image.VersionID != cover {
		t.Fatal("featured choice bypassed readiness")
	}
	t.Run("operator descriptions guide an explicitly requested local search", func(t *testing.T) {
		var jpegData bytes.Buffer
		must(jpeg.Encode(&jpegData, image.NewGray(image.Rect(0, 0, 16, 10)), nil))
		source, err := downloads.Import(ctx, dir, store, site, uuid.Nil, "IMG_0142.jpg", "", &jpegData)
		must(err)
		room := source.ID
		must(store.SetMediaEditorial(ctx, site, room, true))
		must(downloads.PrepareFeaturedImage(ctx, dir, store, site, room))
		entrance := register(site, "IMG_0143.jpg", true, false, true)
		foreign := register(uuid.New(), "IMG_0142.jpg", true, false, true)
		operatorOnly := register(site, "IMG_private.jpg", false, false, true)
		unapproved := register(site, "IMG_unapproved.jpg", true, true, false)
		descPath := func(id uuid.UUID) string { return "/api/v1/media/versions/" + id.String() + "/description" }
		const note = "Читальна зала бібліотеки"
		put := func(id uuid.UUID, revision int64, note string, status int) {
			t.Helper()
			call("PUT", descPath(id), admin, versionTag(revision), map[string]string{"description": note}, status)
		}
		read := call("GET", descPath(room), admin, "", nil, 200)
		if read.Header().Get("ETag") != versionTag(0) {
			t.Fatal("undescribed image has no initial revision")
		}
		call("GET", descPath(foreign), admin, "", nil, 404)
		call("GET", descPath(room), translator, "", nil, 403)
		call("PUT", descPath(room), translator, versionTag(0), map[string]string{"description": note}, 403)
		call("PUT", descPath(room), admin, "", map[string]string{"description": note}, 428)
		call("PUT", descPath(room), admin, versionTag(0), map[string]any{}, 422)
		call("PUT", descPath(room), admin, versionTag(0), map[string]any{"description": nil}, 422)
		put(room, 0, strings.Repeat("x", 1025), 422)
		put(room, 0, note, 200)
		stale := call("PUT", descPath(room), admin, versionTag(0), map[string]string{"description": ""}, 412)
		if stale.Header().Get("ETag") != versionTag(1) {
			t.Fatal("description conflict lost its current revision")
		}
		put(entrance, 0, "Вхід до бібліотеки", 200)
		put(operatorOnly, 0, note, 200)
		put(unapproved, 0, note, 200)
		read = call("GET", descPath(room), admin, "", nil, 200)
		var saved struct {
			VersionID   uuid.UUID `json:"version_id"`
			Revision    int64
			Description string
		}
		must(json.Unmarshal(read.Body.Bytes(), &saved))
		if saved.VersionID != room || saved.Revision != 1 || saved.Description != note || read.Header().Get("ETag") != versionTag(1) {
			t.Fatal("operator read did not return the exact saved description and revision")
		}

		search := map[string]string{"brief": "Обери обкладинку для статті", "placement": "featured", "prefix": "IMG_"}
		request := func() *storage.AssistantImage {
			t.Helper()
			resp := call("POST", endpoint, translator, tag, search, 200)
			var result struct{ Image *storage.AssistantImage }
			must(json.Unmarshal(resp.Body.Bytes(), &result))
			return result.Image
		}
		if image := request(); image == nil || image.Description != "" || len(captured.Candidates) != 2 {
			t.Fatal("filename-only search returned a description or the wrong candidate count")
		}
		for _, candidate := range captured.Candidates {
			if candidate.Description != "" {
				t.Fatal("filename search disclosed library notes to the model")
			}
		}
		search["description_query"] = "зала ЧИТАЛЬНА"
		image := request()
		if image == nil || image.VersionID != room || image.Description != note || len(captured.Candidates) != 1 ||
			captured.Candidates[0] != (editorialai.MediaCandidate{Choice: 1, Name: "IMG_0142.jpg", Description: note}) {
			t.Fatal("explicit search did not return the shared, approved description match")
		}
		preview := func(placement string, version uuid.UUID, articleVersion int64) string {
			return path + "/ai-media-preview/" + placement + "/" + version.String() + "?article_version=" + strconv.FormatInt(articleVersion, 10)
		}
		coverPreview := preview("featured", room, draft.Version)
		call("GET", coverPreview, "", "", nil, 401)
		call("GET", coverPreview, disabled, "", nil, 403)
		call("GET", coverPreview, english, "", nil, 404)
		call("GET", preview("featured", foreign, draft.Version), translator, "", nil, 404)
		call("GET", preview("featured", operatorOnly, draft.Version), translator, "", nil, 404)
		call("GET", preview("featured", unapproved, draft.Version), translator, "", nil, 404)
		call("GET", preview("inline", room, draft.Version), translator, "", nil, 404)
		call("GET", preview("featured", room, draft.Version+1), translator, "", nil, 412)
		approved, err := store.AssistantMediaRendition(ctx, site, room, "featured", false)
		must(err)
		rendered := call("GET", coverPreview, translator, "", nil, 200)
		sha := sha256.Sum256(rendered.Body.Bytes())
		if hex.EncodeToString(sha[:]) != approved.Checksum || rendered.Header().Get("Content-Type") != "image/jpeg" ||
			rendered.Header().Get("Cache-Control") != "private, no-store" || rendered.Header().Get("Cross-Origin-Resource-Policy") != "same-origin" {
			t.Fatal("article editor did not receive the expected private approved JPEG")
		}
		// Even a correction retaining the two indexed words may change which
		// image the model would select. The operator can also withdraw approval.
		concurrent = func() { put(room, 1, note+" на ремонті", 200) }
		if request() != nil {
			t.Fatal("description changed during inference but the old choice survived")
		}
		concurrent = func() { must(store.SetFeaturedRendition(ctx, site, room, nil)) }
		if request() != nil {
			t.Fatal("cover approval withdrawn during recommendation")
		}
		concurrent = nil
		call("GET", coverPreview, translator, "", nil, 404)
		before := calls
		if request() != nil || calls != before {
			t.Fatal("revoked, private or inline-only cover reached inference")
		}
		put(room, 2, "", 200)
		put(room, 2, note, 412)
	})
	choice = 0
	if propose(translator).Image != nil {
		t.Fatal("provider declined all candidates")
	}
	choice = 99
	call("POST", endpoint, translator, tag, input, 502)
	input["prefix"] = "not-present"
	called := calls
	if propose(translator).Image != nil || calls != called {
		t.Fatal("empty search reached provider")
	}
	choice = 1
	input["prefix"] = "book-"
	concurrent = func() { must(store.SetFeaturedRendition(ctx, site, cover, nil)) }
	if propose(translator).Image != nil {
		t.Fatal("recommendation disclosed a revoked rendition")
	}
	input["placement"] = "inline"
	concurrent = func() { must(store.SetMediaEditorial(ctx, site, shared, false)) }
	if propose(translator).Image != nil {
		t.Fatal("recommendation disclosed an unshared version")
	}
	if after := call("GET", path, translator, "", nil, 200); !bytes.Equal(before, after.Body.Bytes()) || after.Header().Get("ETag") != tag {
		t.Fatal("media recommendation changed draft")
	}
	must(store.SetMediaEditorial(ctx, site, shared, true))
	concurrent = func() { must(identity.ChangeGrant(ctx, site, "image-translator", access.Translator, "en")) }
	call(http.MethodPost, endpoint, translator, tag, input, 401)
	concurrent = func() {
		call("PUT", path, admin, tag, map[string]any{"slug": "library", "title": "Another editor's change", "body": json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[]}`)}, 200)
	}
	call("POST", endpoint, admin, tag, input, 412)
}
