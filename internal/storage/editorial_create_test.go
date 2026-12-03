package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestDraftCreationAuthorityContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	initial := time.Now().UTC().Truncate(time.Second)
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
	admin, err := store.CreateSiteUser(ctx, contractSite, "create-admin", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	editor, err := store.CreateSiteUser(ctx, contractSite, "create-translator", "fixture-verifier", UserGrant{Role: "translator", Locale: "en"}, false)
	must(err)
	scoped, err := store.CreateSiteUser(ctx, contractSite, "create-scoped", "fixture-verifier", UserGrant{Role: "editor", ObjectID: uuid.New()}, false)
	must(err)
	epoch, err := store.RuntimeEpoch(ctx)
	must(err)
	session := func(actor uuid.UUID) EditorialAuthority {
		t.Helper()
		digest := sha256.Sum256([]byte(uuid.NewString()))
		must(store.CreateUserSession(ctx, contractSite, actor, 1, digest, initial.Add(time.Hour)))
		return EditorialAuthority{Kind: EditorialSession, SiteID: contractSite, ActorID: actor, SessionDigest: digest, ExpectedEpoch: epoch}
	}
	operator, writer, objectOwner := session(admin), session(editor), session(scoped)
	hidden, visible, reference := uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "drafts", Key: "article", Label: "Drafts", Fields: []FieldDefinition{
		{ID: hidden, Key: "hidden", Kind: "text", EditRoles: `["editor"]`, HideWhenRestricted: true},
		{ID: visible, Key: "summary", Kind: "text"}, {ID: reference, Key: "article", Kind: "reference", ReferenceEditor: "article"},
	}}))
	otherType := uuid.New()
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: otherType, Namespace: "other", Key: "article", Label: "Other"}))
	text := "visible text"
	input := EditorialDraftCreation{TypeID: contractType, Locale: "en", EditorialDraftChange: EditorialDraftChange{Title: "New draft", Body: []byte(`[]`), Values: []FieldValue{{ID: uuid.New(), FieldID: visible, Kind: "text", State: "scalar", Text: &text}}}}
	result, err := store.CreateEditorialDraft(ctx, OperationAuthority(writer), input)
	must(err)
	must(store.FenceDraftCreationRelease(ctx, result.Release))
	if result.Status.Version != 1 || result.Status.DraftRevision != 1 || result.Status.PublishedRevision != nil || result.Status.Path != nil || len(result.Snapshot.Values) != 1 || result.Snapshot.EditorID != editor {
		t.Fatal("creation receipt changed native identity/projection")
	}
	if _, err = store.CreateEditorialDraft(ctx, OperationAuthority(objectOwner), input); err == nil {
		t.Fatal("object-scoped owner created a new identity")
	}
	policy := PersonalKeyPolicy{Operations: []string{"createDraft"}, Scope: PersonalKeyScope{Locale: "en", TypeID: &contractType}, ExpiresAt: initial.Add(30 * time.Minute)}
	issued, err := store.CreatePersonalKey(ctx, writer, "Create only", policy)
	must(err)
	_, digest, err := ParsePersonalKeyCredential(issued.Credential)
	must(err)
	key := OperationAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: editor, ExpectedEpoch: epoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: digest, Operation: "createDraft"}
	created, err := store.CreateEditorialDraft(ctx, key, input)
	must(err)
	must(store.FenceDraftCreationRelease(ctx, created.Release))
	if created.Status.ContentID == result.Status.ContentID {
		t.Fatal("create replay silently reused identity")
	}
	for _, change := range []EditorialDraftCreation{
		{TypeID: otherType, Locale: "en", EditorialDraftChange: input.EditorialDraftChange},
		{TypeID: contractType, Locale: "uk", EditorialDraftChange: input.EditorialDraftChange},
	} {
		_, err = store.CreateEditorialDraft(ctx, key, change)
		want(err, ErrForbidden)
	}
	bad := input
	bad.Values = []FieldValue{{ID: uuid.New(), FieldID: hidden, Kind: "text", State: "scalar", Text: &text}}
	_, err = store.CreateEditorialDraft(ctx, key, bad)
	want(err, ErrForbidden)
	for _, targetType := range []uuid.UUID{contractType, otherType} {
		target, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: targetType, OwnerID: admin, EditorID: admin, Locale: "en", Body: []byte(`[]`)})
		must(err)
		linked := input
		linked.Values = []FieldValue{{ID: uuid.New(), FieldID: reference, Kind: "reference", State: "scalar", Reference: &target.ContentID}}
		_, err = store.CreateEditorialDraft(ctx, key, linked)
		if targetType == contractType {
			must(err)
		} else {
			want(err, ErrArticleReferenceUnavailable)
		}
	}
	media, err := store.RegisterPrivateFileVersion(ctx, contractSite, PrivateFileVersion{Checksum: strings.Repeat("a", 64), Size: 1, ContentType: "image/png", Name: "private.png"})
	must(err)
	cover := input
	cover.FeaturedImageVersionID = &media.ID
	_, err = store.CreateEditorialDraft(ctx, key, cover)
	want(err, ErrMediaReferenceUnavailable)
	_, err = store.CreateEditorialDraft(ctx, OperationAuthority(operator), cover)
	must(err)
	content := created.Status.ContentID
	scopedPolicy := policy
	scopedPolicy.Scope.ContentID = &content
	_, err = store.CreatePersonalKey(ctx, writer, "Cannot scope create to old item", scopedPolicy)
	want(err, ErrInvalid)
	wrongEpoch := key
	wrongEpoch.ExpectedEpoch = uuid.New()
	_, err = store.CreateEditorialDraft(ctx, wrongEpoch, input)
	want(err, ErrEditorialCredentials)
	wrongSession := OperationAuthority(writer)
	wrongSession.ExpectedEpoch = uuid.New()
	_, err = store.CreateEditorialDraft(ctx, wrongSession, input)
	want(err, ErrRestoreMaintenance)
	// Expiry while native work holds credential locks must roll back all new rows.
	count := func() int {
		t.Helper()
		var n int
		must(store.db.QueryRowContext(ctx, store.bind("SELECT COUNT(*) FROM content_items WHERE site_id=?"), store.id(contractSite)).Scan(&n))
		return n
	}
	before := count()
	store.provisionHook = func(point string) error {
		if point == "draft-creation:before-commit" {
			clock.Store(policy.ExpiresAt.Unix())
		}
		return nil
	}
	_, err = store.CreateEditorialDraft(ctx, key, input)
	store.provisionHook = nil
	want(err, ErrEditorialCredentials)
	if count() != before {
		t.Fatal("expired create committed an identity")
	}
	clock.Store(initial.Unix())
	_, err = store.RevokePersonalKey(ctx, writer, issued.Key.ID, 1)
	must(err)
	want(store.FenceDraftCreationRelease(ctx, created.Release), ErrEditorialCredentials)
	// Changed actual identity state must block the receipt, without rolling back creation.
	_, err = store.db.ExecContext(ctx, store.bind("UPDATE content_items SET trashed=TRUE WHERE content_id=?"), store.id(result.Status.ContentID))
	must(err)
	want(store.FenceDraftCreationRelease(ctx, result.Release), ErrNotFound)
	// Custom edit capabilities preserve the same native create and live-role rules.
	_, err = store.SetSiteRole(ctx, contractSite, "custom:draft-writer", "Draft writer", []string{"content.read_draft", "content.edit"}, 0)
	must(err)
	customActor, err := store.CreateSiteUser(ctx, contractSite, "custom-draft-writer", "fixture-verifier", UserGrant{Role: "custom:draft-writer", Locale: "en"}, false)
	must(err)
	custom := session(customActor)
	customCreated, err := store.CreateEditorialDraft(ctx, OperationAuthority(custom), input)
	must(err)
	_, err = store.SetSiteRole(ctx, contractSite, "custom:draft-writer", "Draft reader", []string{"content.read_draft"}, 1)
	must(err)
	if err = store.FenceDraftCreationRelease(ctx, customCreated.Release); err == nil {
		t.Fatal("changed custom capabilities released old projection")
	}
	// A new active field policy invalidates a receipt prepared under the old one.
	beforeSchema, err := store.CreateEditorialDraft(ctx, OperationAuthority(writer), input)
	must(err)
	status, err := store.TypeSchemaStatus(ctx, contractSite, contractType)
	must(err)
	changed := status.Definition
	changed.Fields[1].EditRoles = `["editor"]`
	changed.Fields[1].HideWhenRestricted = true
	_, err = store.UpdateTypeSchema(ctx, changed, status.Version)
	must(err)
	want(store.FenceDraftCreationRelease(ctx, beforeSchema.Release), ErrConflict)
	_, err = store.CreateEditorialDraft(ctx, OperationAuthority(writer), input)
	want(err, ErrForbidden)

}

// A driver-level uncertain COMMIT is not a serialization rollback and cannot
// automatically replay non-idempotent creation in runWrite.
var createUnknownCommit = errors.New("commit acknowledgement lost")

type createCommitDriver struct{}
type createCommitConn struct{}
type createCommitTx struct{}

func (createCommitDriver) Open(string) (driver.Conn, error)  { return createCommitConn{}, nil }
func (createCommitConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (createCommitConn) Close() error                        { return nil }
func (createCommitConn) Begin() (driver.Tx, error)           { return createCommitTx{}, nil }
func (createCommitConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return createCommitTx{}, nil
}
func (createCommitTx) Commit() error   { return createUnknownCommit }
func (createCommitTx) Rollback() error { return nil }
func TestDraftCreationUnknownCommitDoesNotReplay(t *testing.T) {
	name := "create-unknown-" + uuid.NewString()
	sql.Register(name, createCommitDriver{})
	db, err := sql.Open(name, "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := &Store{db: db}
	applied := 0
	err = store.runWriteWithoutCommitRetry(t.Context(), func(*sql.Tx) error { applied++; return nil })
	if !errors.Is(err, ErrWriteOutcomeUnknown) || applied != 1 {
		t.Fatalf("uncertain create replayed: calls=%d err=%v", applied, err)
	}
}
