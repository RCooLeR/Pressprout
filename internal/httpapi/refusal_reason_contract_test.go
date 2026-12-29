package httpapi

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestRefusalReasonHTTPContract sends the mistakes that people and programs
// make most often. Each answer says what is wrong instead of "invalid", and a
// schedule is refused for the same address as a publication.
func TestRefusalReasonHTTPContract(t *testing.T) {
	ctx := t.Context()
	engine, dsn := editorialTestDatabase(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	t.Cleanup(func() { _ = store.Close() })
	installed, err := store.InstallSite(ctx, "refusal-owner", "fixture-verifier", builtinmodules.Defaults())
	must(err)
	site, host := installed.SiteID, installed.HostID
	identity := access.New(store)
	admin, err := identity.CreateUser(ctx, site, "refusal-admin", "refusal-password-1", access.Admin, "", false)
	must(err)
	session, err := identity.SignIn(ctx, site, "refusal-admin", "refusal-password-1")
	must(err)
	origin, _ := url.Parse("https://desk.example")
	public, _ := url.Parse("https://public.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: public})
	must(err)
	send := editorialAIRequest(t, &api, origin)
	north, err := store.CreateGarden(ctx, storage.CreateGardenInput{SiteID: site, ActorID: admin, Key: "north", Name: "North", Address: "north", AllTypes: true})
	must(err)

	page := func(slug string) storage.Snapshot {
		t.Helper()
		draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, GardenID: host, TypeID: installed.PageTypeID,
			OwnerID: admin, EditorID: admin, Locale: "en", Title: slug, Slug: slug, Body: json.RawMessage(`[]`)})
		must(err)
		return draft
	}
	taken := page("taken")
	_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: taken.ContentID, ActorID: admin, ExpectedVersion: taken.Version},
		HostID: host, Revision: taken.Revision, Path: "/taken", Visibility: "public"})
	must(err)
	draft := page("draft")
	address := "/api/v1/content/" + draft.ContentID.String()
	refused := func(name, method, path, tag string, body any, status int, field, reason string) {
		t.Helper()
		var answer struct {
			Title  string `json:"title"`
			Field  string `json:"field_key"`
			Reason string `json:"reason"`
		}
		must(json.Unmarshal(send(method, path, session.Token, tag, body, status).Body.Bytes(), &answer))
		if answer.Field != field || !strings.Contains(answer.Reason, reason) || !strings.Contains(answer.Title, answer.Reason) {
			t.Errorf("%s: field %q reason %q title %q; want field %q and %q", name, answer.Field, answer.Reason, answer.Title, field, reason)
		}
	}
	save := func(change map[string]any) map[string]any {
		body := map[string]any{"title": "Draft", "slug": "draft", "body": json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[]}`), "values": []any{}, "term_ids": []any{}}
		for key, value := range change {
			body[key] = value
		}
		return body
	}
	blocks := func(raw string) map[string]any { return save(map[string]any{"body": json.RawMessage(raw)}) }

	// A term of another garden is as unavailable as one that does not exist,
	// and the answer does not tell which of both it is.
	foreign, err := store.RegisterTaxonomyTerm(ctx, storage.TaxonomyTermInput{SiteID: site, GardenID: north.GardenID, Kind: "tag", Locale: "en", Label: "Northern", Slug: "northern"})
	must(err)
	for name, term := range map[string]uuid.UUID{"unknown term": uuid.New(), "term of another garden": foreign.ID} {
		refused(name, http.MethodPut, address, `"1"`, save(map[string]any{"term_ids": []string{term.String()}}), 422, "term_ids", "not available in this garden and language")
	}
	refused("unknown block", http.MethodPut, address, `"1"`, blocks(`{"format":"pressprout.blocks","version":1,"blocks":[{"id":"`+uuid.NewString()+`","type":"nonsense"}]}`), 422, "", "body")
	refused("long description", http.MethodPut, address, `"1"`, blocks(`{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"description":"`+strings.Repeat("x", 5000)+`"}}`), 422, "", "description")
	refused("unknown SEO field", http.MethodPut, address, `"1"`, blocks(`{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"canonical":"nonsense"}}`), 422, "", `"canonical"`)
	refused("wrong canonical page", http.MethodPut, address, `"1"`, blocks(`{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"canonical_content_id":"nonsense"}}`), 422, "", "canonical_content_id")

	publish := func(path string) map[string]any {
		return map[string]any{"revision": 1, "path": path, "visibility": "public"}
	}
	refused("address of another page", http.MethodPost, address+"/publication", `"1"`, publish("/taken"), 409, "path", "another page uses /taken")
	refused("address of another garden", http.MethodPost, address+"/publication", `"1"`, publish("/north/draft"), 409, "path", "belongs to garden /north")
	planned := publish("/north/draft")
	planned["due_at"], planned["timezone"], planned["expected_generation"] = time.Now().Add(time.Hour).UTC().Format(time.RFC3339), "UTC", 0
	refused("schedule at an address of another garden", http.MethodPut, address+"/schedule", `"1"`, planned, 409, "path", "belongs to garden /north")

	typeID := uuid.New()
	summary := storage.FieldDefinition{ID: uuid.New(), Key: "summary", Kind: "text", MaxLength: 80}
	definition := storage.TypeDefinition{SiteID: site, TypeID: typeID, Namespace: "refusal", Key: "report", Label: "Report", Fields: []storage.FieldDefinition{summary}}
	must(store.ProvisionType(ctx, definition))
	definition.Fields = append(definition.Fields, storage.FieldDefinition{ID: uuid.New(), Key: "author_note", Kind: "text", Required: true})
	refused("new required field", http.MethodPut, "/api/v1/types/"+typeID.String(), `"1"`, definition, 422, "", "author_note")
	definition.Fields = nil
	refused("removed field", http.MethodPut, "/api/v1/types/"+typeID.String(), `"1"`, definition, 422, "", "summary")
}
