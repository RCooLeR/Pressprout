package app

import (
	"bytes"
	"context"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type restoredImageVariant struct {
	Host, Article, Version uuid.UUID
	ETag                   string
}

// The existing artifact fixture backs up SQL and authoritative blobs, never a
// derivative cache. Source and restored checks run in separate test processes.
func seedRestoredImageVariant(t *testing.T, ctx context.Context, store *storage.Store, site uuid.UUID, dir string) restoredImageVariant {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	kind, actor, host := uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "restore", Key: "responsive", Label: "Restored responsive image"}))
	original := importTestCover(t, ctx, store, dir, site, uuid.Nil, 800, 400)
	must(downloads.PrepareFeaturedImage(ctx, dir, store, site, original.ID))
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Responsive restore", Slug: "responsive-restore", Body: []byte("[]"), FeaturedImageVersionID: &original.ID})
	must(err)
	_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version}, Revision: draft.Revision, HostID: host, Path: "/en/responsive-restore", Visibility: "public"})
	must(err)
	fixture := restoredImageVariant{Host: host, Article: draft.ContentID, Version: original.ID}
	fixture.ETag = verifyRestoredImageVariant(t, ctx, store, site, dir, fixture)
	return fixture
}

func verifyRestoredImageVariant(t *testing.T, ctx context.Context, store *storage.Store, site uuid.UUID, dir string, fixture restoredImageVariant) string {
	t.Helper()
	path := strings.TrimSuffix(content.FeaturedImagePath(fixture.Article, fixture.Version, content.JPEGRendition), ".jpg") + "/small.jpg"
	handler := downloads.FeaturedHandler(site, fixture.Host, store, dir)
	get := func(tag string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil).WithContext(ctx)
		if tag != "" {
			r.Header.Set("If-None-Match", tag)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	response := get("")
	dimensions, err := jpeg.DecodeConfig(bytes.NewReader(response.Body.Bytes()))
	if response.Code != 200 || err != nil || dimensions.Width != 320 || dimensions.Height != 160 {
		t.Fatalf("restored approved pixels did not regenerate: %d %v", response.Code, err)
	}
	tag := response.Header().Get("ETag")
	if tag == "" || (fixture.ETag != "" && tag != fixture.ETag) {
		t.Fatal("cache-free restore changed derivative identity")
	}
	if response = get(tag); response.Code != 304 {
		t.Fatal("restored derivative validator not usable")
	}
	return tag
}

func TestResponsiveImagesRestoreSource(t *testing.T) {
	engine, dsn := ManagedTestDatabase(t)
	if err := storage.Migrate(t.Context(), engine, dsn); err != nil {
		t.Fatal(err)
	}
	seedPrivateRestore(t)
}
