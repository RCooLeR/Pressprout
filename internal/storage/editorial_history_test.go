package storage

import (
	"crypto/sha256"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestEditorialHistoryContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	var clock atomic.Int64
	clock.Store(sharedMCPClock.Unix())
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
	user := func(name string, grant UserGrant, bootstrap bool) EditorialAuthority {
		t.Helper()
		id, err := store.CreateSiteUser(ctx, contractSite, name, "fixture-verifier", grant, bootstrap)
		must(err)
		digest := sha256.Sum256([]byte(name))
		must(store.CreateUserSession(ctx, contractSite, id, 1, digest, sharedMCPClock.Add(time.Hour)))
		return EditorialAuthority{Kind: EditorialSession, SiteID: contractSite, ActorID: id, SessionDigest: digest}
	}
	admin := user("history-admin", UserGrant{Role: "admin"}, true)
	reader := user("history-reader", UserGrant{Role: "publisher", Locale: "en"}, false)
	hidden, visible := uuid.New(), uuid.New()
	definition := TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "history", Key: "article", Label: "Article", Fields: []FieldDefinition{
		{ID: hidden, Key: "hidden", Kind: "text", EditRoles: FieldEditRoles(`["editor"]`), HideWhenRestricted: true},
		{ID: visible, Key: "summary", Kind: "text"},
	}}
	must(store.ProvisionType(ctx, definition))
	confidential, plain := "restricted historical text", "visible historical text"
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: admin.ActorID, EditorID: admin.ActorID, Locale: "en", Title: "Original", Body: []byte("[]"), Values: []FieldValue{
		{ID: uuid.New(), FieldID: hidden, Kind: "text", State: "scalar", Text: &confidential},
		{ID: uuid.New(), FieldID: visible, Kind: "text", State: "scalar", Text: &plain, Ordinal: 1},
	}})
	must(err)
	second, err := store.SaveEditorialDraft(ctx, admin, EditorialDraftChange{ContentID: draft.ContentID, ExpectedVersion: 1, Title: "Second", Body: draft.Body, Values: draft.Values})
	must(err)
	for _, bounds := range []struct {
		before int64
		limit  int
	}{{-1, 20}, {0, 0}, {0, 101}} {
		_, err := store.ReadEditorialRevisions(ctx, reader, draft.ContentID, bounds.before, bounds.limit)
		want(err, ErrInvalid)
	}
	_, err = store.ReadEditorialRevision(ctx, reader, draft.ContentID, 0)
	want(err, ErrInvalid)
	_, err = store.ReadEditorialRevision(ctx, reader, uuid.New(), 1)
	want(err, ErrNotFound)
	page, err := store.ReadEditorialRevisions(ctx, reader, draft.ContentID, 0, 1)
	must(err)
	if len(page.Items) != 1 || page.Items[0].Revision != 2 || page.Next != 2 {
		t.Fatal("history cursor changed")
	}
	must(store.FenceEditorialDraftRelease(ctx, page.Release))
	older, err := store.ReadEditorialRevisions(ctx, reader, draft.ContentID, page.Next, 1)
	must(err)
	if len(older.Items) != 1 || older.Items[0].Revision != 1 || older.Next != 0 {
		t.Fatal("history pagination skipped retained revision")
	}
	read, err := store.ReadEditorialRevision(ctx, reader, draft.ContentID, 1)
	must(err)
	if !read.Found || read.Snapshot.Title != "Original" || len(read.Snapshot.Values) != 1 || read.Snapshot.Values[0].FieldID != visible {
		t.Fatal("historical field projection changed")
	}
	must(store.FenceEditorialDraftRelease(ctx, read.Release))
	absent, err := store.ReadEditorialRevision(ctx, reader, draft.ContentID, 999)
	must(err)
	if absent.Found || absent.Snapshot.ContentID != uuid.Nil {
		t.Fatal("missing revision returned data")
	}
	must(store.FenceEditorialDraftRelease(ctx, absent.Release))
	for _, authority := range []EditorialAuthority{{}, {Kind: EditorialSession, SiteID: contractSite, ActorID: reader.ActorID}, {Kind: EditorialSession, SiteID: uuid.New(), ActorID: reader.ActorID, SessionDigest: reader.SessionDigest}} {
		result, err := store.ReadEditorialRevision(ctx, authority, draft.ContentID, 1)
		if err == nil || result.Found || result.Release.store != nil {
			t.Fatal("invalid authority exposed history")
		}
	}
	otherLocale := user("history-uk", UserGrant{Role: "publisher", Locale: "uk"}, false)
	_, err = store.ReadEditorialRevisions(ctx, otherLocale, draft.ContentID, 0, 20)
	want(err, ErrNotFound)
	otherObject := user("history-object", UserGrant{Role: "publisher", ObjectID: uuid.New()}, false)
	_, err = store.ReadEditorialRevision(ctx, otherObject, draft.ContentID, 1)
	want(err, ErrNotFound)
	policy := PersonalKeyPolicy{Operations: []string{PersonalKeyHistory}, Scope: PersonalKeyScope{Locale: "en", TypeID: &contractType, ContentID: &draft.ContentID}, ExpiresAt: sharedMCPClock.Add(time.Hour)}
	issue := func(p PersonalKeyPolicy) (IssuedPersonalKey, EditorialAuthority) {
		t.Helper()
		issued, err := store.CreatePersonalKey(ctx, reader, "history fixture", p)
		must(err)
		_, digest, err := ParsePersonalKeyCredential(issued.Credential)
		must(err)
		return issued, EditorialAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: reader.ActorID, KeyID: issued.Key.ID, KeyDigest: digest, KeyVersion: issued.Key.Version, Operation: PersonalKeyHistory}
	}
	issued, key := issue(policy)
	keyRead, err := store.ReadEditorialRevision(ctx, key, draft.ContentID, 1)
	must(err)
	must(store.FenceEditorialDraftRelease(ctx, keyRead.Release))
	_, err = store.ReadEditorialDraft(ctx, key, draft.ContentID)
	want(err, ErrEditorialCredentials)
	_, err = store.SaveEditorialDraft(ctx, key, EditorialDraftChange{ContentID: draft.ContentID, ExpectedVersion: 2, Body: []byte("[]")})
	want(err, ErrEditorialCredentials)
	oldPolicy := policy
	oldPolicy.Operations = []string{PersonalKeyArticle}
	_, oldKey := issue(oldPolicy)
	_, err = store.ReadEditorialRevisions(ctx, oldKey, draft.ContentID, 0, 20)
	want(err, ErrEditorialCredentials)
	wrongPolicy := policy
	wrong := uuid.New()
	wrongPolicy.Scope.TypeID = &wrong
	// A nonexistent explicit type is refused at issue, never silently relaxed.
	_, err = store.CreatePersonalKey(ctx, reader, "wrong type", wrongPolicy)
	if err == nil {
		t.Fatal("invalid type scope issued")
	}
	config, err := store.ConfigureRemoteMCP(ctx, contractSite, 0, true, sha256.Sum256([]byte("history configuration")))
	must(err)
	legacy := issueSharedMCPFixture(t, ctx, store, reader, draft.ContentID, config, EditorialMCPScope{ShareFullRead: true}, [32]byte{})
	_, err = store.ReadEditorialRevisions(ctx, sharedMCPNativeAuthority(t, store, legacy, PersonalKeyHistory), draft.ContentID, 0, 20)
	want(err, ErrEditorialCredentials)
	scope := EditorialMCPScope{ShareFullRead: true, ShareHistory: true}
	native := issueSharedMCPFixture(t, ctx, store, reader, draft.ContentID, config, scope, [32]byte{})
	oauth := sharedMCPNativeAuthority(t, store, native, PersonalKeyHistory)
	nativeRead, err := store.ReadEditorialRevision(ctx, oauth, draft.ContentID, 1)
	must(err)
	if len(nativeRead.Snapshot.Values) != 1 {
		t.Fatal("OAuth projection bypassed today's field policy")
	}
	must(store.FenceEditorialDraftRelease(ctx, nativeRead.Release))
	// Same historical revision, changed active policy: old buffered projections
	// cannot release, and the new read uses the newly permitted field set.
	definition.Fields[0].EditRoles = FieldEditRoles(`["publisher"]`)
	_, err = store.UpdateTypeSchema(ctx, definition, 1)
	must(err)
	want(store.FenceEditorialDraftRelease(ctx, read.Release), ErrConflict)
	afterSchema, err := store.ReadEditorialRevision(ctx, reader, draft.ContentID, 1)
	must(err)
	if len(afterSchema.Snapshot.Values) != 2 {
		t.Fatal("historical read used only retained field policy")
	}
	// Private article edits invalidate existing OAuth selected-version bindings.
	writer := issueSharedMCPFixture(t, ctx, store, admin, draft.ContentID, config, EditorialMCPScope{ShareFullRead: true, ShareSave: true, ShareHistory: true}, [32]byte{})
	writerSave := sharedMCPNativeAuthority(t, store, writer, PersonalKeySave)
	saved, err := store.SaveEditorialDraft(ctx, writerSave, EditorialDraftChange{ContentID: draft.ContentID, ExpectedVersion: second.Status.Version, Title: "OAuth history save", Body: []byte("[]"), Values: second.Snapshot.Values})
	must(err)
	ownHistory, err := store.ReadEditorialRevisions(ctx, sharedMCPNativeAuthority(t, store, writer, PersonalKeyHistory), draft.ContentID, 0, 20)
	must(err)
	if ownHistory.Items[0].Revision != saved.Snapshot.Revision {
		t.Fatal("native history grant did not advance itself")
	}
	want(store.FenceEditorialDraftRelease(ctx, absent.Release), ErrConflict)
	want(store.FenceEditorialDraftRelease(ctx, afterSchema.Release), ErrConflict)
	_, err = store.ReadEditorialRevision(ctx, oauth, draft.ContentID, 1)
	want(err, ErrEditorialCredentials)
	// Rotation and reduction revoke the complete prepared authority.
	rotated, err := store.RotatePersonalKey(ctx, reader, issued.Key.ID, 1)
	must(err)
	want(store.FenceEditorialDraftRelease(ctx, keyRead.Release), ErrEditorialCredentials)
	_, digest, err := ParsePersonalKeyCredential(rotated.Credential)
	must(err)
	key.KeyDigest = digest
	key.KeyVersion = rotated.Key.Version
	keyRead, err = store.ReadEditorialRevision(ctx, key, draft.ContentID, 1)
	must(err)
	reducedPolicy := policy
	reducedPolicy.ExpiresAt = sharedMCPClock.Add(30 * time.Minute)
	reduced, err := store.ReducePersonalKey(ctx, reader, issued.Key.ID, 2, reducedPolicy)
	must(err)
	want(store.FenceEditorialDraftRelease(ctx, keyRead.Release), ErrEditorialCredentials)
	key.KeyVersion = reduced.Key.Version
	keyRead, err = store.ReadEditorialRevision(ctx, key, draft.ContentID, 1)
	must(err)
	// Expiry while waiting for the request-audit mutex must fail closed.
	peer, err := Open(ctx, engine, dsn)
	must(err)
	defer peer.Close()
	peer.now = store.now
	held, err := peer.db.BeginTx(ctx, nil)
	must(err)
	var site uuid.UUID
	must(held.QueryRowContext(ctx, store.bind("SELECT site_id FROM site_api_key_admission WHERE site_id=? AND kind='request' FOR UPDATE"), store.id(contractSite)).Scan(&site))
	done := make(chan error, 1)
	go func() { done <- store.FenceEditorialDraftRelease(ctx, keyRead.Release) }()
	select {
	case err := <-done:
		t.Fatalf("release crossed audit mutex: %v", err)
	case <-time.After(75 * time.Millisecond):
	}
	clock.Store(sharedMCPClock.Add(31 * time.Minute).Unix())
	must(held.Commit())
	want(<-done, ErrEditorialCredentials)
	clock.Store(sharedMCPClock.Unix())
	// A native history read holds the same actor/session fence as saved reads.
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	store.provisionHook = func(point string) error {
		if point == "editorial:authority-locked" {
			once.Do(func() {
				close(entered)
				select {
				case <-release:
				case <-ctx.Done():
				}
			})
		}
		return nil
	}
	readDone := make(chan error, 1)
	go func() { _, err := store.ReadEditorialRevisions(ctx, reader, draft.ContentID, 0, 20); readDone <- err }()
	<-entered
	revoke := make(chan error, 1)
	go func() { revoke <- peer.RevokeUserSession(ctx, contractSite, reader.SessionDigest) }()
	select {
	case err := <-revoke:
		t.Fatalf("revocation crossed history lock: %v", err)
	case <-time.After(75 * time.Millisecond):
	}
	close(release)
	must(<-readDone)
	must(<-revoke)
	store.provisionHook = nil
	want(store.FenceEditorialDraftRelease(ctx, afterSchema.Release), ErrEditorialCredentials)
	// Independent keys survive ordinary logout, but not explicit key revocation.
	freshKeyRead, err := store.ReadEditorialRevision(ctx, key, draft.ContentID, 1)
	must(err)
	must(store.FenceEditorialDraftRelease(ctx, freshKeyRead.Release))
	_, err = store.RevokeManagedPersonalKey(ctx, admin, reader.ActorID, key.KeyID, key.KeyVersion)
	must(err)
	want(store.FenceEditorialDraftRelease(ctx, freshKeyRead.Release), ErrEditorialCredentials)
	// A different actor's live grant change invalidates its independent key,
	// and a trashed article has no retained-history read surface.
	owner := user("history-live-owner", UserGrant{Role: "publisher"}, false)
	ownerKey, err := store.CreatePersonalKey(ctx, owner, "live owner history", policy)
	must(err)
	_, ownerDigest, err := ParsePersonalKeyCredential(ownerKey.Credential)
	must(err)
	ownerAuthority := EditorialAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: owner.ActorID, KeyID: ownerKey.Key.ID, KeyDigest: ownerDigest, KeyVersion: ownerKey.Key.Version, Operation: PersonalKeyHistory}
	ownerRead, err := store.ReadEditorialRevision(ctx, ownerAuthority, draft.ContentID, 1)
	must(err)
	_, err = store.SetManagedSiteUserGrant(ctx, contractSite, admin.ActorID, owner.ActorID, 1, UserGrant{Role: "publisher", Locale: "uk"})
	must(err)
	want(store.FenceEditorialDraftRelease(ctx, ownerRead.Release), ErrEditorialCredentials)
	_, err = store.ReadEditorialRevision(ctx, ownerAuthority, draft.ContentID, 1)
	want(err, ErrEditorialCredentials)
	_, err = store.Trash(ctx, PublicationChange{SiteID: contractSite, ContentID: draft.ContentID, ExpectedVersion: saved.Status.Version, ActorID: admin.ActorID})
	must(err)
	_, err = store.ReadEditorialRevisions(ctx, admin, draft.ContentID, 0, 20)
	want(err, ErrNotFound)
	must(store.VerifyPersonalKeys(ctx))
	must(store.VerifyRemoteMCPState(ctx))
	checkGuardedDowngrade(t, store, "000295_remote_mcp_history", "verified pre-update backup")
	checkGuardedDowngrade(t, store, "000294_personal_key_history_events", "verified pre-update backup")
	checkGuardedDowngrade(t, store, "000293_personal_key_history_operations", "verified pre-update backup")
}
