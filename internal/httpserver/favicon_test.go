package httpserver

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestFaviconRequestFollowsTheThemeIcon(t *testing.T) {
	missing := lookupPublicFunc(func(context.Context, uuid.UUID, uuid.UUID, string) (storage.PublicPage, error) {
		return storage.PublicPage{}, storage.ErrNotFound
	})
	icon := "/theme-assets/example/1.0.0/abc/assets/favicon.svg"
	withIcon, err := rendering.LoadEntries(map[string]string{"archive.html": "x"}, map[string]string{"favicon": icon})
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewPublic(uuid.New(), uuid.New(), "https://public.example:8443", missing, withIcon)
	if err != nil {
		t.Fatal(err)
	}
	res := publicRequest(handler, http.MethodGet, "/favicon.ico", nil)
	if res.Code != http.StatusFound || res.Header().Get("Location") != icon {
		t.Fatalf("favicon with a theme icon: %d %q", res.Code, res.Header().Get("Location"))
	}

	// A theme without a favicon asset leaves the path missing, as before.
	plain, err := rendering.LoadEntries(map[string]string{"archive.html": "x"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	handler, err = NewPublic(uuid.New(), uuid.New(), "https://public.example:8443", missing, plain)
	if err != nil {
		t.Fatal(err)
	}
	if res := publicRequest(handler, http.MethodGet, "/favicon.ico", nil); res.Code != http.StatusNotFound {
		t.Fatalf("favicon without a theme icon: %d", res.Code)
	}
}
