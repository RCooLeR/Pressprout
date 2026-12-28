package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/forms"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestPublicFormOriginFlagsFailBeforeDatabase(t *testing.T) {
	for _, value := range []string{"*", "https://reader.example/path", "http://reader.example", "null"} {
		var output bytes.Buffer
		if err := Run(t.Context(), []string{"pressprout", "serve", "--public-form-origin", value}, &output); err == nil || !strings.Contains(err.Error(), "public-form-origin") {
			t.Fatalf("invalid command origin did not fail before database: %v", err)
		}
	}
}

type lostPublicFormResponse struct {
	*storage.Store
	lose bool
}

func (s *lostPublicFormResponse) SubmitForm(ctx context.Context, site uuid.UUID, key string, version int64, id uuid.UUID, fields map[uuid.UUID]string) (storage.FormReceipt, error) {
	receipt, err := s.Store.SubmitForm(ctx, site, key, version, id, fields)
	if err == nil && s.lose {
		s.lose = false
		return storage.FormReceipt{}, context.DeadlineExceeded
	}
	return receipt, err
}

func TestPublicFormHeadlessHTTPContract(t *testing.T) {
	engine, dsn := ManagedTestDatabase(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer store.Close()
	other, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer other.Close()
	site, kind, field := uuid.New(), uuid.New(), uuid.New()
	host := site // the main garden of a site that was not installed
	const cms, reader = "https://forms.example", "https://reader.example"
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "forms", Key: "survey", Label: "Survey", Fields: []storage.FieldDefinition{{ID: field, Key: "year", Kind: "integer", Required: true}}}))
	definition := storage.FormDefinition{Key: "survey", Title: "Survey", Locale: "fr", TypeID: kind, Enabled: true, FieldIDs: []uuid.UUID{field}, NotifyFrom: "desk@example.test", NotifyTo: "private-review@example.test"}
	version, err := store.SaveForm(ctx, site, 0, definition)
	must(err)
	turnOnModules(t, store, builtinmodules.HeadlessAPI)
	config := siteConfig{public: cms, themesDir: t.TempDir(), publicContentAPIOrigins: []string{reader}}
	readOnly, err := siteHandler(ctx, site, host, store, config)
	must(err)
	request := func(handler http.Handler, method, path, origin, accept string, values url.Values) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, cms+path, strings.NewReader(values.Encode())).WithContext(ctx)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if accept != "" {
			r.Header.Set("Accept", accept)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	const path = forms.PathPrefix + "survey"
	const accept = "application/vnd.pressprout.form+json"
	input := func(id uuid.UUID, value string) url.Values {
		return url.Values{"submission_id": {id.String()}, "version": {"1"}, field.String(): {value}}
	}
	if w := request(readOnly, "POST", path, reader, accept, input(uuid.New(), "2026")); w.Code != 403 || w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("read origin enabled visitor command")
	}
	config.publicFormOrigins = []string{reader}
	h, err := siteHandler(ctx, site, host, other, config)
	must(err)
	read := request(h, "GET", httpserver.ContentAPIPath+"/forms?key=survey", reader, "", nil)
	if read.Code != 200 || strings.Contains(read.Body.String(), definition.NotifyTo) || read.Header().Get("Content-Language") != "fr" {
		t.Fatalf("site-owned public definition failed: %d %s", read.Code, read.Body)
	}
	var dto struct {
		Version   string
		SubmitURL string `json:"submit_url"`
		Fields    []struct{ ID uuid.UUID }
	}
	must(json.Unmarshal(read.Body.Bytes(), &dto))
	if dto.Version != "1" || dto.SubmitURL != cms+path || len(dto.Fields) != 1 || dto.Fields[0].ID != field {
		t.Fatal("definition lost exact native binding")
	}
	page := request(h, "GET", path, "", "", nil)
	nonce := regexp.MustCompile(`name="submission_id" value="([a-f0-9-]+)"`).FindStringSubmatch(page.Body.String())
	if page.Code != 200 || len(nonce) != 2 {
		t.Fatal("native fallback form unavailable")
	}
	id := uuid.MustParse(nonce[1])
	if w := request(h, "POST", path, reader, accept, input(id, "invalid")); w.Code != 422 {
		t.Fatal("invalid typed value accepted")
	}
	native := request(h, "POST", path, cms, "text/html", input(id, "9223372036854775807"))
	if native.Code != 200 || !strings.Contains(native.Body.String(), id.String()) {
		t.Fatal("native form did not return private receipt")
	}
	external := request(h, "POST", path, reader, accept, input(id, "9223372036854775807"))
	if external.Code != 200 || external.Header().Get("Access-Control-Allow-Origin") != reader || external.Header().Get("Access-Control-Allow-Credentials") != "" || strings.Contains(external.Body.String(), "9223372036854775807") {
		t.Fatal("external replay changed receipt privacy")
	}
	if w := request(h, "POST", path, reader, accept, input(id, "2025")); w.Code != 409 || !strings.Contains(w.Body.String(), `"restart":true`) {
		t.Fatal("changed replay was accepted")
	}
	values, err := store.FormSubmission(ctx, site, "survey", id)
	must(err)
	if len(values) != 1 || *values[0].Integer != 9223372036854775807 {
		t.Fatal("native and headless payload precision differs")
	}
	// Simulate a lost response after an actual commit; the next HTTP request
	// goes to a separate pool and must recover the original private receipt.
	lost := &lostPublicFormResponse{Store: store, lose: true}
	uncertain, err := forms.NewHandler(site, cms, lost, reader)
	must(err)
	lostID := uuid.New()
	w := request(uncertain, "POST", path, reader, accept, input(lostID, "2027"))
	if w.Code != 503 || strings.Contains(w.Body.String(), lostID.String()) || strings.Contains(w.Body.String(), "2027") || w.Header().Get("ETag") != "" {
		t.Fatal("uncertain response falsely confirmed or disclosed submission")
	}
	w = request(h, "POST", path, reader, accept, input(lostID, "2027"))
	if w.Code != 200 || !strings.Contains(w.Body.String(), lostID.String()) {
		t.Fatal("lost response retry did not recover receipt")
	}
	rows, err := store.FormReceipts(ctx, site, "survey", uuid.Nil, 10)
	must(err)
	if len(rows) != 2 {
		t.Fatal("invalid/duplicate/uncertain request changed distinct receipt count")
	}
	// Fill the shared minute counter through a disposable database connection.
	driver := "mysql"
	if engine == storage.PostgreSQL {
		driver = "pgx"
	}
	db, err := sql.Open(driver, dsn)
	must(err)
	defer db.Close()
	q := "UPDATE public_forms SET window_count=120,window_minute=window_minute+10 WHERE form_key='survey'"
	_, err = db.ExecContext(ctx, q)
	must(err)
	w = request(h, "POST", path, reader, accept, input(uuid.New(), "2028"))
	if w.Code != 429 || w.Header().Get("Retry-After") != "60" {
		t.Fatal("shared rate limit lost retry contract")
	}
	if w := request(h, "POST", path, reader, accept, input(id, "9223372036854775807")); w.Code != 200 {
		t.Fatal("replay charged quota")
	}
	definition.Title = "New survey"
	version, err = store.SaveForm(ctx, site, version, definition)
	must(err)
	if version != 2 {
		t.Fatal("form edit did not advance version")
	}
	if w := request(h, "POST", path, reader, accept, input(id, "9223372036854775807")); w.Code != 409 {
		t.Fatal("old receipt bypassed current form version")
	}
	definition.Enabled = false
	_, err = store.SaveForm(ctx, site, version, definition)
	must(err)
	if w := request(h, "GET", httpserver.ContentAPIPath+"/forms?key=survey", reader, "", nil); w.Code != 404 || w.Header().Get("ETag") != "" {
		t.Fatal("disabled definition remained available")
	}
	if w := request(h, "POST", path, reader, accept, input(uuid.New(), "2028")); w.Code != 404 {
		t.Fatal("disabled form accepted submission")
	}
	if _, err := store.PublicForm(ctx, uuid.New(), "survey"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal("form crossed site ownership")
	}
}
