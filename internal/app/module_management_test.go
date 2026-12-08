package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/modules"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/modules/commerce/catalog"
)

func TestModuleManagementCLIHTTPContract(t *testing.T) {
	engine, dsn := ManagedTestDatabase(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	dsnFile, passwordFile := filepath.Join(dir, "database.dsn"), filepath.Join(dir, "operator.password")
	password := uuid.NewString()
	must(os.WriteFile(dsnFile, []byte(dsn), 0600))
	must(os.WriteFile(passwordFile, []byte(password), 0600))
	run := func(args ...string) ([]byte, error) {
		var output bytes.Buffer
		err := Run(ctx, append([]string{"pressprout", "--engine", string(engine), "--dsn-file", dsnFile}, args...), &output, catalog.Register)
		return output.Bytes(), err
	}
	_, err := run("site", "init", "--username", "catalog-owner", "--password-file", passwordFile)
	must(err)
	_, err = run("module", "enable", "--module", catalog.ModuleID)
	must(err)
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer store.Close()
	identity, err := store.InstalledSite(ctx)
	must(err)
	actor, err := store.SiteUserCredential(ctx, identity.SiteID, "catalog-owner")
	must(err)
	registry, err := modules.Compile(catalog.Register)
	must(err)
	must(store.UseModuleRegistry(registry))
	id := uuid.New()
	cost := catalog.MinorUnits(991337)
	product := catalog.Product{ID: id, Currency: "EUR", Exponent: 2, Variants: []catalog.Variant{{ID: uuid.New(), SKU: "CLI-FIRST", SaleAmount: 9007199254740993, PrivateSupplierCost: &cost}, {ID: uuid.New(), SKU: "CLI-SECOND", SaleAmount: 0}}}
	payload, err := json.Marshal(product)
	must(err)
	payloadFile := filepath.Join(dir, "product.json")
	must(os.WriteFile(payloadFile, payload, 0600))
	request := uuid.NewString()
	args := []string{"module", "data", "run", "--actor-id", actor.UserID.String(), "--record-id", id.String(), "--command", catalog.SaveProduct, "--expected-version", "0", "--request-id", request, "--file", payloadFile}
	receipt, err := run(args...)
	must(err)
	if strings.Contains(string(receipt), "991337") || strings.Contains(string(receipt), "private_data") {
		t.Fatal("CLI receipt retained private payload")
	}
	replay, err := run(args...)
	must(err)
	if !bytes.Equal(receipt, replay) {
		t.Fatal("CLI replay changed receipt")
	}
	raw, err := run("module", "data", "read", "--actor-id", actor.UserID.String(), "--record-id", id.String(), "--aggregate", catalog.Products)
	must(err)
	var snapshot storageSnapshot
	must(json.Unmarshal(raw, &snapshot))
	if snapshot.Version != 1 || !strings.Contains(string(snapshot.PrivateData), "991337") || strings.Contains(string(snapshot.PublicData), "991337") {
		t.Fatal("operator read lost data or public/private separation")
	}
	const adminHost, publicHost = "catalog-admin.example", "catalog-public.example"
	cfg := siteConfig{public: "https://" + publicHost, admin: "https://" + adminHost, themesDir: filepath.Join(dir, "themes"), traceEvery: 1}
	handler, err := newSiteHandler(ctx, identity.SiteID, identity.HostID, store, registry, cfg)
	must(err)
	server := httptest.NewServer(handler)
	defer server.Close()
	preconditions := http.Header{}
	httpCall := func(method, path string, body []byte, cookie *http.Cookie, origin bool, status int) ([]byte, []*http.Cookie) {
		t.Helper()
		request, err := http.NewRequestWithContext(ctx, method, server.URL+path, bytes.NewReader(body))
		must(err)
		request.Host = adminHost
		for key, values := range preconditions {
			request.Header[key] = values
		}
		if body != nil {
			request.Header.Set("Content-Type", "application/json")
		}
		if origin {
			request.Header.Set("Origin", cfg.admin)
		}
		if cookie != nil {
			request.AddCookie(cookie)
		}
		response, err := server.Client().Do(request)
		must(err)
		defer response.Body.Close()
		data, err := io.ReadAll(response.Body)
		must(err)
		if response.StatusCode != status {
			t.Fatalf("%s %s status=%d want=%d response=%s", method, path, response.StatusCode, status, data)
		}
		return data, response.Cookies()
	}
	login, _ := json.Marshal(map[string]string{"username": "catalog-owner", "password": password})
	_, cookies := httpCall(http.MethodPost, "/api/v1/session", login, nil, true, 200)
	if len(cookies) == 0 {
		t.Fatal("missing operator session")
	}
	cookie := cookies[0]
	readPath := "/api/v1/modules/aggregates/" + catalog.Products + "/" + id.String()
	httpCall(http.MethodGet, readPath, nil, nil, false, 401)
	raw, _ = httpCall(http.MethodGet, readPath, nil, cookie, false, 200)
	if !strings.Contains(string(raw), "991337") {
		t.Fatal("authorized private HTTP read lost supplier cost")
	}
	listPath := "/api/v1/modules/aggregates/" + catalog.Products
	httpCall(http.MethodGet, listPath, nil, nil, false, 401)
	listed, _ := httpCall(http.MethodGet, listPath+"?limit=1", nil, cookie, false, 200)
	if bytes.Contains(listed, []byte("991337")) || bytes.Contains(listed, []byte("private_data")) || !bytes.Contains(listed, []byte(id.String())) {
		t.Fatal("operator list leaked private state or omitted its public record")
	}
	httpCall(http.MethodGet, listPath+"?", nil, cookie, false, 400)
	httpCall(http.MethodGet, listPath+"?after="+strings.Repeat("a", 4097), nil, cookie, false, 400)
	httpCall(http.MethodGet, listPath+"?limit=11", nil, cookie, false, 400)
	httpCall(http.MethodGet, listPath+"?limit=1&limit=1", nil, cookie, false, 400)
	httpCall(http.MethodGet, listPath+"?after=forged", nil, cookie, false, 400)
	// The SDK catalog is metadata only and its context remains attached to the
	// operation even when the ambient cookie or activation changes in between.
	httpCall(http.MethodGet, "/api/v1/modules/admin", nil, nil, false, 401)
	catalogRaw, _ := httpCall(http.MethodGet, "/api/v1/modules/admin", nil, cookie, false, 200)
	var adminCatalog modules.AdminCatalog
	must(json.Unmarshal(catalogRaw, &adminCatalog))
	if adminCatalog.SiteID != identity.SiteID || adminCatalog.UserID != actor.UserID {
		t.Fatal("catalog has wrong actor/site")
	}
	var current modules.AdminModule
	for _, module := range adminCatalog.Modules {
		if module.Package.ID == catalog.ModuleID {
			current = module
		}
	}
	if current.Generation == "" || bytes.Contains(catalogRaw, []byte("private_supplier_cost")) || bytes.Contains(catalogRaw, []byte("product_receipts")) {
		t.Fatal("catalog missing binding or leaking storage/private data")
	}
	packageHeader := current.Package.ID + "@" + current.Package.Version + "#" + current.Package.Digest
	contextHeader := identity.SiteID.String() + "/" + actor.UserID.String() + "/" + current.Generation
	preconditions.Set("X-Pressprout-Module-Package", packageHeader)
	preconditions.Set("X-Pressprout-Module-Context", contextHeader)
	httpCall(http.MethodGet, readPath, nil, cookie, false, 200)
	secondProduct := product
	secondProduct.ID = uuid.New()
	secondPayload, err := json.Marshal(secondProduct)
	must(err)
	secondRequest, err := json.Marshal(storage.ModuleManagementRequest{RecordID: secondProduct.ID, RequestID: uuid.New(), ExpectedVersion: 0, Payload: secondPayload})
	must(err)
	httpCall(http.MethodPost, "/api/v1/modules/management/"+catalog.SaveProduct, secondRequest, cookie, true, 200)
	firstPage, _ := httpCall(http.MethodGet, listPath+"?limit=1", nil, cookie, false, 200)
	var listPage struct {
		Next string `json:"next_cursor"`
	}
	must(json.Unmarshal(firstPage, &listPage))
	if listPage.Next == "" {
		t.Fatal("missing next cursor")
	}
	httpCall(http.MethodGet, listPath+"?limit=1&after="+listPage.Next, nil, cookie, false, 200)
	preconditions.Set("X-Pressprout-Module-Package", packageHeader+"bad")
	httpCall(http.MethodGet, readPath, nil, cookie, false, 412)
	preconditions.Set("X-Pressprout-Module-Package", packageHeader)
	otherVerifier, err := access.NewPasswordVerifier(password)
	must(err)
	_, err = store.CreateSiteUser(ctx, identity.SiteID, "catalog-second", otherVerifier, storage.UserGrant{Role: "admin"}, false)
	must(err)
	// The catalog came from the first operator. The operation's next HTTP request
	// is authenticated as another otherwise-authorized operator.
	preconditions = http.Header{}
	otherLogin, _ := json.Marshal(map[string]string{"username": "catalog-second", "password": password})
	_, otherCookies := httpCall(http.MethodPost, "/api/v1/session", otherLogin, nil, true, 200)
	if len(otherCookies) == 0 {
		t.Fatal("missing second operator cookie")
	}
	preconditions.Set("X-Pressprout-Module-Package", packageHeader)
	preconditions.Set("X-Pressprout-Module-Context", contextHeader)
	httpCall(http.MethodGet, readPath, nil, otherCookies[0], false, 412)
	preconditions = http.Header{}
	httpCall(http.MethodGet, listPath+"?after="+listPage.Next, nil, otherCookies[0], false, 400)
	preconditions.Set("X-Pressprout-Module-Package", packageHeader)
	preconditions.Set("X-Pressprout-Module-Context", contextHeader)
	_, err = run("module", "disable", "--module", catalog.ModuleID)
	must(err)
	_, err = run("module", "enable", "--module", catalog.ModuleID)
	must(err)
	httpCall(http.MethodGet, readPath, nil, cookie, false, 409)
	httpCall(http.MethodGet, listPath+"?after="+listPage.Next, nil, cookie, false, 409)
	// Receipt replay is also a context-bound operation; no old context is adopted.
	oldReplay, _ := json.Marshal(storage.ModuleManagementRequest{RecordID: id, RequestID: uuid.MustParse(request), ExpectedVersion: 0, Payload: json.RawMessage(payload)})
	httpCall(http.MethodPost, "/api/v1/modules/management/"+catalog.SaveProduct, oldReplay, cookie, true, 409)
	preconditions = http.Header{}
	freshRaw, _ := httpCall(http.MethodGet, "/api/v1/modules/admin", nil, cookie, false, 200)
	var fresh modules.AdminCatalog
	must(json.Unmarshal(freshRaw, &fresh))
	for _, module := range fresh.Modules {
		if module.Package.ID == catalog.ModuleID {
			generation, err := strconv.ParseInt(module.Generation, 10, 64)
			must(err)
			previous, err := strconv.ParseInt(current.Generation, 10, 64)
			must(err)
			if generation <= previous {
				t.Fatal("activation ABA retained old generation")
			}
		}
	}
	product.Variants[0].SKU = "HTTP-FIRST"
	payload, err = json.Marshal(product)
	must(err)
	body, err := json.Marshal(storage.ModuleManagementRequest{RecordID: id, RequestID: uuid.New(), ExpectedVersion: 1, Payload: payload})
	must(err)
	// The route owns command identity and ordinary host CSRF rules remain active.
	writePath := "/api/v1/modules/management/" + catalog.SaveProduct
	httpCall(http.MethodPost, writePath, body, cookie, false, 403)
	raw, _ = httpCall(http.MethodPost, writePath, body, cookie, true, 200)
	if strings.Contains(string(raw), "991337") {
		t.Fatal("HTTP mutation receipt retained supplier cost")
	}
	httpReplay, _ := httpCall(http.MethodPost, writePath, body, cookie, true, 200)
	if !bytes.Equal(raw, httpReplay) {
		t.Fatal("HTTP replay changed receipt")
	}
	httpCall(http.MethodPost, writePath, []byte(`{"record_id":"`+id.String()+`","record_id":"`+id.String()+`"}`), cookie, true, 400)
	var traces struct {
		Items []struct {
			ID uuid.UUID `json:"id"`
		} `json:"items"`
	}
	raw, _ = httpCall(http.MethodGet, "/api/v1/diagnostics?view=summary", nil, cookie, false, 200)
	must(json.Unmarshal(raw, &traces))
	if len(traces.Items) == 0 {
		t.Fatal("management action did not retain metadata-only diagnostics")
	}
	for _, trace := range traces.Items {
		detail, _ := httpCall(http.MethodGet, "/api/v1/diagnostics/"+trace.ID.String(), nil, cookie, false, 200)
		if bytes.Contains(detail, []byte("991337")) || bytes.Contains(detail, []byte("HTTP-FIRST")) || bytes.Contains(detail, []byte("private_supplier_cost_minor")) {
			t.Fatal("management trace retained a private catalog payload")
		}
	}
	must(store.ChangeSiteUserGrant(ctx, identity.SiteID, "catalog-owner", storage.UserGrant{Role: "editor"}))
	_, err = run("module", "data", "read", "--actor-id", actor.UserID.String(), "--record-id", id.String(), "--aggregate", catalog.Products)
	if !errors.Is(err, storage.ErrModuleManagementForbidden) {
		t.Fatal("CLI ignored revoked live operator grant")
	}
	httpCall(http.MethodGet, readPath, nil, cookie, false, 401)
	must(store.ChangeSiteUserGrant(ctx, identity.SiteID, "catalog-owner", storage.UserGrant{Role: "admin"}))
	must(store.VerifyModuleAggregates(ctx, registry))
	for _, secret := range []string{dsn, password} {
		if bytes.Contains(receipt, []byte(secret)) {
			t.Fatal("CLI exposed private deployment credentials")
		}
	}
}

type storageSnapshot struct {
	Version     int64           `json:"version"`
	PrivateData json.RawMessage `json:"private_data"`
	PublicData  json.RawMessage `json:"public_data"`
}
