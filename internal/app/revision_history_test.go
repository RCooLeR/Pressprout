package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/httpapi"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestRevisionHistoryContract(t *testing.T) {
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || os.Getenv("PRESSPROUT_TEST_RESTORED") != "1" ||
		os.Getenv("PRESSPROUT_TEST_DATABASE") != "pressprout_restore" {
		t.Skip("revision history contract requires a disposable restored database")
	}
	ctx := t.Context()
	store, err := storage.Open(ctx, storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	site, typ, host, field, target, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	def := storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "history", Key: "article", Label: "History",
		Fields: []storage.FieldDefinition{{ID: field, Kind: "integer", Key: "edition_number", TranslationPolicy: storage.TranslationShared, Public: true}}}
	if err = store.ProvisionType(ctx, def); err != nil {
		t.Fatal(err)
	}
	value := func(number int64) []storage.FieldValue {
		return []storage.FieldValue{{ID: uuid.New(), FieldID: field, Kind: "integer", State: "scalar", Integer: &number}}
	}
	source, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Original locale", Slug: "original", Body: []byte(`[]`)})
	if err != nil {
		t.Fatal(err)
	}
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, ContentID: target,
		TranslationGroupID: source.TranslationGroupID, OwnerID: actor, EditorID: actor, Locale: "uk",
		Title: "Retained title", Slug: "retained", Body: []byte(`[{"type":"paragraph","text":"Retained editorial body"}]`),
		Values: value(10)})
	if err != nil {
		t.Fatal(err)
	}
	save := func(version, number int64, title string) storage.Snapshot {
		t.Helper()
		next, err := store.SaveDraft(ctx, storage.SaveDraftInput{ContentID: target, TypeID: typ, EditorID: actor,
			ExpectedVersion: version, Title: title, Slug: "new", Body: []byte(`[]`), Values: value(number)})
		if err != nil {
			t.Fatal(err)
		}
		return next
	}
	public := save(draft.Version, 20, "Published title")
	const publicPath = "/uk/public-article"
	published, err := store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site,
		ContentID: target, ActorID: actor, ExpectedVersion: public.Version}, Revision: public.Revision, HostID: host,
		Path: publicPath, Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	current := save(public.Version+1, 30, "Current draft")

	adminOrigin, _ := url.Parse("https://history.example")
	publicOrigin, _ := url.Parse("https://public.example")
	handler, err := httpapi.New(httpapi.Config{SiteID: site, HostID: host, Store: store, AdminOrigin: adminOrigin, PublicOrigin: publicOrigin})
	if err != nil {
		t.Fatal(err)
	}
	service := access.New(store)
	password := uuid.NewString()
	login := func(name string, role access.Role, locale string) *http.Cookie {
		t.Helper()
		if _, err := service.CreateUser(ctx, site, name, password, role, locale, false); err != nil {
			t.Fatal(err)
		}
		token, err := service.SignIn(ctx, site, name, password)
		if err != nil {
			t.Fatal(err)
		}
		return &http.Cookie{Name: "__Host-pressprout", Value: token.Token}
	}
	allowed := login("target", access.Editor, "")
	limited := login("target-uk", access.Editor, "uk")
	otherLocale := login("other-locale", access.Editor, "en")
	readOnly := login("publisher", access.Publisher, "uk")
	path := "/api/v1/content/" + target.String() + "/revisions"
	call := func(method, path string, cookie *http.Cookie, version int64, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequestWithContext(ctx, method, adminOrigin.String()+path, nil)
		req.Header.Set("Origin", adminOrigin.String())
		req.AddCookie(cookie)
		if version > 0 {
			req.Header.Set("If-Match", fmt.Sprintf(`"%d"`, version))
		}
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, req)
		if out.Code != want || out.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("%s revision endpoint returned %d, want %d", method, out.Code, want)
		}
		return out
	}
	const older = "/1"
	call(http.MethodGet, path, otherLocale, 0, http.StatusNotFound)
	call(http.MethodGet, path+older, otherLocale, 0, http.StatusNotFound)
	call(http.MethodPost, path+older+"/restore", otherLocale, current.Version, http.StatusNotFound)
	call(http.MethodPost, path+older+"/restore", readOnly, current.Version, http.StatusForbidden)
	call(http.MethodPost, path+older+"/restore", allowed, 0, http.StatusPreconditionRequired)
	call(http.MethodPost, path+older+"/restore", allowed, current.Version-1, http.StatusPreconditionFailed)
	list := call(http.MethodGet, path+"?limit=1", allowed, 0, http.StatusOK)
	var page struct {
		Items []storage.RevisionSummary `json:"items"`
		Next  int64                     `json:"next"`
	}
	if err = json.Unmarshal(list.Body.Bytes(), &page); err != nil || len(page.Items) != 1 ||
		page.Items[0].Revision != current.Revision || page.Next != current.Revision ||
		strings.Contains(list.Body.String(), `"body"`) || strings.Contains(list.Body.String(), `"values"`) {
		t.Fatalf("revision summary page did not preserve the bounded metadata shape: %v", err)
	}
	second := call(http.MethodGet, fmt.Sprintf("%s?before=%d&limit=1", path, page.Next), allowed, 0, http.StatusOK)
	if err = json.Unmarshal(second.Body.Bytes(), &page); err != nil || len(page.Items) != 1 || page.Items[0].Revision != public.Revision {
		t.Fatalf("descending keyset cursor did not advance: %v", err)
	}
	detail := call(http.MethodGet, path+older, readOnly, 0, http.StatusOK)
	if !strings.Contains(detail.Body.String(), "Retained editorial body") || strings.Contains(detail.Body.String(), "Current draft") {
		t.Fatal("exact revision did not return its retained content")
	}
	// Restoring an older shared edition changes fields shared with English.
	call(http.MethodPost, path+older+"/restore", limited, current.Version, http.StatusForbidden)
	restored := call(http.MethodPost, path+older+"/restore", allowed, current.Version, http.StatusOK)
	var result struct {
		Version         int64                `json:"version"`
		DraftRevision   int64                `json:"draft_revision"`
		Title           string               `json:"title"`
		Slug            string               `json:"slug"`
		Body            json.RawMessage      `json:"body"`
		Values          []storage.FieldValue `json:"values"`
		SharedEditionID uuid.UUID            `json:"shared_edition_id"`
	}
	if err = json.Unmarshal(restored.Body.Bytes(), &result); err != nil || result.Version != current.Version+1 ||
		result.DraftRevision != current.Revision+1 || string(result.Body) != string(draft.Body) ||
		len(result.Values) != 1 || result.Values[0].Integer == nil || *result.Values[0].Integer != 10 ||
		result.Title != draft.Title || result.Slug != draft.Slug || result.SharedEditionID != draft.SharedEditionID ||
		restored.Header().Get("ETag") != fmt.Sprintf(`"%d"`, current.Version+1) {
		t.Fatalf("restore did not retain the selected draft payload and edition: %v", err)
	}
	history, err := store.GetRevision(ctx, target, typ, draft.Revision)
	if err != nil || history.Title != draft.Title || history.SharedEditionID != draft.SharedEditionID {
		t.Fatalf("restore changed a retained revision: %v", err)
	}
	checkPublic := func() {
		t.Helper()
		page, err := store.LookupPublicPage(ctx, site, host, publicPath)
		if err != nil || page.Revision != public.Revision || page.Generation != published.Generation || page.Title != public.Title ||
			page.Fields["edition_number"] == nil || page.Fields["edition_number"].Value != int64(20) {
			t.Fatalf("restore changed the live publication: %v", err)
		}
	}
	checkPublic()
	def.Fields[0].TranslationPolicy = storage.TranslationExcluded
	if _, err = store.UpdateTypeSchema(ctx, def, 1); err != nil {
		t.Fatal(err)
	}
	call(http.MethodPost, path+older+"/restore", allowed, current.Version+1, http.StatusUnprocessableEntity)
	state, err := store.ContentStatus(ctx, site, target)
	if err != nil || state.Version != current.Version+1 || state.DraftRevision != current.Revision+1 {
		t.Fatalf("invalid restore moved the draft pointer: %v", err)
	}
	checkPublic()
}
