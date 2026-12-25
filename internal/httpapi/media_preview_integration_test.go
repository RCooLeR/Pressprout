package httpapi

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestPrivateMediaPreviewHTTPContract(t *testing.T) {
	ctx := t.Context()
	store := editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, otherSite := uuid.New(), uuid.New(), uuid.New()
	identity := access.New(store)
	password := uuid.NewString()
	_, err := identity.CreateUser(ctx, site, "preview-operator", password, access.Admin, "", true)
	must(err)
	_, err = identity.CreateUser(ctx, site, "preview-editor", password, access.Publisher, "", false)
	must(err)
	_, err = identity.CreateUser(ctx, otherSite, "preview-foreign", password, access.Admin, "", true)
	must(err)
	signIn := func(site uuid.UUID, name string) string {
		t.Helper()
		session, err := identity.SignIn(ctx, site, name, password)
		must(err)
		return session.Token
	}
	operator, editor, foreign := signIn(site, "preview-operator"), signIn(site, "preview-editor"), signIn(otherSite, "preview-foreign")
	dir := t.TempDir()
	origin, _ := url.Parse("https://desk.example")
	publicOrigin, _ := url.Parse("https://public.example")
	config := Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: publicOrigin, PrivateFilesDir: dir}
	api, err := New(config)
	must(err)
	request := editorialAIRequest(t, &api, origin)
	importFile := func(site uuid.UUID, name string, raw []byte) storage.PrivateFileVersion {
		t.Helper()
		version, err := downloads.Import(ctx, dir, store, site, uuid.Nil, name, "", bytes.NewReader(raw))
		must(err)
		return version
	}
	const marker = "private-preview-metadata-secret"
	pixels := image.NewRGBA(image.Rect(0, 0, 8, 6))
	for y := 0; y < 6; y++ {
		for x := 0; x < 8; x++ {
			pixels.Set(x, y, color.RGBA{R: 40, G: 160, B: 80, A: 255})
		}
	}
	var jpg, pngBytes, gifBytes bytes.Buffer
	must(jpeg.Encode(&jpg, pixels, nil))
	must(png.Encode(&pngBytes, pixels))
	must(gif.Encode(&gifBytes, pixels, nil))
	// A valid JPEG COM segment must not reach the rendered review image.
	commentedJPEG := append([]byte{0xff, 0xd8, 0xff, 0xfe, 0, byte(len(marker) + 2)}, []byte(marker)...)
	commentedJPEG = append(commentedJPEG, jpg.Bytes()[2:]...)
	// The same independent three-by-two WebP fixture used by decoder contracts.
	webp, err := base64.StdEncoding.DecodeString("UklGRh4AAABXRUJQVlA4TBEAAAAvAkAAAAfQteZUp/+BiOh/AAA=")
	must(err)
	type fixture struct {
		kind          string
		raw           []byte
		version       storage.PrivateFileVersion
		width, height int
	}
	images := []fixture{{kind: "jpeg", raw: commentedJPEG, width: 8, height: 6}, {kind: "png", raw: pngBytes.Bytes(), width: 8, height: 6}, {kind: "gif", raw: gifBytes.Bytes(), width: 8, height: 6}, {kind: "webp", raw: webp, width: 3, height: 2}}
	for i := range images {
		images[i].version = importFile(site, "private-preview-name-secret."+images[i].kind, images[i].raw)
	}
	unsupported := importFile(site, "private-note.txt", []byte("private preview unsupported source"))
	foreignVersion := importFile(otherSite, "foreign.jpg", commentedJPEG)
	// Revoking public placements must not revoke the operator's private review.
	must(downloads.PrepareFeaturedImage(ctx, dir, store, site, images[0].version.ID))
	must(downloads.PrepareInlineImage(ctx, dir, store, site, images[0].version.ID))
	must(store.SetFeaturedRendition(ctx, site, images[0].version.ID, nil))
	must(store.SetInlineRendition(ctx, site, images[0].version.ID, nil))
	before, err := store.MediaVersions(ctx, site, uuid.Nil, uuid.Nil, 100)
	must(err)
	filesBefore, err := os.ReadDir(dir)
	must(err)
	path := func(id uuid.UUID) string { return "/api/v1/media/versions/" + id.String() + "/preview" }
	request(http.MethodGet, path(images[0].version.ID), "", "", nil, 401)
	request(http.MethodGet, path(images[0].version.ID), editor, "", nil, 403)
	request(http.MethodGet, path(images[0].version.ID), foreign, "", nil, 401)
	request(http.MethodGet, path(foreignVersion.ID), operator, "", nil, 404)
	request(http.MethodGet, path(uuid.New()), operator, "", nil, 404)
	for _, fixture := range images {
		t.Run(fixture.kind, func(t *testing.T) {
			request := editorialAIRequest(t, &api, origin)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			get := request(http.MethodGet, path(fixture.version.ID), operator, "", nil, 200)
			if get.Header().Get("Content-Type") != "image/jpeg" || get.Header().Get("X-Content-Type-Options") != "nosniff" {
				t.Fatalf("unexpected preview headers: %v", get.Header())
			}
			if get.Header().Get("Cross-Origin-Resource-Policy") != "same-origin" {
				t.Fatal("private preview lacked same-origin resource policy")
			}
			decoded, err := jpeg.DecodeConfig(bytes.NewReader(get.Body.Bytes()))
			must(err)
			if decoded.Width != fixture.width || decoded.Height != fixture.height || bytes.Contains(get.Body.Bytes(), []byte(marker)) {
				t.Fatal("preview did not produce stripped JPEG pixels")
			}
			head := request(http.MethodHead, path(fixture.version.ID), operator, "", nil, 200)
			if head.Body.Len() != 0 || head.Header().Get("Content-Type") != "image/jpeg" || head.Header().Get("Content-Length") != strconv.Itoa(get.Body.Len()) {
				t.Fatal("HEAD did not describe the same private JPEG without bytes")
			}
			original, err := os.ReadFile(filepath.Join(dir, fixture.version.Checksum))
			must(err)
			if !bytes.Equal(original, fixture.raw) {
				t.Fatal("preview changed immutable original")
			}
		})
	}
	request(http.MethodGet, path(unsupported.ID), operator, "", nil, 422)
	var logs bytes.Buffer
	previousLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previousLogger) })
	corrupt := images[0]
	blobPath := filepath.Join(dir, corrupt.version.Checksum)
	must(os.Remove(blobPath))
	missing := request(http.MethodGet, path(corrupt.version.ID), operator, "", nil, 503)
	must(os.WriteFile(blobPath, bytes.Repeat([]byte("x"), len(corrupt.raw)), 0o600))
	broken := request(http.MethodGet, path(corrupt.version.ID), operator, "", nil, 503)
	must(os.WriteFile(blobPath, corrupt.raw, 0o600))
	for _, raw := range [][]byte{missing.Body.Bytes(), broken.Body.Bytes(), logs.Bytes()} {
		for _, secret := range []string{dir, "private-preview-name-secret", marker} {
			if bytes.Contains(raw, []byte(secret)) {
				t.Fatal("private preview failure disclosed storage or source details")
			}
		}
	}
	if !bytes.Contains(logs.Bytes(), []byte("code=media_preview_read")) || !bytes.Contains(logs.Bytes(), []byte("code=media_preview_integrity")) {
		t.Fatal("storage failure lacked fixed diagnostic codes")
	}
	config.PrivateFilesDir = ""
	api, err = New(config)
	must(err)
	request(http.MethodGet, path(images[0].version.ID), operator, "", nil, 503)
	config.PrivateFilesDir = dir
	api, err = New(config)
	must(err)
	// Sharing and both rendition approvals remain independently disabled.
	must(store.SetMediaEditorial(ctx, site, images[0].version.ID, false))
	must(store.SetFeaturedRendition(ctx, site, images[0].version.ID, nil))
	must(store.SetInlineRendition(ctx, site, images[0].version.ID, nil))
	request(http.MethodGet, path(images[0].version.ID), operator, "", nil, 200)
	after, err := store.MediaVersions(ctx, site, uuid.Nil, uuid.Nil, 100)
	must(err)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("preview changed private versions, sharing or rendition approvals")
	}
	for _, version := range after {
		if version.Editorial || version.FeaturedRendition || version.InlineRendition {
			t.Fatal("preview enabled public or editorial use")
		}
	}
	filesAfter, err := os.ReadDir(dir)
	must(err)
	if len(filesBefore) != len(filesAfter) {
		t.Fatal("preview installed another private blob")
	}
	items, err := store.EditorialList(ctx, storage.EditorialScope{SiteID: site, Reach: storage.EverythingReach()}, uuid.Nil, 100)
	must(err)
	if len(items) != 0 {
		t.Fatal("preview created content or publication")
	}
	must(identity.Revoke(ctx, site, operator))
	request(http.MethodGet, path(images[0].version.ID), operator, "", nil, 401)
}
