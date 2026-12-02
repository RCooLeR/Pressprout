package storage

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestEditorialAuthorityRequiresConcreteSession(t *testing.T) {
	store := &Store{}
	valid := EditorialAuthority{Kind: EditorialSession, SiteID: uuid.New(), ActorID: uuid.New(), SessionDigest: [32]byte{1}}
	for _, bad := range []EditorialAuthority{{}, {Kind: EditorialSession}, {Kind: 2, SiteID: valid.SiteID, ActorID: valid.ActorID, SessionDigest: valid.SessionDigest}, {Kind: EditorialSession, SiteID: valid.SiteID, ActorID: valid.ActorID}} {
		if _, err := store.ReadEditorialDraft(t.Context(), bad, uuid.New()); !errors.Is(err, ErrEditorialCredentials) {
			t.Fatal("read accepts absent/unknown credential", err)
		}
		if _, err := store.SaveEditorialDraft(t.Context(), bad, EditorialDraftChange{}); !errors.Is(err, ErrEditorialCredentials) {
			t.Fatal("save has implicit local fallback", err)
		}
	}
	if err := store.FenceEditorialDraftRelease(t.Context(), EditorialRelease{}); !errors.Is(err, ErrEditorialCredentials) {
		t.Fatal("zero release accepted", err)
	}
}

var editorialRetainedContent = uuid.MustParse("10000000-0000-4000-8000-000000000301")
var editorialSecondarySite = uuid.MustParse("10000000-0000-4000-8000-000000000302")
var editorialSecondaryType = uuid.MustParse("10000000-0000-4000-8000-000000000303")
var editorialSecondaryContent = uuid.MustParse("10000000-0000-4000-8000-000000000304")

var editorialRetainedDigest = sha256.Sum256([]byte("retained editorial session"))

func TestEditorialAuthorityContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	var clock atomic.Int64
	initial := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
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
	admin, err := store.CreateSiteUser(ctx, contractSite, "authority-admin", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	user := func(name string, grant UserGrant) uuid.UUID {
		t.Helper()
		id, err := store.CreateSiteUser(ctx, contractSite, name, "fixture-verifier", grant, false)
		must(err)
		return id
	}
	editor := user("authority-editor", UserGrant{Role: "editor", Locale: "en"})
	translator := user("authority-translator", UserGrant{Role: "translator", Locale: "en"})
	uk := user("authority-uk", UserGrant{Role: "translator", Locale: "uk"})
	scoped := user("authority-scoped", UserGrant{Role: "editor", ObjectID: uuid.New()})
	secret, visible := uuid.New(), uuid.New()
	definition := TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "authority", Key: "article", Label: "Article", Fields: []FieldDefinition{
		{ID: secret, Key: "secret", Kind: "text", EditRoles: FieldEditRoles(`["editor"]`), HideWhenRestricted: true},
		{ID: visible, Key: "summary", Kind: "text"},
	}}
	must(store.ProvisionType(ctx, definition))
	confidential, public := "retained private field", "visible field"
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, ContentID: editorialRetainedContent, OwnerID: editor, EditorID: editor, Locale: "en", Title: "Retained authority draft", Body: []byte(`[]`), Values: []FieldValue{
		{ID: uuid.New(), FieldID: secret, Kind: "text", State: "scalar", Text: &confidential}, {ID: uuid.New(), FieldID: visible, Kind: "text", State: "scalar", Text: &public, Ordinal: 1},
	}})
	must(err)
	session := func(actor uuid.UUID, label string) EditorialAuthority {
		t.Helper()
		digest := sha256.Sum256([]byte(label))
		must(store.CreateUserSession(ctx, contractSite, actor, 1, digest, initial.Add(time.Hour)))
		return EditorialAuthority{Kind: EditorialSession, SiteID: contractSite, ActorID: actor, SessionDigest: digest}
	}
	owner := session(editor, "editor initial")
	limited := session(translator, "translator")
	operator := session(admin, "retained editorial session")
	wrongLocale := session(uk, "uk")
	wrongObject := session(scoped, "scoped")
	for _, bad := range []EditorialAuthority{wrongLocale, wrongObject} {
		_, err := store.ReadEditorialDraft(ctx, bad, draft.ContentID)
		want(err, ErrNotFound)
	}
	bad := owner
	bad.SiteID = uuid.New()
	_, err = store.ReadEditorialDraft(ctx, bad, draft.ContentID)
	want(err, ErrEditorialCredentials)
	bad = owner
	bad.ActorID = admin
	_, err = store.ReadEditorialDraft(ctx, bad, draft.ContentID)
	want(err, ErrEditorialCredentials)
	full, err := store.ReadEditorialDraft(ctx, owner, draft.ContentID)
	must(err)
	if len(full.Snapshot.Values) != 2 || !full.CanEdit {
		t.Fatal("authorized projection changed")
	}
	masked, err := store.ReadEditorialDraft(ctx, limited, draft.ContentID)
	must(err)
	if len(masked.Snapshot.Values) != 1 || masked.Snapshot.Values[0].FieldID != visible {
		t.Fatal("hidden value escaped")
	}
	change := EditorialDraftChange{ContentID: draft.ContentID, ExpectedVersion: draft.Version, Title: "Changed", Body: []byte(`[]`), Values: masked.Snapshot.Values}
	saved, err := store.SaveEditorialDraft(ctx, limited, change)
	must(err)
	if saved.Status.Version != 2 || saved.Snapshot.Version != 2 || len(saved.Snapshot.Values) != 1 {
		t.Fatal("save receipt not projected")
	}
	original, err := store.GetRevision(ctx, draft.ContentID, contractType, 2)
	must(err)
	retainedSecret := false
	for _, value := range original.Values {
		if value.FieldID == secret && value.Text != nil && *value.Text == confidential {
			retainedSecret = true
		}
	}
	if len(original.Values) != 2 || !retainedSecret {
		t.Fatal("restricted field was not retained")
	}
	_, err = store.SaveEditorialDraft(ctx, limited, change)
	want(err, ErrConflict)
	must(store.FenceEditorialDraftRelease(ctx, saved.Release))
	want(store.FenceEditorialDraftRelease(ctx, full.Release), ErrConflict)
	// A subsequent save must not turn an earlier exact mutation receipt into the new draft.
	change.ExpectedVersion = 2
	change.Title = "Later"
	later, err := store.SaveEditorialDraft(ctx, owner, change)
	must(err)
	must(store.FenceEditorialDraftRelease(ctx, saved.Release))
	if saved.Status.Version != 2 || saved.Snapshot.Title != "Changed" {
		t.Fatal("receipt mutated")
	}
	// A schema change after preparation must invalidate the buffered projection.
	beforeSchema, err := store.ReadEditorialDraft(ctx, owner, draft.ContentID)
	must(err)
	definition.Fields[0].EditRoles = FieldEditRoles(`["publisher"]`)
	_, err = store.UpdateTypeSchema(ctx, definition, 1)
	must(err)
	want(store.FenceEditorialDraftRelease(ctx, beforeSchema.Release), ErrConflict)
	afterSchema, err := store.ReadEditorialDraft(ctx, owner, draft.ContentID)
	must(err)
	if len(afterSchema.Snapshot.Values) != 1 {
		t.Fatal("new field policy not live")
	}
	// Complete grant binding includes locale and object, even with the same role name.
	altered := afterSchema.Release
	altered.grant.Locale = "uk"
	want(store.FenceEditorialDraftRelease(ctx, altered), ErrEditorialCredentials)
	altered = afterSchema.Release
	altered.grant.Capabilities = 1
	want(store.FenceEditorialDraftRelease(ctx, altered), ErrEditorialCredentials)
	_, err = store.SetSiteRole(ctx, contractSite, "custom:author", "Author", []string{"content.read_draft", "content.edit"}, 0)
	must(err)
	custom := user("authority-custom", UserGrant{Role: "custom:author"})
	customSession := session(custom, "custom")
	customRead, err := store.ReadEditorialDraft(ctx, customSession, draft.ContentID)
	must(err)
	_, err = store.SetSiteRole(ctx, contractSite, "custom:author", "Author", []string{"content.read_draft"}, 1)
	must(err)
	want(store.FenceEditorialDraftRelease(ctx, customRead.Release), ErrEditorialCredentials)
	// Expiry after all waits but before commit rolls back the native revision.
	var expireOnce sync.Once
	store.provisionHook = func(point string) error {
		if point == "editorial:before-commit" {
			expireOnce.Do(func() { clock.Store(initial.Add(2 * time.Hour).Unix()) })
		}
		return nil
	}
	change.ExpectedVersion = later.Status.Version
	_, err = store.SaveEditorialDraft(ctx, owner, change)
	want(err, ErrEditorialCredentials)
	store.provisionHook = nil
	clock.Store(initial.Unix())
	status, err := store.ContentStatus(ctx, contractSite, draft.ContentID)
	must(err)
	if status.Version != later.Status.Version {
		t.Fatal("expired save committed")
	}
	// Revocation waits behind the issuing session's shared lock.
	competitor, err := Open(ctx, engine, dsn)
	must(err)
	defer competitor.Close()
	competitor.now = store.now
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
	go func() { _, err := store.ReadEditorialDraft(ctx, owner, draft.ContentID); readDone <- err }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	revoked := make(chan error, 1)
	go func() { revoked <- competitor.RevokeUserSession(ctx, contractSite, owner.SessionDigest) }()
	select {
	case err := <-revoked:
		t.Fatalf("revocation did not wait for shared session lock: %v", err)
	case <-time.After(40 * time.Millisecond):
	}
	close(release)
	must(<-readDone)
	must(<-revoked)
	store.provisionHook = nil
	_, err = store.ReadEditorialDraft(ctx, owner, draft.ContentID)
	want(err, ErrEditorialCredentials)
	// A queued read observes a revocation committed by the holder of its user lock.
	waiting := session(editor, "waiting")
	tx, err := competitor.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	must(err)
	var locked uuid.UUID
	must(tx.QueryRowContext(ctx, competitor.bind("SELECT user_id FROM site_users WHERE site_id=? AND user_id=? FOR UPDATE"), competitor.id(contractSite), competitor.id(editor)).Scan(&locked))
	blocked := make(chan error, 1)
	go func() { _, err := store.ReadEditorialDraft(ctx, waiting, draft.ContentID); blocked <- err }()
	select {
	case err := <-blocked:
		t.Fatalf("read bypassed user lock: %v", err)
	case <-time.After(40 * time.Millisecond):
	}
	_, err = tx.ExecContext(ctx, competitor.bind("DELETE FROM user_sessions WHERE site_id=? AND token_digest=?"), competitor.id(contractSite), waiting.SessionDigest[:])
	must(err)
	must(tx.Commit())
	want(<-blocked, ErrEditorialCredentials)
	// Two independent pools keep the existing one-winner CAS behavior.
	concurrent := session(editor, "concurrent")
	change.ExpectedVersion = later.Status.Version
	outcomes := make(chan error, 2)
	for _, db := range []*Store{store, competitor} {
		go func(s *Store) { _, err := s.SaveEditorialDraft(ctx, concurrent, change); outcomes <- err }(db)
	}
	wins, conflicts := 0, 0
	for range 2 {
		err := <-outcomes
		if err == nil {
			wins++
		} else if errors.Is(err, ErrConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if wins != 1 || conflicts != 1 {
		t.Fatalf("wins=%d conflicts=%d", wins, conflicts)
	}
	// Reciprocal reference edits reuse the native global item order while a
	// schema activation competes for the type lock. None needs a source upgrade.
	refField, refType := uuid.New(), uuid.New()
	refDef := TypeDefinition{SiteID: contractSite, TypeID: refType, Namespace: "authority", Key: "links", Label: "Links", Fields: []FieldDefinition{{ID: refField, Key: "related", Kind: "reference", ReferenceEditor: "article"}}}
	must(store.ProvisionType(ctx, refDef))
	makeReferenceDraft := func() Snapshot {
		t.Helper()
		snap, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: refType, OwnerID: admin, EditorID: admin, Locale: "en", Title: "Reference", Body: []byte(`[]`)})
		must(err)
		return snap
	}
	left, right := makeReferenceDraft(), makeReferenceDraft()
	start := make(chan struct{})
	referenceDone := make(chan error, 3)
	for _, pair := range [][2]Snapshot{{left, right}, {right, left}} {
		go func(pair [2]Snapshot) {
			<-start
			_, err := store.SaveEditorialDraft(ctx, operator, EditorialDraftChange{ContentID: pair[0].ContentID, ExpectedVersion: 1, Title: "Linked", Body: []byte(`[]`), Values: []FieldValue{{ID: uuid.New(), FieldID: refField, Kind: "reference", State: "scalar", Reference: &pair[1].ContentID}}})
			referenceDone <- err
		}(pair)
	}
	go func() {
		<-start
		changed := refDef
		changed.Fields = append([]FieldDefinition(nil), refDef.Fields...)
		changed.Fields[0].Instructions = "Concurrent policy activation"
		_, err := competitor.UpdateTypeSchema(ctx, changed, 1)
		referenceDone <- err
	}()
	close(start)
	for range 3 {
		must(<-referenceDone)
	}
	// A same-name built-in role with a changed locale revokes the old session.
	beforeScope, err := store.ReadEditorialDraft(ctx, concurrent, draft.ContentID)
	must(err)
	must(store.ChangeSiteUserGrant(ctx, contractSite, "authority-editor", UserGrant{Role: "editor", Locale: "uk"}))
	want(store.FenceEditorialDraftRelease(ctx, beforeScope.Release), ErrEditorialCredentials)
	freshScoped := concurrent
	freshScoped.SessionDigest = sha256.Sum256([]byte("new scoped session"))
	must(store.CreateUserSession(ctx, contractSite, editor, 2, freshScoped.SessionDigest, initial.Add(time.Hour)))
	_, err = store.ReadEditorialDraft(ctx, freshScoped, draft.ContentID)
	want(err, ErrNotFound)
	// The retained operator session is used to verify the native restored copy.
	retained, err := store.ReadEditorialDraft(ctx, operator, draft.ContentID)
	must(err)
	must(store.FenceEditorialDraftRelease(ctx, retained.Release))
	if operator.SessionDigest != editorialRetainedDigest {
		t.Fatal("retained fixture identity changed")
	}
	// Explicitly served manual sites may coexist in one database. The native
	// dump must retain both independently scoped sites, not only its guard owner.
	secondaryActor, err := store.CreateSiteUser(ctx, editorialSecondarySite, "secondary-authority-admin", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: editorialSecondarySite, TypeID: editorialSecondaryType, Namespace: "authority", Key: "article", Label: "Secondary article"}))
	_, err = store.CreateDraft(ctx, CreateDraftInput{SiteID: editorialSecondarySite, TypeID: editorialSecondaryType, ContentID: editorialSecondaryContent, OwnerID: secondaryActor, EditorID: secondaryActor, Locale: "uk", Title: "Secondary retained article", Body: []byte(`[]`)})
	must(err)
	secondaryDigest := sha256.Sum256([]byte("secondary copied session"))
	must(store.CreateUserSession(ctx, editorialSecondarySite, secondaryActor, 1, secondaryDigest, initial.Add(time.Hour)))
	secondaryAuthority := EditorialAuthority{Kind: EditorialSession, SiteID: editorialSecondarySite, ActorID: secondaryActor, SessionDigest: secondaryDigest}
	secondary, err := store.ReadEditorialDraft(ctx, secondaryAuthority, editorialSecondaryContent)
	must(err)
	must(store.FenceEditorialDraftRelease(ctx, secondary.Release))
	_, err = store.ReadEditorialDraft(ctx, operator, editorialSecondaryContent)
	want(err, ErrNotFound)
	bad = operator
	bad.ExpectedEpoch = uuid.New()
	_, err = store.ReadEditorialDraft(ctx, bad, draft.ContentID)
	want(err, ErrRestoreMaintenance)
}

func TestEditorialAuthorityRestored(t *testing.T) {
	ctx, store, _, _ := contractStore(t, true)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var actor uuid.UUID
	must(store.db.QueryRowContext(ctx, store.bind("SELECT user_id FROM site_users WHERE site_id=? AND username=?"), store.id(contractSite), "authority-admin").Scan(&actor))
	old := EditorialAuthority{Kind: EditorialSession, SiteID: contractSite, ActorID: actor, SessionDigest: editorialRetainedDigest}
	// Raw native dump/restore retained the immutable draft; then apply the same
	// guarded credential scrub that the native bundle restore command uses.
	epoch := uuid.New()
	_, err := store.db.ExecContext(ctx, store.bind("INSERT INTO "+store.restoreTable()+" (singleton,site_id,cache_epoch,runtime_digest,phase) VALUES(1,?,?,?,'restoring')"), contractSite.String(), epoch.String(), strings.Repeat("0", 64))
	must(err)
	_, err = store.ReadEditorialDraft(ctx, old, editorialRetainedContent)
	if !errors.Is(err, ErrRestoreMaintenance) {
		t.Fatal("restore maintenance did not exclude read", err)
	}
	must(store.ClearRestoredAccountAccess(ctx))
	must(store.changeRestorePhase(ctx, contractSite, "restoring", "verified"))
	_, err = store.FinishRestore(ctx, contractSite, [32]byte{}, func() error { return nil })
	must(err)
	old.ExpectedEpoch = epoch
	_, err = store.ReadEditorialDraft(ctx, old, editorialRetainedContent)
	if !errors.Is(err, ErrEditorialCredentials) {
		t.Fatal("copied session survived native restore scrub", err)
	}
	fresh := old
	fresh.SessionDigest = sha256.Sum256([]byte("restored editorial session"))
	must(store.CreateUserSession(ctx, contractSite, actor, 1, fresh.SessionDigest, time.Now().Add(time.Hour)))
	read, err := store.ReadEditorialDraft(ctx, fresh, editorialRetainedContent)
	must(err)
	must(store.FenceEditorialDraftRelease(ctx, read.Release))
	if read.Status.Version < 4 || read.Snapshot.Title != "Later" {
		t.Fatal("native restored revision changed", read.Status.Version, read.Snapshot.Title)
	}
	// The restored installation guard belongs to contractSite, while the
	// independently provisioned secondary remains served under its explicit IDs.
	var secondaryActor uuid.UUID
	must(store.db.QueryRowContext(ctx, store.bind("SELECT user_id FROM site_users WHERE site_id=? AND username=?"), store.id(editorialSecondarySite), "secondary-authority-admin").Scan(&secondaryActor))
	secondary := EditorialAuthority{Kind: EditorialSession, SiteID: editorialSecondarySite, ActorID: secondaryActor, SessionDigest: sha256.Sum256([]byte("secondary restored session")), ExpectedEpoch: epoch}
	must(store.CreateUserSession(ctx, editorialSecondarySite, secondaryActor, 1, secondary.SessionDigest, time.Now().Add(time.Hour)))
	secondaryRead, err := store.ReadEditorialDraft(ctx, secondary, editorialSecondaryContent)
	must(err)
	must(store.FenceEditorialDraftRelease(ctx, secondaryRead.Release))
	secondarySaved, err := store.SaveEditorialDraft(ctx, secondary, EditorialDraftChange{ContentID: editorialSecondaryContent, ExpectedVersion: secondaryRead.Status.Version, Title: "Secondary saved after restore", Body: []byte(`[]`)})
	must(err)
	must(store.FenceEditorialDraftRelease(ctx, secondarySaved.Release))
	if secondarySaved.Status.Version != 2 || secondarySaved.Status.Locale != "uk" {
		t.Fatal("secondary restored save changed identity/version")
	}
	_, err = store.ReadEditorialDraft(ctx, fresh, editorialSecondaryContent)
	if !errors.Is(err, ErrNotFound) {
		t.Fatal("primary authority crossed into secondary site", err)
	}
	crossed := secondary
	crossed.SiteID = contractSite
	_, err = store.ReadEditorialDraft(ctx, crossed, editorialSecondaryContent)
	if !errors.Is(err, ErrEditorialCredentials) {
		t.Fatal("secondary session accepted in primary scope", err)
	}
	crossed = secondary
	crossed.ExpectedEpoch = uuid.Nil
	_, err = store.SaveEditorialDraft(ctx, crossed, EditorialDraftChange{ContentID: editorialSecondaryContent, ExpectedVersion: 2, Title: "Wrong epoch", Body: []byte(`[]`)})
	if !errors.Is(err, ErrRestoreMaintenance) {
		t.Fatal("secondary skipped global epoch fence", err)
	}
	fresh.ExpectedEpoch = uuid.Nil
	_, err = store.ReadEditorialDraft(ctx, fresh, editorialRetainedContent)
	if !errors.Is(err, ErrRestoreMaintenance) {
		t.Fatal("old runtime epoch accepted", err)
	}
}
