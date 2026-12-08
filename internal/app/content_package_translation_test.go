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
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/httpapi"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Use the actual existing CLI registration and authenticated HTTP adapter. The
// source is a real native site; this does not invent an authored-source origin.
func TestContentPackageTranslationCLIContract(t *testing.T) {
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
	site, kind, host, sourceSite, sourceType := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	identity := access.New(store)
	password := uuid.NewString()
	actor, err := identity.CreateUser(ctx, site, "package-translation-owner", password, access.Admin, "", true)
	must(err)
	sourceActor, err := identity.CreateUser(ctx, sourceSite, "package-translation-source", uuid.NewString(), access.Admin, "", true)
	must(err)
	shared, summary := uuid.New(), uuid.New()
	fields := []storage.FieldDefinition{{ID: shared, Key: "topic_id", Kind: "text", Required: true, TranslationPolicy: storage.TranslationShared}, {ID: summary, Key: "summary", Kind: "text"}}
	for _, definition := range []storage.TypeDefinition{{SiteID: site, TypeID: kind, Namespace: "native", Key: "article", Label: "Article", Fields: fields}, {SiteID: sourceSite, TypeID: sourceType, Namespace: "native", Key: "article", Label: "Source article", Fields: fields}} {
		must(store.ProvisionType(ctx, definition))
	}
	values := func(text string) []storage.FieldValue {
		return []storage.FieldValue{{ID: uuid.New(), FieldID: shared, Kind: "text", State: "scalar", Text: new("stable.topic")}, {ID: uuid.New(), FieldID: summary, Kind: "text", State: "scalar", Ordinal: 1, Text: new(text)}}
	}
	anchor, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Destination anchor", Body: json.RawMessage("[]"), Values: values("Anchor description")})
	must(err)
	source, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: sourceSite, TypeID: sourceType, OwnerID: sourceActor, EditorID: sourceActor, Locale: "uk", Title: "Самостійна українська стаття", Body: json.RawMessage("[]"), Values: values("Самостійний опис")})
	must(err)
	root := t.TempDir()
	write := func(name string, value any) string {
		t.Helper()
		raw, err := json.Marshal(value)
		must(err)
		path := filepath.Join(root, name)
		must(os.WriteFile(path, raw, 0600))
		return path
	}
	dsnFile := filepath.Join(root, "dsn")
	must(os.WriteFile(dsnFile, []byte(dsn), 0600))
	run := func(site, actor uuid.UUID, mode string, args ...string) ([]byte, error) {
		prefix := []string{"pressprout", "--engine", string(engine), "--dsn-file", dsnFile, "content", "package", mode, "--site-id", site.String(), "--actor-id", actor.String()}
		var out bytes.Buffer
		err := Run(ctx, append(prefix, args...), &out)
		return out.Bytes(), err
	}
	selections := write("selections.json", []storage.ContentPackageSelection{{ContentID: source.ContentID, Revision: source.Revision}})
	packageFile := filepath.Join(root, "package.json")
	_, err = run(sourceSite, sourceActor, "export", "--selections", selections, "--output", packageFile)
	must(err)
	target := storage.ContentPromotionTarget{SourceContentID: source.ContentID, TypeID: kind, Locale: "uk", TranslationSource: &storage.ContentPromotionTranslationSource{ContentID: anchor.ContentID, Revision: anchor.Revision, Version: anchor.Version}}
	targets := write("targets.json", []storage.ContentPromotionTarget{target})
	previewArgs := []string{"--file", packageFile, "--targets", targets, "--host-id", host.String()}
	raw, err := run(site, actor, "preview", previewArgs...)
	must(err)
	var blocked storage.ContentPromotionPlan
	must(json.Unmarshal(raw, &blocked))
	if !slices.Contains(blocked.Entries[0].Conflicts, "translation_values_must_be_translated") {
		t.Fatal("normal full export was silently stripped")
	}
	raw, err = os.ReadFile(packageFile)
	must(err)
	var artifact storage.ContentPackage
	must(json.Unmarshal(raw, &artifact))
	// Deliberately prepare a translated-only transfer; the importer itself must
	// not silently discard shared values from an ordinary exported package.
	artifact.Entries[0].Document.Values = slices.DeleteFunc(slices.Clone(artifact.Entries[0].Document.Values), func(v storage.FieldValue) bool { return v.FieldID == shared })
	packageFile = write("translated-only.json", artifact)
	previewArgs[1] = packageFile
	raw, err = run(site, actor, "preview", previewArgs...)
	must(err)
	var plan storage.ContentPromotionPlan
	must(json.Unmarshal(raw, &plan))
	if len(plan.Entries[0].Conflicts) != 0 || plan.Entries[0].TranslationSource == nil {
		t.Fatal("existing CLI could not preview native grouping")
	}
	origin, _ := url.Parse("https://desk.example")
	api, err := httpapi.New(httpapi.Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: origin})
	must(err)
	session, err := identity.SignIn(ctx, site, "package-translation-owner", password)
	must(err)
	request := func(path string, payload any, originHeader string, token string, want int) *httptest.ResponseRecorder {
		t.Helper()
		raw, err := json.Marshal(payload)
		must(err)
		req := httptest.NewRequest(http.MethodPost, origin.String()+path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		if originHeader != "" {
			req.Header.Set("Origin", originHeader)
		}
		if token != "" {
			req.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: token})
		}
		out := httptest.NewRecorder()
		api.ServeHTTP(out, req)
		// Never print response bodies or authentication material.
		if out.Code != want {
			t.Fatalf("native package HTTP status=%d want=%d", out.Code, want)
		}
		return out
	}
	payload := map[string]any{"package": artifact, "targets": []storage.ContentPromotionTarget{target}}
	request("/api/v1/content-packages/preview", payload, "", session.Token, 403)
	request("/api/v1/content-packages/preview", payload, origin.String(), "", 401)
	httpPreview := request("/api/v1/content-packages/preview", payload, origin.String(), session.Token, 200)
	var httpPlan storage.ContentPromotionPlan
	must(json.Unmarshal(httpPreview.Body.Bytes(), &httpPlan))
	if httpPlan.Fingerprint != plan.Fingerprint {
		t.Fatal("CLI and HTTP did not share reviewed native plan")
	}
	// Actual CLI application consumes that same reviewed input; HTTP retry
	// returns its committed receipt and cannot create a second edition.
	requestID := uuid.New()
	raw, err = run(site, actor, "apply", "--file", packageFile, "--targets", targets, "--host-id", host.String(), "--request-id", requestID.String(), "--expected-plan", plan.Fingerprint)
	must(err)
	var receipt storage.ContentPromotionReceipt
	must(json.Unmarshal(raw, &receipt))
	payload["request_id"], payload["expected_plan"] = requestID, plan.Fingerprint
	retry := request("/api/v1/content-packages/apply", payload, origin.String(), session.Token, 200)
	var repeated storage.ContentPromotionReceipt
	must(json.Unmarshal(retry.Body.Bytes(), &repeated))
	if string(mustPackageJSON(t, repeated)) != string(mustPackageJSON(t, receipt)) {
		t.Fatal("HTTP retry did not return CLI receipt")
	}
	snapshot, err := store.GetRevision(ctx, receipt.Entries[0].ContentID, kind, receipt.Entries[0].Revision)
	must(err)
	if snapshot.TranslationGroupID != anchor.TranslationGroupID || snapshot.SharedEditionID != anchor.SharedEditionID || snapshot.Title != source.Title {
		t.Fatal("adapter lost native grouping, field edition or authored body")
	}
	policy, err := store.ArticleQualityPolicy(ctx, site, snapshot.ContentID, actor)
	must(err)
	if policy.SourceContentID == nil || *policy.SourceContentID != anchor.ContentID || policy.SourceRevision != anchor.Revision {
		t.Fatal("adapter omitted native translation source provenance")
	}
	status, err := store.ContentStatus(ctx, site, snapshot.ContentID)
	must(err)
	if status.PublishedRevision != nil {
		t.Fatal("grouped package import published implicitly")
	}
	original, err := store.GetRevision(ctx, source.ContentID, sourceType, source.Revision)
	must(err)
	if original.TranslationGroupID != source.TranslationGroupID || original.Title != source.Title {
		t.Fatal("package import mutated original source")
	}
	// Stale anchor context must be refused before a different apply writes.
	anchor, err = store.SaveDraft(ctx, storage.SaveDraftInput{ContentID: anchor.ContentID, TypeID: kind, EditorID: actor, ExpectedVersion: anchor.Version, Title: "Changed destination anchor", Body: anchor.Body, Values: anchor.Values})
	must(err)
	payload["request_id"] = uuid.New()
	request("/api/v1/content-packages/apply", payload, origin.String(), session.Token, 412)
	if _, err := store.GetRevision(ctx, snapshot.ContentID, kind, snapshot.Revision+1); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal("stale adapter wrote another draft", err)
	}
}

func mustPackageJSON(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
