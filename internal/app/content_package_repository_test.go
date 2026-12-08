package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/httpapi"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestRepositoryContentPackageCLIContract(t *testing.T) {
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
	site, typ, host := uuid.New(), uuid.New(), uuid.New()
	identity := access.New(store)
	password := uuid.NewString()
	actor, err := identity.CreateUser(ctx, site, "repository-package-owner", password, access.Admin, "", true)
	must(err)
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "contract", Key: "article", Label: "Articles"}))
	anchor, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Existing native edition", Body: json.RawMessage("[]")})
	must(err)
	// Reuse the actual destination schema digest without constructing a fake
	// source installation. The authored entry has its own stable identity/prose.
	artifact, err := store.ExportContentPackage(ctx, site, actor, []storage.ContentPackageSelection{{ContentID: anchor.ContentID, Revision: anchor.Revision}})
	must(err)
	artifact.Version = 3
	artifact.SourceSiteID = uuid.Nil
	artifact.Source = &storage.ContentPackageSource{Kind: "repository", ID: uuid.New()}
	entry := &artifact.Entries[0]
	entry.ContentID = uuid.New()
	entry.Locale = "uk"
	entry.Document.Title = "Самостійна стаття репозиторію"
	target := storage.ContentPromotionTarget{SourceContentID: entry.ContentID, TypeID: typ, Locale: "uk", TranslationSource: &storage.ContentPromotionTranslationSource{ContentID: anchor.ContentID, Revision: anchor.Revision, Version: anchor.Version}}
	root := t.TempDir()
	dsnFile := filepath.Join(root, "dsn")
	must(os.WriteFile(dsnFile, []byte(dsn), 0600))
	write := func(name string, raw []byte) string {
		t.Helper()
		path := filepath.Join(root, name)
		must(os.WriteFile(path, raw, 0600))
		return path
	}
	packageRaw := mustPackageJSON(t, artifact)
	file := write("repository-package.json", packageRaw)
	targets := write("targets.json", mustPackageJSON(t, []storage.ContentPromotionTarget{target}))
	run := func(mode string, args ...string) ([]byte, error) {
		var out bytes.Buffer
		prefix := []string{"pressprout", "--engine", string(engine), "--dsn-file", dsnFile, "content", "package", mode, "--site-id", site.String(), "--actor-id", actor.String(), "--host-id", host.String(), "--file", file, "--targets", targets}
		err := Run(ctx, append(prefix, args...), &out)
		return out.Bytes(), err
	}
	origin, _ := url.Parse("https://desk.example")
	api, err := httpapi.New(httpapi.Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: origin})
	must(err)
	session, err := identity.SignIn(ctx, site, "repository-package-owner", password)
	must(err)
	request := func(method, path string, raw []byte, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, origin.String()+path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", origin.String())
		req.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: session.Token})
		out := httptest.NewRecorder()
		api.ServeHTTP(out, req)
		if out.Code != want {
			t.Fatalf("repository package HTTP status=%d want=%d", out.Code, want)
		}
		return out
	}
	// Custom package decoding must preserve json/v2 unknown/case/duplicate rules
	// at both existing production entry points, not merely a unit alias decoder.
	for _, bad := range []string{
		strings.Replace(string(packageRaw), "\"version\":3", "\"VERSION\":3", 1),
		strings.Replace(string(packageRaw), "\"source\":", "\"SOURCE\":", 1),
		strings.Replace(string(packageRaw), "\"entries\":", "\"entries\":[],\"entries\":", 1),
		strings.Replace(string(packageRaw), "\"title\":", "\"TITLE\":", 1),
		strings.Replace(string(packageRaw), "\"source\":", "\"source_site_id\":null,\"source\":", 1),
	} {
		must(os.WriteFile(file, []byte(bad), 0600))
		if _, err := run("preview"); !errors.Is(err, storage.ErrInvalid) {
			t.Fatal("CLI relaxed authored identity/parser", err)
		}
		raw := append([]byte("{\"package\":"), []byte(bad)...)
		raw = append(raw, []byte(",\"targets\":")...)
		raw = append(raw, mustPackageJSON(t, []storage.ContentPromotionTarget{target})...)
		raw = append(raw, '}')
		request(http.MethodPost, "/api/v1/content-packages/preview", raw, 400)
	}
	must(os.WriteFile(file, packageRaw, 0600))
	raw, err := run("preview")
	must(err)
	var plan storage.ContentPromotionPlan
	must(json.Unmarshal(raw, &plan))
	if len(plan.Entries[0].Conflicts) > 0 {
		t.Fatal("valid authored package preview conflicted")
	}
	payload := map[string]any{"package": artifact, "targets": []storage.ContentPromotionTarget{target}}
	httpPlan := request(http.MethodPost, "/api/v1/content-packages/preview", mustPackageJSON(t, payload), 200)
	var other storage.ContentPromotionPlan
	must(json.Unmarshal(httpPlan.Body.Bytes(), &other))
	if other.Fingerprint != plan.Fingerprint {
		t.Fatal("CLI/HTTP repository plans differ")
	}
	requestID := uuid.New()
	raw, err = run("apply", "--request-id", requestID.String(), "--expected-plan", plan.Fingerprint)
	must(err)
	var receipt storage.ContentPromotionReceipt
	must(json.Unmarshal(raw, &receipt))
	payload["request_id"], payload["expected_plan"] = requestID, plan.Fingerprint
	repeated := request(http.MethodPost, "/api/v1/content-packages/apply", mustPackageJSON(t, payload), 200)
	var retry storage.ContentPromotionReceipt
	must(json.Unmarshal(repeated.Body.Bytes(), &retry))
	if !bytes.Equal(mustPackageJSON(t, receipt), mustPackageJSON(t, retry)) {
		t.Fatal("HTTP retry changed repository receipt")
	}
	link := request(http.MethodGet, "/api/v1/content/"+receipt.Entries[0].ContentID.String()+"/promotion-link", nil, 200)
	if bytes.Contains(link.Body.Bytes(), []byte("source_site_id")) || !bytes.Contains(link.Body.Bytes(), []byte("repository")) {
		t.Fatal("repository namespace represented as source site")
	}
	saved, err := store.GetRevision(ctx, receipt.Entries[0].ContentID, typ, receipt.Entries[0].Revision)
	must(err)
	if saved.TranslationGroupID != anchor.TranslationGroupID || saved.Title != entry.Document.Title {
		t.Fatal("repository import lost authored/native language identity")
	}
	status, err := store.ContentStatus(ctx, site, saved.ContentID)
	must(err)
	if status.PublishedRevision != nil {
		t.Fatal("repository import published implicitly")
	}
}
