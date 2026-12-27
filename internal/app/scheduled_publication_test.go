package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestScheduledPublicationHTTPContract(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || os.Getenv("PRESSPROUT_TEST_DATABASE") == "" || engine == "" || dsn == "" {
		t.Skip("scheduled publication HTTP contract requires a disposable database")
	}
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	var timestamp atomic.Int64
	// The store's clock is pinned for the schedule's windows, but sign-in sets
	// the session's expiry from the real clock, so the pinned clock starts now.
	start := time.Now().UTC().Truncate(time.Second)
	timestamp.Store(start.UnixMicro())
	store, err := storage.Open(ctx, engine, dsn, storage.WithClock(func() time.Time { return time.UnixMicro(timestamp.Load()).UTC() }))
	must(err)
	defer store.Close()
	site, kind := uuid.New(), uuid.New()
	host := site // the main garden of a site that was not installed
	withoutClosingSlash(t, store, site)
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "schedule", Key: "article", Label: "Article"}))
	identity := access.New(store)
	password := uuid.NewString()
	actor, err := identity.CreateUser(ctx, site, "window-admin", password, access.Admin, "", true)
	must(err)
	session, err := identity.SignIn(ctx, site, "window-admin", password)
	must(err)
	cookie := (&http.Cookie{Name: "__Host-pressprout", Value: session.Token}).String()
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Bounded article fixture", Body: []byte("[]")})
	must(err)
	const desk, public = "https://window-desk.example", "https://window-public.example"
	handler, err := siteHandler(ctx, site, host, store, siteConfig{admin: desk, public: public, preview: "https://window-preview.example", themesDir: t.TempDir()})
	must(err)
	request := func(method, origin, path string, body any, expected int) *httptest.ResponseRecorder {
		t.Helper()
		var raw []byte
		if body != nil {
			var err error
			raw, err = json.Marshal(body)
			must(err)
		}
		req := httptest.NewRequest(method, origin+path, bytes.NewReader(raw))
		if origin == desk {
			req.Header.Set("Cookie", cookie)
			req.Header.Set("Origin", desk)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("If-Match", strconv.Quote(strconv.FormatInt(draft.Version, 10)))
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != expected {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, res.Code, expected, res.Body.String())
		}
		return res
	}
	path := "/api/v1/content/" + draft.ContentID.String() + "/schedule"
	const articlePath = "/en/bounded"
	due, end := start.Add(time.Hour), start.Add(2*time.Hour)
	request(http.MethodPut, desk, path, map[string]any{"action": "withdraw", "due_at": due, "expected_generation": 0}, 422)
	resp := request(http.MethodPut, desk, path, map[string]any{"action": "publish", "revision": draft.Revision,
		"path": articlePath, "visibility": "public", "due_at": due, "end_at": end, "expected_generation": 0}, 200)
	var first storage.PublicationSchedule
	must(json.Unmarshal(resp.Body.Bytes(), &first))
	if first.Action != "publish" || first.EndAt == nil || !first.EndAt.Equal(end) {
		t.Fatalf("HTTP registration lost the end: %+v", first)
	}
	request(http.MethodGet, public, articlePath, nil, 404)
	timestamp.Store(due.UnixMicro())
	_, err = store.RunSchedule(ctx, site)
	must(err)
	if page := request(http.MethodGet, public, articlePath, nil, 200); !strings.Contains(page.Body.String(), draft.Title) {
		t.Fatal("window did not render the selected draft")
	}
	var armed storage.PublicationSchedule
	must(json.Unmarshal(request(http.MethodGet, desk, path, nil, 200).Body.Bytes(), &armed))
	if armed.ID != first.ID || armed.Action != "withdraw" || armed.State != "pending" ||
		armed.ExpectedPublicRevision != draft.Revision || armed.ExpectedPublicationGeneration != 1 || armed.WindowPublicationEventID == nil {
		t.Fatalf("HTTP did not expose the pinned withdrawal: %+v", armed)
	}
	timestamp.Store(end.UnixMicro())
	_, err = store.RunSchedule(ctx, site)
	must(err)
	request(http.MethodGet, public, articlePath, nil, 404)
	var finished storage.PublicationSchedule
	must(json.Unmarshal(request(http.MethodGet, desk, path, nil, 200).Body.Bytes(), &finished))
	if finished.State != "completed" || finished.PublicationEventID == nil || *finished.PublicationEventID == *armed.WindowPublicationEventID {
		t.Fatalf("HTTP lost the exact withdrawal event: %+v", finished)
	}
}
