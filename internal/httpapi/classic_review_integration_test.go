package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/content"
	"pressprout/internal/importer"
	"pressprout/internal/storage"
)

func TestClassicImageReviewHTTPContract(t *testing.T) {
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
	createUser := func(name string, role access.Role, locale string, item uuid.UUID) (uuid.UUID, string) {
		t.Helper()
		id, err := identity.CreateUser(ctx, site, name, password, role, locale, item, role == access.Admin)
		must(err)
		session, err := identity.SignIn(ctx, site, name, password)
		must(err)
		return id, session.Token
	}
	owner, admin := createUser("classic-image-admin", access.Admin, "", uuid.Nil)
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "classic", Key: "article", Label: "Article"}))
	const sourceHTML = `<p>Opening paragraph</p><figure><img src="https://source.example/wp-content/harbor.jpg?private-key=original" alt="Harbor"><figcaption>At sunrise</figcaption></figure>`
	source, err := json.Marshal(map[string]any{"format": "pressprout.blocks", "version": 1, "blocks": []any{map[string]any{
		"id": uuid.New(), "type": "wordpress.source", "version": 1,
		"attrs": map[string]string{"post_id": "10", "source_html": sourceHTML},
	}}})
	must(err)
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind,
		OwnerID: owner, EditorID: owner, Title: "Illustrated draft", Slug: "illustrated", Locale: "en", Body: source})
	must(err)
	heldSource, err := json.Marshal(map[string]any{"format": "pressprout.blocks", "version": 1, "blocks": []any{map[string]any{
		"id": uuid.New(), "type": "wordpress.source", "version": 1,
		"attrs": map[string]string{"post_id": "11", "source_html": "<p>Intro</p>\r\n<p>Later\r<B style=retained-value>Bold</b></p>"},
	}}})
	must(err)
	other, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind,
		OwnerID: owner, EditorID: owner, Title: "Other draft", Slug: "other", Locale: "en", Body: heldSource})
	must(err)
	_, editor := createUser("classic-image-editor", access.Editor, "en", draft.ContentID)
	_, otherArticle := createUser("classic-image-other-article", access.Editor, "en", other.ContentID)
	_, otherLocale := createUser("classic-image-other-locale", access.Editor, "uk", uuid.Nil)
	_, readOnly := createUser("classic-image-read-only", access.Publisher, "", uuid.Nil)

	register := func(siteID uuid.UUID, name, mime string) uuid.UUID {
		t.Helper()
		version, err := store.RegisterPrivateFileVersion(ctx, siteID, storage.PrivateFileVersion{
			Name: name, ContentType: mime, Size: 1, Checksum: strings.Repeat("a", 64),
		})
		must(err)
		return version.ID
	}
	imageID := register(site, "destination.png", "image/png")
	privateID := register(site, "private-metadata.jpg", "image/jpeg")
	foreignID := register(uuid.New(), "foreign.png", "image/png")
	documentID := register(site, "document.pdf", "application/pdf")
	must(store.SetMediaEditorial(ctx, site, imageID, true))
	must(store.SetMediaEditorial(ctx, site, documentID, true))

	const publicPath = "/en/illustrated"
	_, err = store.Publish(ctx, storage.PublishInput{
		PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: owner, ExpectedVersion: draft.Version},
		HostID:            host, Revision: draft.Revision, Path: publicPath, Visibility: "public",
	})
	must(err)
	status, err := store.ContentStatus(ctx, site, draft.ContentID)
	must(err)
	tag := versionTag(status.Version)
	origin, _ := url.Parse("https://desk.example")
	publicOrigin, _ := url.Parse("https://public.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: publicOrigin})
	must(err)
	call := editorialAIRequest(t, &api, origin)
	heldPath := "/api/v1/content/" + other.ContentID.String() + "/wordpress-classic-preview"
	heldResponse := call(http.MethodPost, heldPath, otherArticle, versionTag(other.Version), nil, 200)
	var held importer.ClassicReview
	must(json.Unmarshal(heldResponse.Body.Bytes(), &held))
	wantIssue := importer.ClassicReviewIssue{Line: 3, Tag: "b", Attribute: "style"}
	if held.Held != "unsupported_attributes" || held.Issue == nil || *held.Issue != wantIssue ||
		len(held.Body) != 0 || strings.Contains(heldResponse.Body.String(), "retained-value") ||
		heldResponse.Header().Get("ETag") != versionTag(other.Version) {
		t.Fatal("Classic preview did not return the safe location for the held source")
	}
	articlePath := "/api/v1/content/" + draft.ContentID.String()
	previewPath := articlePath + "/wordpress-classic-preview"
	before := call(http.MethodGet, articlePath, editor, "", nil, 200).Body.Bytes()
	call(http.MethodPost, previewPath, "", tag, nil, 401)
	call(http.MethodPost, previewPath, readOnly, tag, nil, 403)
	call(http.MethodPost, previewPath, otherArticle, tag, nil, 404)
	call(http.MethodPost, previewPath, otherLocale, tag, nil, 404)
	call(http.MethodPost, previewPath, editor, "", nil, 428)
	call(http.MethodPost, previewPath, editor, "W/"+tag, nil, 412)
	if stale := call(http.MethodPost, previewPath, editor, versionTag(status.Version+1), nil, 412); stale.Header().Get("ETag") != tag {
		t.Fatal("stale preview did not return the current version ETag")
	}
	preview := func(token string, payload any, held string) importer.ClassicReview {
		t.Helper()
		res := call(http.MethodPost, previewPath, token, tag, payload, 200)
		var review importer.ClassicReview
		must(json.Unmarshal(res.Body.Bytes(), &review))
		if res.Header().Get("ETag") != tag || review.Held != held || (held == "") != (len(review.Body) > 0) {
			t.Fatalf("unexpected preview for hold %q: %s", held, res.Body)
		}
		return review
	}
	discovery := preview(editor, nil, "image_mapping_required")
	if len(discovery.Images) != 1 {
		t.Fatalf("expected one source image: %+v", discovery.Images)
	}
	image := discovery.Images[0]
	if image.ID == uuid.Nil || image.Filename != "harbor.jpg" || image.Alt != "Harbor" || image.Caption != "At sunrise" {
		t.Fatalf("unexpected image descriptor: %+v", image)
	}
	if again := preview(editor, json.RawMessage("null"), "image_mapping_required"); len(again.Images) != 1 || again.Images[0] != image {
		t.Fatal("legacy request changed the source descriptor")
	}
	type mapping struct {
		ID        uuid.UUID `json:"id"`
		VersionID uuid.UUID `json:"version_id"`
	}
	mappings := func(images ...mapping) map[string]any { return map[string]any{"images": images} }
	selectImage := func(versionID uuid.UUID) map[string]any { return mappings(mapping{image.ID, versionID}) }
	call(http.MethodPost, previewPath, editor, tag, selectImage(uuid.Nil), 400)
	call(http.MethodPost, previewPath, editor, tag, mappings(mapping{uuid.Nil, imageID}), 400)
	call(http.MethodPost, previewPath, editor, tag, mappings(mapping{image.ID, imageID}, mapping{image.ID, privateID}), 400)
	call(http.MethodPost, previewPath, editor, tag, map[string]bool{"unknown": true}, 400)
	tooMany := make([]mapping, importer.MaxClassicReviewBlocks+1)
	for i := range tooMany {
		tooMany[i] = mapping{uuid.New(), imageID}
	}
	call(http.MethodPost, previewPath, editor, tag, mappings(tooMany...), 400)
	preview(editor, mappings(mapping{uuid.New(), imageID}), "invalid_image_mapping")
	for _, denied := range []uuid.UUID{uuid.New(), privateID, foreignID, documentID} {
		preview(editor, selectImage(denied), "invalid_image_mapping")
	}
	preview(admin, selectImage(foreignID), "invalid_image_mapping")
	preview(admin, selectImage(documentID), "invalid_image_mapping")
	privateProposal := preview(admin, selectImage(privateID), "")
	call(http.MethodPut, articlePath, editor, tag, map[string]any{
		"title": draft.Title, "slug": draft.Slug, "body": privateProposal.Body,
	}, 422)
	proposal := preview(editor, selectImage(imageID), "")
	if after := call(http.MethodGet, articlePath, editor, "", nil, 200).Body.Bytes(); !bytes.Equal(before, after) {
		t.Fatal("preview changed the persisted draft")
	}
	save := map[string]any{"title": draft.Title, "slug": draft.Slug, "body": proposal.Body}
	must(store.SetMediaEditorial(ctx, site, imageID, false))
	preview(editor, selectImage(imageID), "invalid_image_mapping")
	call(http.MethodPut, articlePath, editor, tag, save, 422)
	must(store.SetMediaEditorial(ctx, site, imageID, true))
	var saved article
	must(json.Unmarshal(call(http.MethodPut, articlePath, editor, tag, save, 200).Body.Bytes(), &saved))
	blocks, native, err := content.ParseBlocks(saved.Body)
	must(err)
	if !native || len(blocks) != 2 || blocks[1].ImageVersionID != imageID || blocks[1].Alt != image.Alt || blocks[1].Caption != image.Caption ||
		!bytes.Contains(saved.Body, []byte(`"type":"wordpress.source"`)) {
		t.Fatal("saved draft lost the native image or retained source")
	}
	call(http.MethodPost, previewPath, editor, tag, selectImage(imageID), 412)
	public, _, err := store.ResolvePublic(ctx, site, host, publicPath)
	must(err)
	if public.Revision != draft.Revision {
		t.Fatal("saving the proposal changed the published revision")
	}
	call(http.MethodPost, articlePath+"/publication", admin, versionTag(saved.Version), map[string]any{
		"revision": saved.DraftRevision, "path": publicPath, "visibility": "public",
	}, 200)
	public, _, err = store.ResolvePublic(ctx, site, host, publicPath)
	must(err)
	published, err := store.GetRevision(ctx, draft.ContentID, kind, public.Revision)
	must(err)
	if public.Revision != saved.DraftRevision || !bytes.Contains(published.Body, []byte(`"type":"core.image"`)) {
		t.Fatal("publishing did not select the native image revision")
	}
	if _, err := store.PublishedInlineRendition(ctx, site, host, draft.ContentID, imageID); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("publishing bypassed inline rendition approval: %v", err)
	}
}
