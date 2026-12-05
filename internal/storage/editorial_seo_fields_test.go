package storage

import (
	"crypto/sha256"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

// Whoever edits SEO edits all SEO fields: an account or key without seo saves a draft body only
// with its SEO fields as saved, and starts a new draft without any.
func TestEditorialSEOFieldsContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	initial := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	var clock atomic.Int64
	clock.Store(initial.Unix())
	store.now = func() time.Time { return time.Unix(clock.Load(), 0).UTC() }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want := func(err, expected error) {
		t.Helper()
		if !errors.Is(err, expected) {
			t.Fatalf("got %v want %v", err, expected)
		}
	}
	admin, err := store.CreateSiteUser(ctx, contractSite, "seo-admin", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	_, err = store.CreateManagedSiteRole(ctx, contractSite, admin, "custom:writer", "Writer", []string{"content"})
	must(err)
	writer, err := store.CreateSiteUser(ctx, contractSite, "seo-writer", "fixture-verifier", UserGrant{Role: "custom:writer"}, false)
	must(err)
	editor, err := store.CreateSiteUser(ctx, contractSite, "seo-editor", "fixture-verifier", UserGrant{Role: "editor"}, false)
	must(err)
	epoch, err := store.RuntimeEpoch(ctx)
	must(err)
	session := func(actor uuid.UUID) EditorialAuthority {
		t.Helper()
		digest := sha256.Sum256([]byte(uuid.NewString()))
		must(store.CreateUserSession(ctx, contractSite, actor, 1, digest, initial.Add(time.Hour)))
		return EditorialAuthority{Kind: EditorialSession, SiteID: contractSite, ActorID: actor, SessionDigest: digest, ExpectedEpoch: epoch}
	}
	writing, editing := session(writer), session(editor)
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "seo", Key: "article", Label: "Article"}))
	body := func(description string) []byte {
		return []byte(`{"format":"pressprout.blocks","version":1,"seo":{"description":"` + description + `"},"blocks":[]}`)
	}
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: editor, EditorID: editor,
		Locale: "en", Title: "SEO fields", Body: body("Saved description")})
	must(err)
	save := func(a EditorialAuthority, version int64, title string, document []byte) (EditorialDraftResult, error) {
		return store.SaveEditorialDraft(ctx, a, EditorialDraftChange{ContentID: draft.ContentID, ExpectedVersion: version, Title: title, Body: document})
	}

	// The writer saves its text with the SEO fields as saved, even reformatted.
	saved, err := save(writing, draft.Version, "Writer text", []byte(`{"version":1,"blocks":[],"seo":{"description":"Saved description"},"format":"pressprout.blocks"}`))
	must(err)
	version := saved.Snapshot.Version
	// Changing or clearing them is refused, and the draft stays as saved.
	_, err = save(writing, version, "Writer text", body("Changed description"))
	want(err, ErrSEOFieldsForbidden)
	_, err = save(writing, version, "Writer text", []byte(`{"format":"pressprout.blocks","version":1,"blocks":[]}`))
	want(err, ErrSEOFieldsForbidden)
	// A stale version reports the stale version, not the SEO fields.
	_, err = save(writing, draft.Version, "Writer text", body("Changed description"))
	if err == nil || errors.Is(err, ErrSEOFieldsForbidden) {
		t.Fatalf("stale writer save returned %v", err)
	}
	// The editor holds seo and changes them.
	saved, err = save(editing, version, "Editor text", body("Editor description"))
	must(err)
	version = saved.Snapshot.Version

	// The editor's key without seo is limited the same way.
	issued, err := store.CreatePersonalKey(ctx, editing, "Content only", PersonalKeyPolicy{Capabilities: []string{"content"}, ExpiresAt: initial.Add(30 * time.Minute)})
	must(err)
	_, digest, err := ParsePersonalKeyCredential(issued.Credential)
	must(err)
	key := EditorialAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: editor, ExpectedEpoch: epoch,
		KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: digest, Operation: PersonalKeySave}
	_, err = save(key, version, "Key text", body("Key description"))
	want(err, ErrSEOFieldsForbidden)
	saved, err = save(key, version, "Key text", body("Editor description"))
	must(err)

	// A new draft starts with SEO fields only from an account that holds seo.
	creation := func(document []byte) EditorialDraftCreation {
		return EditorialDraftCreation{TypeID: contractType, Locale: "en", EditorialDraftChange: EditorialDraftChange{Title: "New draft", Body: document}}
	}
	_, err = store.CreateEditorialDraft(ctx, OperationAuthority(writing), creation(body("Writer description")))
	want(err, ErrSEOFieldsForbidden)
	created, err := store.CreateEditorialDraft(ctx, OperationAuthority(writing), creation([]byte(`{"format":"pressprout.blocks","version":1,"blocks":[]}`)))
	must(err)
	must(store.FenceDraftCreationRelease(ctx, created.Release))
	created, err = store.CreateEditorialDraft(ctx, OperationAuthority(editing), creation(body("Editor description")))
	must(err)
	must(store.FenceDraftCreationRelease(ctx, created.Release))
}
