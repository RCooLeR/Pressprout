package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/modules"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/modules/commerce/catalog"
)

func TestProductReferencePickerContract(t *testing.T) {
	engine, dsn := ManagedTestDatabase(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	dsnFile, passwordFile := filepath.Join(dir, "database.dsn"), filepath.Join(dir, "password")
	password := uuid.NewString()
	must(os.WriteFile(dsnFile, []byte(dsn), 0600))
	must(os.WriteFile(passwordFile, []byte(password), 0600))
	run := func(args ...string) {
		t.Helper()
		var out bytes.Buffer
		must(Run(ctx, append([]string{"pressprout", "--engine", string(engine), "--dsn-file", dsnFile}, args...), &out, catalog.Register))
	}
	run("site", "init", "--username", "picker-owner", "--password-file", passwordFile)
	run("module", "enable", "--module", catalog.ModuleID)
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer store.Close()
	identity, err := store.InstalledSite(ctx)
	must(err)
	actor, err := store.SiteUserCredential(ctx, identity.SiteID, "picker-owner")
	must(err)
	registry, err := modules.Compile(catalog.Register)
	must(err)
	must(store.UseModuleRegistry(registry))
	kind := uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: identity.SiteID, TypeID: kind, Namespace: "test", Key: "picker", Label: "Picker"}))
	source, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: identity.SiteID, TypeID: kind, OwnerID: actor.UserID, EditorID: actor.UserID, Locale: "en", Title: "Native picker source", Slug: "native-picker", Body: []byte("[]")})
	must(err)
	service := modules.NewManagementService(registry, store)
	authority := storage.ModuleManagementAuthority{SiteID: identity.SiteID, ActorID: actor.UserID}
	products := []uuid.UUID{}
	for index := 1; index <= 12; index++ {
		id := uuid.MustParse(fmt.Sprintf("10000000-0000-4000-8000-%012d", index))
		products = append(products, id)
		cost := catalog.MinorUnits(991337)
		payload, err := json.Marshal(catalog.Product{ID: id, Kind: catalog.Physical, Currency: "UAH", Exponent: 2, Variants: []catalog.Variant{{ID: uuid.New(), SKU: fmt.Sprintf("APPROVED-%02d", index), SaleAmount: 9007199254740993, PrivateSupplierCost: &cost}}})
		must(err)
		_, err = service.Run(ctx, authority, storage.ModuleManagementRequest{Command: catalog.SaveProduct, RecordID: id, RequestID: uuid.New(), Payload: payload})
		must(err)
		if index > 10 {
			_, err = service.Run(ctx, authority, storage.ModuleManagementRequest{Command: catalog.PublishOffer, RecordID: id, RequestID: uuid.New(), ExpectedVersion: 1, Payload: json.RawMessage("{}")})
			must(err)
		}
	}
	cfg := siteConfig{public: "https://picker-public.example", admin: "https://picker-admin.example", themesDir: filepath.Join(dir, "themes")}
	handler, err := newSiteHandler(ctx, identity.SiteID, identity.HostID, store, registry, cfg)
	must(err)
	server := httptest.NewServer(handler)
	defer server.Close()
	headers := http.Header{}
	call := func(method, path string, body []byte, cookie *http.Cookie, want int) ([]byte, []*http.Cookie) {
		t.Helper()
		r, err := http.NewRequestWithContext(ctx, method, server.URL+path, bytes.NewReader(body))
		must(err)
		r.Host = "picker-admin.example"
		r.Header.Set("Origin", cfg.admin)
		for key, values := range headers {
			r.Header[key] = values
		}
		if body != nil {
			r.Header.Set("Content-Type", "application/json")
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		response, err := server.Client().Do(r)
		must(err)
		defer response.Body.Close()
		data, err := io.ReadAll(response.Body)
		must(err)
		if response.StatusCode != want {
			t.Fatalf("%s %s: status %d want %d: %s", method, path, response.StatusCode, want, data)
		}
		if method == "GET" && strings.Contains(path, "module-block-targets") && !strings.Contains(response.Header.Get("Cache-Control"), "no-store") {
			t.Fatal("picker response cacheable")
		}
		return data, response.Cookies()
	}
	login := func(username string) *http.Cookie {
		t.Helper()
		raw, _ := json.Marshal(map[string]string{"username": username, "password": password})
		_, cookies := call("POST", "/api/v1/session", raw, nil, 200)
		if len(cookies) == 0 {
			t.Fatal("missing session")
		}
		return cookies[0]
	}
	owner := login("picker-owner")
	path := "/api/v1/content/" + source.ContentID.String() + "/module-block-targets/" + catalog.ProductBlock
	call("GET", path, nil, nil, 401)
	call("GET", path, nil, owner, 400)
	refresh := func() {
		t.Helper()
		headers = http.Header{}
		raw, _ := call("GET", "/api/v1/modules/admin", nil, owner, 200)
		var state modules.AdminCatalog
		must(json.Unmarshal(raw, &state))
		for _, module := range state.Modules {
			if module.Package.ID == catalog.ModuleID {
				headers.Set("X-Pressprout-Module-Package", module.Package.ID+"@"+module.Package.Version+"#"+module.Package.Digest)
				headers.Set("X-Pressprout-Module-Context", identity.SiteID.String()+"/"+actor.UserID.String()+"/"+module.Generation)
				return
			}
		}
		t.Fatal("catalog not active")
	}
	refresh()
	raw, _ := call("GET", path, nil, owner, 200)
	var first modules.BlockTargetPage
	must(json.Unmarshal(raw, &first))
	if len(first.Items) != 0 || first.NextCursor == "" {
		t.Fatal("filtered first page lost its continuation")
	}
	raw, _ = call("GET", path+"?after="+first.NextCursor, nil, owner, 200)
	var second modules.BlockTargetPage
	must(json.Unmarshal(raw, &second))
	if len(second.Items) != 2 || second.Items[0].Label != "APPROVED-11" || second.NextCursor != "" {
		t.Fatalf("incorrect approved page: %s", raw)
	}
	for _, forbidden := range []string{"991337", "9007199254740993", "private", "public_data", "version", "price", "currency"} {
		if bytes.Contains(raw, []byte(forbidden)) {
			t.Fatalf("picker leaked %q", forbidden)
		}
	}
	selected := path + "?selected=" + products[10].String()
	raw, _ = call("GET", selected, nil, owner, 200)
	if !bytes.Contains(raw, []byte("APPROVED-11")) {
		t.Fatal("selected approved summary missing")
	}
	for _, id := range []uuid.UUID{products[0], uuid.New()} {
		raw, _ = call("GET", path+"?selected="+id.String(), nil, owner, 200)
		if string(raw) != "{\"items\":[]}\n" {
			t.Fatalf("unavailable identity disclosed: %s", raw)
		}
	}
	for _, query := range []string{"?", "?selected=bad", "?selected=" + uuid.Nil.String(), "?after=forged", "?after=a&selected=" + products[10].String(), "?limit=100", "?selected=a&selected=b"} {
		call("GET", path+query, nil, owner, 400)
	}
	oldPackage := headers.Get("X-Pressprout-Module-Package")
	headers.Set("X-Pressprout-Module-Package", oldPackage+"bad")
	call("GET", selected, nil, owner, 412)
	headers.Set("X-Pressprout-Module-Package", oldPackage)
	oldContext := headers.Get("X-Pressprout-Module-Context")
	headers.Set("X-Pressprout-Module-Context", identity.SiteID.String()+"/"+uuid.NewString()+"/1")
	call("GET", selected, nil, owner, 412)
	headers.Set("X-Pressprout-Module-Context", oldContext)
	// Ordinary editorial grants do not acquire catalog operate/private access.
	accessService := access.New(store)
	_, err = accessService.CreateUser(ctx, identity.SiteID, "picker-editor", password, access.Editor, "", false)
	must(err)
	savedHeaders := headers
	headers = http.Header{}
	editor := login("picker-editor")
	headers = savedHeaders
	call("GET", path, nil, editor, 403)
	_, err = accessService.CreateUser(ctx, identity.SiteID, "picker-other", password, access.Admin, "", false)
	must(err)
	headers = http.Header{}
	other := login("picker-other")
	headers = savedHeaders
	call("GET", selected, nil, other, 412)
	// A choice saves only the native reference. Neither article nor offer is published.
	body, _ := json.Marshal(map[string]any{"format": "pressprout.blocks", "version": 1, "blocks": []any{map[string]any{"id": uuid.New(), "type": catalog.ProductBlock, "version": 1, "attrs": map[string]any{"product_id": products[10]}}}})
	input, _ := json.Marshal(map[string]any{"title": source.Title, "slug": source.Slug, "body": json.RawMessage(body), "values": []any{}})
	headers.Set("If-Match", fmt.Sprintf("\"%d\"", source.Version))
	saved, _ := call("PUT", "/api/v1/content/"+source.ContentID.String(), input, owner, 200)
	headers.Del("If-Match")
	if !bytes.Contains(saved, body) || bytes.Contains(saved, []byte("991337")) {
		t.Fatal("draft save changed native reference")
	}
	status, err := store.ContentStatus(ctx, identity.SiteID, source.ContentID)
	must(err)
	if status.PublishedRevision != nil {
		t.Fatal("picker published article")
	}
	run("module", "disable", "--module", catalog.ModuleID)
	call("GET", selected, nil, owner, 404)
	saved, _ = call("GET", "/api/v1/content/"+source.ContentID.String(), nil, owner, 200)
	if !bytes.Contains(saved, body) {
		t.Fatal("disabled module erased stored reference")
	}
	run("module", "enable", "--module", catalog.ModuleID)
	call("GET", selected, nil, owner, 409)
	refresh()
	call("GET", selected, nil, owner, 200)
	_, err = service.Run(ctx, authority, storage.ModuleManagementRequest{Command: catalog.WithdrawOffer, RecordID: products[10], RequestID: uuid.New(), ExpectedVersion: 2, Payload: json.RawMessage("{}")})
	must(err)
	raw, _ = call("GET", selected, nil, owner, 200)
	if string(raw) != "{\"items\":[]}\n" {
		t.Fatal("withdrawn product remains selectable")
	}
}
