package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestLifecycleHTTPContract covers deleting a term like WordPress (usage
// counts, new revisions, restore without the term) and deleting a trashed
// article permanently.
func TestLifecycleHTTPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, typeID := uuid.New(), uuid.New(), uuid.New()
	identity := access.New(store)
	first := true
	login := func(name string, role access.Role, locale string) (string, uuid.UUID) {
		t.Helper()
		password := uuid.NewString()
		id, err := identity.CreateUser(ctx, site, name, password, role, locale, first)
		first = false
		must(err)
		session, err := identity.SignIn(ctx, site, name, password)
		must(err)
		return session.Token, id
	}
	operator, operatorID := login("lifecycle-admin", access.Admin, "")
	publisher, _ := login("lifecycle-publisher", access.Publisher, "en")
	editor, _ := login("lifecycle-editor", access.Editor, "en")
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typeID, Namespace: "lifecycle", Key: "story", Label: "Story"}))
	origin, _ := url.Parse("https://desk.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: origin})
	must(err)
	request := editorialAIRequest(t, &api, origin)
	decodeBody := func(reply *httptest.ResponseRecorder, value any) {
		t.Helper()
		must(json.Unmarshal(reply.Body.Bytes(), value))
	}
	term, err := store.RegisterTaxonomyTerm(ctx, storage.TaxonomyTermInput{SiteID: site, Kind: "category", Locale: "en", Label: "Retired", Slug: "retired"})
	must(err)
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typeID, Locale: "en", OwnerID: operatorID, EditorID: operatorID,
		Title: "Lifecycle story", Slug: "lifecycle", Body: []byte(`[]`), TermIDs: []uuid.UUID{term.ID}})
	must(err)
	_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID,
		ActorID: operatorID, ExpectedVersion: draft.Version}, HostID: host, Revision: draft.Revision, Path: "/en/lifecycle", Visibility: "public"})
	must(err)
	termPath := "/api/v1/taxonomy/terms/" + term.ID.String()
	articlePath := "/api/v1/content/" + draft.ContentID.String()

	t.Run("delete a term like WordPress", func(t *testing.T) {
		request("GET", termPath+"/usage?locale=en", editor, "", nil, 403)
		request("GET", termPath+"/usage", operator, "", nil, 400)
		request("GET", termPath+"/usage?locale=en&extra=1", operator, "", nil, 400)
		request("GET", "/api/v1/taxonomy/terms/"+uuid.NewString()+"/usage?locale=en", operator, "", nil, 404)
		var usage storage.TaxonomyTermUsage
		decodeBody(request("GET", termPath+"/usage?locale=en", operator, "", nil, 200), &usage)
		if usage.Revision == "" || usage != (storage.TaxonomyTermUsage{Articles: 1, Published: 1, Revision: usage.Revision}) {
			t.Fatalf("usage %+v", usage)
		}
		request("DELETE", termPath+"?locale=en", publisher, "", nil, 403)
		var deleted storage.TaxonomyTermDeletion
		decodeBody(request("DELETE", termPath+"?locale=en", operator, "", map[string]any{"expected_state": storage.TaxonomyTermSnapshot{Label: "Retired", Slug: "retired"}}, 200), &deleted)
		if deleted != (storage.TaxonomyTermDeletion{Articles: 1, Published: 1}) {
			t.Fatalf("deletion %+v", deleted)
		}
		request("GET", termPath+"/usage?locale=en", operator, "", nil, 404)
		request("DELETE", termPath+"?locale=en", operator, "", map[string]any{"expected_state": storage.TaxonomyTermSnapshot{Label: "Retired", Slug: "retired"}}, 404)
		var current article
		decodeBody(request("GET", articlePath, operator, "", nil, 200), &current)
		if len(current.TermIDs) != 0 || current.DraftRevision != 2 || current.PublishedRevision == nil || *current.PublishedRevision != 2 {
			t.Fatalf("article after term deletion %+v", current.ContentStatus)
		}
		// Restoring the first revision leaves the deleted term out and says so.
		var restored article
		decodeBody(request("POST", articlePath+"/revisions/1/restore", operator, versionTag(current.Version), nil, 200), &restored)
		if len(restored.TermIDs) != 0 || len(restored.DroppedTermIDs) != 1 || restored.DroppedTermIDs[0] != term.ID || restored.DraftRevision != 3 {
			t.Fatalf("restore %+v dropped %v", restored.ContentStatus, restored.DroppedTermIDs)
		}
	})

	t.Run("delete a trashed article permanently", func(t *testing.T) {
		var current article
		decodeBody(request("GET", articlePath, operator, "", nil, 200), &current)
		request("DELETE", articlePath, operator, versionTag(current.Version), nil, 409)
		var trashed article
		decodeBody(request("PUT", articlePath+"/trash", publisher, versionTag(current.Version), nil, 200), &trashed)
		tag := versionTag(trashed.Version)
		request("DELETE", articlePath, publisher, tag, nil, 403)
		request("DELETE", articlePath, editor, tag, nil, 404)
		request("DELETE", articlePath, operator, "", nil, 428)
		request("DELETE", articlePath, operator, versionTag(trashed.Version-1), nil, 412)
		var record storage.ContentPurge
		decodeBody(request("DELETE", articlePath, operator, tag, nil, 200), &record)
		if record.ContentID != draft.ContentID || record.Revisions != 3 || record.ActorID != operatorID || record.Locale != "en" {
			t.Fatalf("purge record %+v", record)
		}
		request("GET", articlePath, operator, "", nil, 404)
		request("DELETE", articlePath, operator, tag, nil, 404)
		request("DELETE", "/api/v1/content/not-an-id", operator, tag, nil, 404)
	})
}
