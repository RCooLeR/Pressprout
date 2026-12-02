package storage

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

var personalKeyRetainedContent = uuid.MustParse("20000000-0000-4000-8000-000000000301")
var personalKeySecondarySite = uuid.MustParse("20000000-0000-4000-8000-000000000302")
var personalKeySecondaryContent = uuid.MustParse("20000000-0000-4000-8000-000000000303")
var personalKeyClock = time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)

func TestPersonalKeyContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	var clock atomic.Int64
	clock.Store(personalKeyClock.Unix())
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
			t.Fatalf("got %v, want %v", err, expected)
		}
	}
	user := func(site uuid.UUID, name, role string, bootstrap bool) (uuid.UUID, EditorialAuthority) {
		t.Helper()
		id, err := store.CreateSiteUser(ctx, site, name, "fixture-verifier", UserGrant{Role: role}, bootstrap)
		must(err)
		digest := sha256.Sum256([]byte("key session " + name))
		must(store.CreateUserSession(ctx, site, id, 1, digest, personalKeyClock.Add(24*time.Hour)))
		return id, EditorialAuthority{Kind: EditorialSession, SiteID: site, ActorID: id, SessionDigest: digest}
	}
	admin, manager := user(contractSite, "key-admin", "admin", true)
	editor, owner := user(contractSite, "key-editor", "translator", false)
	_, other := user(contractSite, "key-other", "editor", false)
	hidden, articleField, imageField := uuid.New(), uuid.New(), uuid.New()
	roles, err := json.Marshal([]string{"editor"})
	must(err)
	definition := TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "keys", Key: "article", Label: "Article", Fields: []FieldDefinition{
		{ID: hidden, Key: "hidden", Kind: "text", EditRoles: FieldEditRoles(roles), HideWhenRestricted: true},
		{ID: articleField, Key: "related", Kind: "reference", ReferenceEditor: "article"},
		{ID: imageField, Key: "image", Kind: "reference", ReferenceEditor: "image"},
	}}
	must(store.ProvisionType(ctx, definition))
	foreignType := uuid.New()
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: foreignType, Namespace: "keys", Key: "foreign", Label: "Foreign"}))
	foreign, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: foreignType, OwnerID: admin, EditorID: admin, Locale: "en", Title: "Retained foreign type", Body: []byte("[]")})
	must(err)
	anotherForeign, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: foreignType, OwnerID: admin, EditorID: admin, Locale: "en", Title: "New foreign type", Body: []byte("[]")})
	must(err)
	image, err := store.RegisterPrivateFileVersion(ctx, contractSite, PrivateFileVersion{Checksum: strings.Repeat("1", 64), Size: 1, ContentType: "image/png", Name: "private fixture"})
	must(err)
	anotherImage, err := store.RegisterPrivateFileVersion(ctx, contractSite, PrivateFileVersion{Checksum: strings.Repeat("2", 64), Size: 1, ContentType: "image/png", Name: "private replacement"})
	must(err)
	secret := "never expose this restricted field"
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, ContentID: personalKeyRetainedContent, OwnerID: editor, EditorID: editor, Locale: "en", Title: "Key article", Body: []byte("[]"), Values: []FieldValue{
		{ID: uuid.New(), FieldID: hidden, Kind: "text", State: "scalar", Text: &secret},
		{ID: uuid.New(), FieldID: articleField, Kind: "reference", State: "scalar", Reference: &foreign.ContentID, Ordinal: 1},
		{ID: uuid.New(), FieldID: imageField, Kind: "reference", State: "scalar", Reference: &image.ID, Ordinal: 2},
	}})
	must(err)
	wrong, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: admin, EditorID: admin, Locale: "uk", Title: "Other article", Body: []byte("[]")})
	must(err)
	policy := PersonalKeyPolicy{Operations: []string{PersonalKeyArticle, PersonalKeySave}, Scope: PersonalKeyScope{Locale: "en", TypeID: &contractType, ContentID: &draft.ContentID}, ExpiresAt: personalKeyClock.Add(time.Hour)}
	issue := func(a EditorialAuthority, name string, p PersonalKeyPolicy) IssuedPersonalKey {
		t.Helper()
		result, err := store.CreatePersonalKey(ctx, a, name, p)
		must(err)
		must(store.FencePersonalKeyRelease(ctx, result.Release))
		return result
	}
	authority := func(issued IssuedPersonalKey, operation string) EditorialAuthority {
		t.Helper()
		id, digest, err := ParsePersonalKeyCredential(issued.Credential)
		must(err)
		return EditorialAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: issued.Key.OwnerID, KeyID: id, KeyDigest: digest, KeyVersion: issued.Key.Version, Operation: operation}
	}
	issued := issue(owner, "bounded fixture", policy)
	key := authority(issued, PersonalKeyArticle)
	read, err := store.ReadEditorialDraft(ctx, key, draft.ContentID)
	must(err)
	if len(read.Snapshot.Values) != 2 {
		t.Fatal("key leaked restricted field")
	}
	must(store.FenceEditorialDraftRelease(ctx, read.Release))
	must(store.RecordPersonalKeyUse(ctx, read.Release))
	_, err = store.ReadEditorialDraft(ctx, key, wrong.ContentID)
	want(err, ErrNotFound)
	bad := key
	bad.SiteID = uuid.New()
	_, err = store.ReadEditorialDraft(ctx, bad, draft.ContentID)
	want(err, ErrEditorialCredentials)
	bad = key
	bad.Operation = "publish"
	_, err = store.ReadEditorialDraft(ctx, bad, draft.ContentID)
	want(err, ErrEditorialCredentials)
	_, err = store.CreatePersonalKey(ctx, key, "cannot issue", policy)
	want(err, ErrEditorialCredentials)
	_, err = store.RotatePersonalKey(ctx, other, issued.Key.ID, 1)
	want(err, ErrNotFound)
	_, err = store.InspectPersonalKeys(ctx, other, editor, uuid.Nil, 25)
	want(err, ErrForbidden)
	page, err := store.InspectPersonalKeys(ctx, manager, editor, uuid.Nil, 1)
	must(err)
	if len(page.Items) != 1 || page.Items[0].LastUsedAt == nil {
		t.Fatal("operator metadata missing last-use")
	}
	must(store.FencePersonalKeyRelease(ctx, page.Release))
	saveKey := key
	saveKey.Operation = PersonalKeySave
	change := EditorialDraftChange{ContentID: draft.ContentID, ExpectedVersion: 1, Title: "Saved with key", Body: []byte("[]"), Values: read.Snapshot.Values}
	saved, err := store.SaveEditorialDraft(ctx, saveKey, change)
	must(err)
	must(store.FenceEditorialDraftRelease(ctx, saved.Release))
	_, err = store.SaveEditorialDraft(ctx, saveKey, change)
	want(err, ErrConflict)
	// Unchanged references survive a narrower key, but adding a cross-type or
	// private-media selection is not an inherited operator capability.
	next := change
	next.ExpectedVersion = 2
	next.Values = slices.Clone(read.Snapshot.Values)
	for i := range next.Values {
		if next.Values[i].FieldID == articleField {
			next.Values[i].Reference = &anotherForeign.ContentID
		}
	}
	_, err = store.SaveEditorialDraft(ctx, saveKey, next)
	want(err, ErrArticleReferenceUnavailable)
	next.Values = slices.Clone(read.Snapshot.Values)
	for i := range next.Values {
		if next.Values[i].FieldID == imageField {
			next.Values[i].Reference = &anotherImage.ID
		}
	}
	_, err = store.SaveEditorialDraft(ctx, saveKey, next)
	want(err, ErrMediaReferenceUnavailable)
	original, err := store.GetRevision(ctx, draft.ContentID, contractType, 2)
	must(err)
	if len(original.Values) != 3 {
		t.Fatal("hidden retained field lost")
	}
	roles, err = json.Marshal([]string{"translator"})
	must(err)
	definition.Fields[0].EditRoles = FieldEditRoles(roles)
	_, err = store.UpdateTypeSchema(ctx, definition, 1)
	must(err)
	want(store.FenceEditorialDraftRelease(ctx, saved.Release), ErrConflict)
	// Type-only scopes independently restrict new targets, and an operator-owned
	// key cannot inherit private-media selection from the operator role.
	typePolicy := policy
	typePolicy.Scope.ContentID = nil
	operatorKey := issue(manager, "operator type scoped", typePolicy)
	operatorAuthority := authority(operatorKey, PersonalKeySave)
	operatorRead, err := store.ReadEditorialDraft(ctx, operatorAuthority, draft.ContentID)
	must(err)
	operatorChange := EditorialDraftChange{ContentID: draft.ContentID, ExpectedVersion: 2, Title: "No private selection", Body: []byte("[]"), Values: slices.Clone(operatorRead.Snapshot.Values)}
	for i := range operatorChange.Values {
		if operatorChange.Values[i].FieldID == articleField {
			operatorChange.Values[i].Reference = &anotherForeign.ContentID
		}
	}
	_, err = store.SaveEditorialDraft(ctx, operatorAuthority, operatorChange)
	want(err, ErrArticleReferenceUnavailable)
	operatorChange.Values = slices.Clone(operatorRead.Snapshot.Values)
	for i := range operatorChange.Values {
		if operatorChange.Values[i].FieldID == imageField {
			operatorChange.Values[i].Reference = &anotherImage.ID
		}
	}
	_, err = store.SaveEditorialDraft(ctx, operatorAuthority, operatorChange)
	want(err, ErrMediaReferenceUnavailable)
	// Rotation cannot pass a read holding the parent's shared key lock.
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
	go func() { _, err := store.ReadEditorialDraft(ctx, key, draft.ContentID); readDone <- err }()
	<-entered
	type rotatedResult struct {
		issued IssuedPersonalKey
		err    error
	}
	mutationReady, mutationRelease := make(chan struct{}), make(chan struct{})
	var mutationOnce sync.Once
	competitor.provisionHook = func(point string) error {
		if point == "personal-key:mutation-before-commit" {
			mutationOnce.Do(func() {
				close(mutationReady)
				select {
				case <-mutationRelease:
				case <-ctx.Done():
				}
			})
		}
		return nil
	}
	rotateDone := make(chan rotatedResult, 1)
	go func() {
		result, err := competitor.RotatePersonalKey(ctx, owner, issued.Key.ID, 1)
		rotateDone <- rotatedResult{result, err}
	}()
	select {
	case result := <-rotateDone:
		t.Fatalf("rotation crossed active read: %v", result.err)
	case <-time.After(75 * time.Millisecond):
	}
	close(release)
	must(<-readDone)
	<-mutationReady
	clock.Store(personalKeyClock.Add(2 * time.Minute).Unix())
	lastUseDone := make(chan error, 1)
	go func() { lastUseDone <- store.RecordPersonalKeyUse(ctx, read.Release) }()
	select {
	case err := <-lastUseDone:
		t.Fatalf("last-use passed uncommitted rotation: %v", err)
	case <-time.After(75 * time.Millisecond):
	}
	close(mutationRelease)
	rotation := <-rotateDone
	must(rotation.err)
	rotated := rotation.issued
	must(<-lastUseDone)
	competitor.provisionHook = nil
	store.provisionHook = nil
	_, err = store.ReadEditorialDraft(ctx, key, draft.ContentID)
	want(err, ErrEditorialCredentials)
	want(store.FenceEditorialDraftRelease(ctx, read.Release), ErrEditorialCredentials)
	key = authority(rotated, PersonalKeyArticle)
	fresh, err := store.ReadEditorialDraft(ctx, key, draft.ContentID)
	must(err)
	must(store.RecordPersonalKeyUse(ctx, read.Release))
	var last sql.NullTime
	must(store.db.QueryRowContext(ctx, store.bind("SELECT last_used_at FROM site_api_keys WHERE site_id=? AND key_id=?"), store.id(contractSite), store.id(key.KeyID)).Scan(&last))
	if last.Valid {
		t.Fatal("stale last-use crossed rotation")
	}
	reducedPolicy := policy
	reducedPolicy.Operations = []string{PersonalKeyArticle}
	reducedPolicy.ExpiresAt = personalKeyClock.Add(30 * time.Minute)
	reduced, err := store.ReducePersonalKey(ctx, owner, key.KeyID, 2, reducedPolicy)
	must(err)
	want(store.FenceEditorialDraftRelease(ctx, fresh.Release), ErrEditorialCredentials)
	_, err = store.ReducePersonalKey(ctx, owner, key.KeyID, 3, policy)
	want(err, ErrForbidden)
	reducedIssue := rotated
	reducedIssue.Key = reduced.Key
	reducedKey := authority(reducedIssue, PersonalKeyArticle)
	reducedRead, err := store.ReadEditorialDraft(ctx, reducedKey, draft.ContentID)
	must(err)
	reducedSave := reducedKey
	reducedSave.Operation = PersonalKeySave
	_, err = store.ReadEditorialDraft(ctx, reducedSave, draft.ContentID)
	want(err, ErrEditorialCredentials)
	must(store.RecordPersonalKeyUse(ctx, reducedRead.Release))
	_, err = store.RevokeManagedPersonalKey(ctx, manager, editor, reducedKey.KeyID, 3)
	must(err)
	must(store.RecordPersonalKeyUse(ctx, reducedRead.Release))
	_, err = store.ReadEditorialDraft(ctx, reducedKey, draft.ContentID)
	want(err, ErrEditorialCredentials)
	// Concurrent admission must allow exactly one final active owner slot.
	quota := policy
	quota.Scope = PersonalKeyScope{}
	for range PersonalKeyOwnerLimit - 1 {
		issue(other, "quota", quota)
	}
	var quotaWG sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		quotaWG.Add(1)
		go func() {
			defer quotaWG.Done()
			_, err := competitor.CreatePersonalKey(ctx, other, "last slot", quota)
			results <- err
		}()
	}
	quotaWG.Wait()
	close(results)
	success, denied := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, ErrPersonalKeyQuota) {
			denied++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || denied != 1 {
		t.Fatal("quota not transactional", success, denied)
	}
	// Logout does not revoke independent keys; changing the same role's scope does.
	independent := issue(owner, "logout independent", policy)
	independentKey := authority(independent, PersonalKeyArticle)
	must(store.RevokeUserSession(ctx, contractSite, owner.SessionDigest))
	_, err = store.ReadEditorialDraft(ctx, independentKey, draft.ContentID)
	must(err)
	must(store.ChangeSiteUserGrant(ctx, contractSite, "key-editor", UserGrant{Role: "translator", Locale: "uk"}))
	_, err = store.ReadEditorialDraft(ctx, independentKey, draft.ContentID)
	want(err, ErrEditorialCredentials)
	// Expiry is rechecked after a request has waited for audit admission.
	expiring := issue(manager, "expires while auditing", policy)
	expiringKey := authority(expiring, PersonalKeyArticle)
	auditTx, err := competitor.db.BeginTx(ctx, nil)
	must(err)
	_, err = competitor.lockPersonalKeyAdmission(ctx, auditTx, contractSite, "request")
	must(err)
	reached := make(chan struct{})
	var expiryOnce sync.Once
	store.provisionHook = func(point string) error {
		if point == "editorial:authority-locked" {
			expiryOnce.Do(func() { close(reached) })
		}
		return nil
	}
	expiryDone := make(chan error, 1)
	go func() { _, err := store.ReadEditorialDraft(ctx, expiringKey, draft.ContentID); expiryDone <- err }()
	<-reached
	select {
	case err := <-expiryDone:
		t.Fatalf("audit lock not observed: %v", err)
	case <-time.After(75 * time.Millisecond):
	}
	clock.Store(personalKeyClock.Add(2 * time.Hour).Unix())
	must(auditTx.Commit())
	want(<-expiryDone, ErrEditorialCredentials)
	store.provisionHook = nil
	clock.Store(personalKeyClock.Add(2 * time.Minute).Unix())
	erased, erasedSession := user(contractSite, "key-erased", "editor", false)
	erasedKey := issue(erasedSession, "must be scrubbed", policy)
	_, err = store.EraseSiteAccount(ctx, contractSite, erased)
	must(err)
	var name string
	var digest []byte
	must(store.db.QueryRowContext(ctx, store.bind("SELECT name,secret_digest FROM site_api_keys WHERE site_id=? AND key_id=?"), store.id(contractSite), store.id(erasedKey.Key.ID)).Scan(&name, &digest))
	if name != "" || len(digest) != 0 {
		t.Fatal("erasure retained key label or credential")
	}
	issue(manager, "retained primary", policy)
	secondaryActor, secondary := user(personalKeySecondarySite, "secondary-key-admin", "admin", true)
	secondaryType := uuid.New()
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: personalKeySecondarySite, TypeID: secondaryType, Namespace: "keys", Key: "article", Label: "Secondary"}))
	_, err = store.CreateDraft(ctx, CreateDraftInput{SiteID: personalKeySecondarySite, TypeID: secondaryType, ContentID: personalKeySecondaryContent, OwnerID: secondaryActor, EditorID: secondaryActor, Locale: "uk", Title: "Secondary", Body: []byte("[]")})
	must(err)
	issue(secondary, "retained secondary", PersonalKeyPolicy{Operations: []string{PersonalKeyArticle}, ExpiresAt: policy.ExpiresAt})
	must(store.VerifyPersonalKeys(ctx))
	for _, migration := range []string{"000289_site_api_key_events", "000288_site_api_key_operations", "000287_site_api_keys", "000286_site_api_key_admission"} {
		checkGuardedDowngrade(t, store, migration, "verified pre-update backup")
	}
	// An issued secret must not be released after expiry during recovery wait.
	epoch := uuid.New()
	_, err = store.db.ExecContext(ctx, store.bind("INSERT INTO "+store.restoreTable()+"(singleton,site_id,cache_epoch,runtime_digest,phase) VALUES(1,?,?,?,'ready')"), contractSite.String(), epoch.String(), strings.Repeat("0", 64))
	must(err)
	manager.ExpectedEpoch = epoch
	waiting := issue(manager, "release expiry", policy)
	recoveryTx, err := competitor.db.BeginTx(ctx, nil)
	must(err)
	var singleton int
	must(recoveryTx.QueryRowContext(ctx, "SELECT singleton FROM "+store.restoreTable()+" WHERE singleton=1 FOR UPDATE").Scan(&singleton))
	beforeRecovery := make(chan struct{})
	var recoveryOnce sync.Once
	store.provisionHook = func(point string) error {
		if point == "personal-key:release-before-recovery" {
			recoveryOnce.Do(func() { close(beforeRecovery) })
		}
		return nil
	}
	fenceDone := make(chan error, 1)
	go func() { fenceDone <- store.FencePersonalKeyRelease(ctx, waiting.Release) }()
	<-beforeRecovery
	select {
	case err := <-fenceDone:
		t.Fatalf("recovery lock not observed: %v", err)
	case <-time.After(75 * time.Millisecond):
	}
	clock.Store(personalKeyClock.Add(2 * time.Hour).Unix())
	must(recoveryTx.Commit())
	want(<-fenceDone, ErrPersonalKeyExpired)
	store.provisionHook = nil
	clock.Store(personalKeyClock.Add(2 * time.Minute).Unix())
	_, err = store.db.ExecContext(ctx, "DELETE FROM "+store.restoreTable())
	must(err)
}

func TestPersonalKeyRestored(t *testing.T) {
	ctx, store, _, _ := contractStore(t, true)
	store.now = func() time.Time { return personalKeyClock.Add(2 * time.Minute) }
	checkPersonalKeyRestoredTimeBounds(t, store)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(store.VerifyPersonalKeys(ctx))
	var copied int
	must(store.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM site_api_keys WHERE secret_digest IS NOT NULL").Scan(&copied))
	if copied < 2 {
		t.Fatal("fixture lacks copied primary and secondary credentials")
	}
	epoch := uuid.New()
	_, err := store.db.ExecContext(ctx, store.bind("INSERT INTO "+store.restoreTable()+"(singleton,site_id,cache_epoch,runtime_digest,phase) VALUES(1,?,?,?,'restoring')"), contractSite.String(), epoch.String(), strings.Repeat("0", 64))
	must(err)
	must(store.ClearRestoredAccountAccess(ctx))
	must(store.ClearRestoredAccountAccess(ctx))
	var remaining int
	must(store.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM site_api_keys WHERE secret_digest IS NOT NULL").Scan(&remaining))
	if remaining != 0 {
		t.Fatal("native restore retained usable key material")
	}
	must(store.VerifyPersonalKeys(ctx))
	must(store.changeRestorePhase(ctx, contractSite, "restoring", "verified"))
	_, err = store.FinishRestore(ctx, contractSite, [32]byte{}, func() error { return nil })
	must(err)
	for _, site := range []uuid.UUID{contractSite, personalKeySecondarySite} {
		var actor uuid.UUID
		name := "key-admin"
		if site == personalKeySecondarySite {
			name = "secondary-key-admin"
		}
		must(store.db.QueryRowContext(ctx, store.bind("SELECT user_id FROM site_users WHERE site_id=? AND username=?"), store.id(site), name).Scan(&actor))
		session := sha256.Sum256([]byte("fresh key owner " + name))
		must(store.CreateUserSession(ctx, site, actor, 1, session, personalKeyClock.Add(time.Hour)))
		a := EditorialAuthority{Kind: EditorialSession, SiteID: site, ActorID: actor, SessionDigest: session, ExpectedEpoch: epoch}
		issued, err := store.CreatePersonalKey(ctx, a, "fresh after restore", PersonalKeyPolicy{Operations: []string{PersonalKeyArticle}, ExpiresAt: personalKeyClock.Add(time.Hour)})
		must(err)
		id, digest, err := ParsePersonalKeyCredential(issued.Credential)
		must(err)
		key := EditorialAuthority{Kind: EditorialPersonalKey, SiteID: site, ActorID: actor, KeyID: id, KeyDigest: digest, KeyVersion: 1, Operation: PersonalKeyArticle, ExpectedEpoch: epoch}
		target := personalKeyRetainedContent
		if site == personalKeySecondarySite {
			target = personalKeySecondaryContent
		}
		read, err := store.ReadEditorialDraft(ctx, key, target)
		must(err)
		must(store.FenceEditorialDraftRelease(ctx, read.Release))
		wrong := key
		wrong.ExpectedEpoch = uuid.Nil
		if _, err = store.ReadEditorialDraft(ctx, wrong, target); !errors.Is(err, ErrEditorialCredentials) && !errors.Is(err, ErrRestoreMaintenance) {
			t.Fatal("old epoch accepted", err)
		}
	}
	must(store.VerifyPersonalKeys(ctx))
}
