package storage

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

var sharedMCPContent = uuid.MustParse("30000000-0000-4000-8000-000000000301")
var sharedMCPSecondarySite = uuid.MustParse("30000000-0000-4000-8000-000000000302")
var sharedMCPSecondaryType = uuid.MustParse("30000000-0000-4000-8000-000000000303")
var sharedMCPSecondaryContent = uuid.MustParse("30000000-0000-4000-8000-000000000304")
var sharedMCPClock = time.Date(2032, 1, 1, 12, 0, 0, 0, time.UTC)

type sharedMCPGrantFixture struct {
	authority RemoteMCPAuthority
	id        uuid.UUID
	session   EditorialAuthority
	content   uuid.UUID
}

func issueSharedMCPFixture(t *testing.T, ctx context.Context, store *Store, session EditorialAuthority, content uuid.UUID, configuration RemoteMCPConfig, scope EditorialMCPScope, token [32]byte) sharedMCPGrantFixture {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	status, err := store.ContentStatus(ctx, session.SiteID, content)
	must(err)
	requested := []string{}
	if scope.ShareText {
		requested = append(requested, "article:text")
	}
	if scope.ShareSEO {
		requested = append(requested, "article:seo")
	}
	if scope.ShareMedia {
		requested = append(requested, "article:media")
	}
	if scope.ShareFullRead {
		requested = append(requested, "article:full-read")
	}
	if scope.ShareHistory {
		requested = append(requested, "article:history")
	}
	if scope.ShareSave {
		requested = append(requested, "article:save")
	}
	browser := sha256.Sum256([]byte(uuid.NewString()))
	code := sha256.Sum256([]byte(uuid.NewString()))
	pending, err := store.CreateRemoteMCPPending(ctx, RemoteMCPPending{SiteID: session.SiteID, ID: uuid.New(), Configuration: configuration.Fingerprint, Generation: configuration.Generation, BrowserDigest: browser, ClientID: "shared-desktop", RedirectURI: "https://client.example/callback", Resource: "https://desk.example/mcp", Challenge: strings.Repeat("A", 43), RequestedScopes: strings.Join(requested, " ")})
	must(err)
	id, err := store.ApproveRemoteMCP(ctx, RemoteMCPApproval{SiteID: session.SiteID, PendingID: pending.ID, ActorID: session.ActorID, ContentID: content, SessionDigest: session.SessionDigest, BrowserDigest: browser, Configuration: configuration.Fingerprint, Generation: configuration.Generation, CodeDigest: code, ContentVersion: status.Version, DraftRevision: status.DraftRevision, Scope: scope})
	must(err)
	if token == [32]byte{} {
		token = sha256.Sum256([]byte(uuid.NewString()))
	}
	exchanged, err := store.ExchangeRemoteMCP(ctx, RemoteMCPExchange{SiteID: session.SiteID, Configuration: configuration.Fingerprint, Generation: configuration.Generation, CodeDigest: code, TokenDigest: token, ClientID: pending.ClientID, RedirectURI: pending.RedirectURI, Resource: pending.Resource, Challenge: pending.Challenge})
	must(err)
	if exchanged.Scope != scope || exchanged.ExpiresAt.After(store.now().Add(remoteMCPGrantLifetime)) {
		t.Fatal("exchange changed approved authority or lifetime")
	}
	return sharedMCPGrantFixture{RemoteMCPAuthority{SiteID: session.SiteID, TokenDigest: token, Configuration: configuration.Fingerprint, Generation: configuration.Generation, Resource: pending.Resource}, id, session, content}
}

func sharedMCPNativeAuthority(t *testing.T, store *Store, fixture sharedMCPGrantFixture, operation string) EditorialAuthority {
	t.Helper()
	authority, selected, err := store.LookupRemoteMCPEditorial(t.Context(), fixture.authority, operation)
	if err != nil || selected != fixture.content || authority.ActorID != uuid.Nil || authority.SessionDigest != [32]byte{} {
		t.Fatal("OAuth lookup invented authority or changed selected article")
	}
	return authority
}

func TestRemoteMCPSharedDraftContract(t *testing.T) {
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
	session := func(site uuid.UUID, name, role, locale string, bootstrap bool) EditorialAuthority {
		t.Helper()
		actor, err := store.CreateSiteUser(ctx, site, name, "fixture-verifier", UserGrant{Role: role, Locale: locale}, bootstrap)
		must(err)
		digest := sha256.Sum256([]byte(uuid.NewString()))
		must(store.CreateUserSession(ctx, site, actor, 1, digest, sharedMCPClock.Add(time.Hour)))
		return EditorialAuthority{Kind: EditorialSession, SiteID: site, ActorID: actor, SessionDigest: digest}
	}
	admin := session(contractSite, "shared-admin", "admin", "", true)
	translator := session(contractSite, "shared-translator", "translator", "en", false)
	reader := session(contractSite, "shared-reader", "publisher", "", false)
	hidden, visible := uuid.New(), uuid.New()
	roles, err := json.Marshal([]string{"editor"})
	must(err)
	definition := TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "shared", Key: "article", Label: "Shared article", Fields: []FieldDefinition{{ID: hidden, Key: "hidden", Kind: "text", EditRoles: FieldEditRoles(roles), HideWhenRestricted: true}, {ID: visible, Key: "visible", Kind: "text"}}}
	must(store.ProvisionType(ctx, definition))
	secret, text := "restricted fixture text", "visible fixture text"
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, ContentID: sharedMCPContent, OwnerID: admin.ActorID, EditorID: admin.ActorID, Locale: "en", Title: "Shared article", Body: []byte("[]"), Values: []FieldValue{{ID: uuid.New(), FieldID: hidden, Kind: "text", State: "scalar", Text: &secret}, {ID: uuid.New(), FieldID: visible, Kind: "text", State: "scalar", Text: &text, Ordinal: 1}}})
	must(err)
	other, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: admin.ActorID, EditorID: admin.ActorID, Locale: "en", Title: "Outside selection", Body: []byte("[]")})
	must(err)
	config, err := store.ConfigureRemoteMCP(ctx, contractSite, 0, true, sha256.Sum256([]byte("native shared config")))
	must(err)
	legacy := issueSharedMCPFixture(t, ctx, store, translator, draft.ContentID, config, EditorialMCPScope{ShareText: true}, [32]byte{})
	oldScope, err := store.RemoteMCPPermissions(ctx, legacy.authority)
	must(err)
	if oldScope.ShareFullRead || oldScope.ShareSave {
		t.Fatal("legacy authority elevated")
	}
	legacyNative := sharedMCPNativeAuthority(t, store, legacy, PersonalKeyArticle)
	_, err = store.ReadEditorialDraft(ctx, legacyNative, draft.ContentID)
	want(err, ErrEditorialCredentials)
	scope := EditorialMCPScope{ShareFullRead: true, ShareSave: true}
	writer := issueSharedMCPFixture(t, ctx, store, translator, draft.ContentID, config, scope, [32]byte{})
	untouched := issueSharedMCPFixture(t, ctx, store, translator, draft.ContentID, config, scope, [32]byte{})
	auth := sharedMCPNativeAuthority(t, store, writer, PersonalKeySave)
	read, err := store.ReadEditorialDraft(ctx, auth, draft.ContentID)
	must(err)
	if len(read.Snapshot.Values) != 1 || read.Snapshot.Values[0].FieldID != visible {
		t.Fatal("native MCP exposed hidden fields")
	}
	_, err = store.ReadEditorialDraft(ctx, auth, other.ContentID)
	want(err, ErrEditorialCredentials)
	change := EditorialDraftChange{ContentID: draft.ContentID, ExpectedVersion: 1, Title: "Saved by delegated translator", Body: []byte("[]"), Values: read.Snapshot.Values}
	saved, err := store.SaveEditorialDraft(ctx, auth, change)
	must(err)
	must(store.FenceEditorialDraftRelease(ctx, saved.Release))
	if saved.Status.Version != 2 || saved.Snapshot.EditorID != translator.ActorID {
		t.Fatal("save failed native CAS/real actor binding")
	}
	original, err := store.GetRevision(ctx, draft.ContentID, contractType, 2)
	must(err)
	if len(original.Values) != 2 {
		t.Fatal("native merge lost restricted field")
	}
	own, err := store.ReadEditorialDraft(ctx, auth, draft.ContentID)
	must(err)
	if own.Status.Version != 2 {
		t.Fatal("grant did not advance to its own save")
	}
	var version, revision int64
	must(store.db.QueryRowContext(ctx, store.bind("SELECT content_version,draft_revision FROM remote_mcp_grants WHERE site_id=? AND grant_id=?"), store.id(contractSite), store.id(untouched.id)).Scan(&version, &revision))
	if version != 1 || revision != 1 {
		t.Fatal("save advanced another grant")
	}
	_, err = store.ReadEditorialDraft(ctx, sharedMCPNativeAuthority(t, store, untouched, PersonalKeyArticle), draft.ContentID)
	want(err, ErrEditorialCredentials)
	if _, err = store.ReadRemoteMCP(ctx, legacy.authority); err == nil {
		t.Fatal("legacy grant followed a later save")
	}
	// Full-read-only uses the HTTP read policy, not the legacy edit requirement.
	readOnly := issueSharedMCPFixture(t, ctx, store, reader, draft.ContentID, config, EditorialMCPScope{ShareFullRead: true}, [32]byte{})
	readAuth := sharedMCPNativeAuthority(t, store, readOnly, PersonalKeyArticle)
	readerResult, err := store.ReadEditorialDraft(ctx, readAuth, draft.ContentID)
	must(err)
	if readerResult.CanEdit {
		t.Fatal("read-only delegated authority reports save permission")
	}
	readerSave := sharedMCPNativeAuthority(t, store, readOnly, PersonalKeySave)
	_, err = store.SaveEditorialDraft(ctx, readerSave, EditorialDraftChange{ContentID: draft.ContentID, ExpectedVersion: 2, Title: "No edit", Body: []byte("[]")})
	want(err, ErrEditorialCredentials)
	eligibility, err := store.ReadRemoteMCPConsentPermissions(ctx, reader, config.Fingerprint, config.Generation)
	must(err)
	if !eligibility.CanFullRead || eligibility.CanSave || eligibility.CanShareLegacy {
		t.Fatal("read-only consent eligibility elevated or denied")
	}
	// Rollback after the native revision and grant update must undo both.
	rollback := errors.New("synthetic rollback after grant advance")
	store.provisionHook = func(point string) error {
		if point == "remote-mcp:after-draft-advance" {
			return rollback
		}
		return nil
	}
	change.ExpectedVersion = 2
	change.Title = "Must roll back"
	_, err = store.SaveEditorialDraft(ctx, auth, change)
	want(err, rollback)
	store.provisionHook = nil
	status, err := store.ContentStatus(ctx, contractSite, draft.ContentID)
	must(err)
	if status.Version != 2 {
		t.Fatal("failed transaction committed draft")
	}
	read, err = store.ReadEditorialDraft(ctx, auth, draft.ContentID)
	must(err)
	if read.Status.Version != 2 {
		t.Fatal("failed transaction advanced grant")
	}
	// Revoke cannot overtake the held OAuth authority; release must see revocation.
	peer, err := Open(ctx, engine, dsn)
	must(err)
	defer peer.Close()
	peer.now = store.now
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
	type saveResult struct {
		result EditorialDraftResult
		err    error
	}
	savedCh := make(chan saveResult, 1)
	go func() { result, err := store.SaveEditorialDraft(ctx, auth, change); savedCh <- saveResult{result, err} }()
	<-entered
	revoked := make(chan error, 1)
	go func() {
		revoked <- peer.RevokeRemoteMCP(ctx, contractSite, translator.ActorID, writer.id, translator.SessionDigest)
	}()
	select {
	case err := <-revoked:
		t.Fatalf("revoke overtook active operation: %v", err)
	case <-time.After(75 * time.Millisecond):
	}
	close(release)
	committed := <-savedCh
	must(committed.err)
	must(<-revoked)
	store.provisionHook = nil
	want(store.FenceEditorialDraftRelease(ctx, committed.result.Release), ErrEditorialCredentials)
	// Same-grant competing CAS: one native revision/advance, one stale conflict.
	concurrent := issueSharedMCPFixture(t, ctx, store, translator, draft.ContentID, config, scope, [32]byte{})
	concurrentAuth := sharedMCPNativeAuthority(t, store, concurrent, PersonalKeySave)
	change.ExpectedVersion = 3
	change.Title = "One concurrent save"
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := store.SaveEditorialDraft(ctx, concurrentAuth, change)
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	success, conflict := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, ErrConflict) {
			conflict++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatal("same-grant CAS did not serialize", success, conflict)
	}
	// A browser save is external to this grant and requires fresh consent.
	beforeExternal, err := store.GetRevision(ctx, draft.ContentID, contractType, 4)
	must(err)
	_, err = store.SaveEditorialDraft(ctx, admin, EditorialDraftChange{ContentID: draft.ContentID, ExpectedVersion: 4, Title: "External edit", Body: []byte("[]"), Values: beforeExternal.Values})
	must(err)
	_, err = store.ReadEditorialDraft(ctx, concurrentAuth, draft.ContentID)
	want(err, ErrEditorialCredentials)
	// Active projection schema is pinned by each release, and recomputed on read.
	current := issueSharedMCPFixture(t, ctx, store, translator, draft.ContentID, config, scope, [32]byte{})
	currentAuth := sharedMCPNativeAuthority(t, store, current, PersonalKeySave)
	prepared, err := store.ReadEditorialDraft(ctx, currentAuth, draft.ContentID)
	must(err)
	roles, err = json.Marshal([]string{"translator"})
	must(err)
	definition.Fields[0].EditRoles = FieldEditRoles(roles)
	_, err = store.UpdateTypeSchema(ctx, definition, 1)
	must(err)
	want(store.FenceEditorialDraftRelease(ctx, prepared.Release), ErrConflict)
	freshProjection, err := store.ReadEditorialDraft(ctx, currentAuth, draft.ContentID)
	must(err)
	if len(freshProjection.Snapshot.Values) != 2 {
		t.Fatal("delegated projection did not use active schema")
	}
	// Expiry after native advancement rolls back the native revision and grant.
	store.provisionHook = func(point string) error {
		if point == "remote-mcp:after-draft-advance" {
			clock.Store(sharedMCPClock.Add(16 * time.Minute).Unix())
		}
		return nil
	}
	_, err = store.SaveEditorialDraft(ctx, currentAuth, EditorialDraftChange{ContentID: draft.ContentID, ExpectedVersion: 5, Title: "Expired proposal", Body: []byte("[]"), Values: freshProjection.Snapshot.Values})
	want(err, ErrEditorialCredentials)
	store.provisionHook = nil
	clock.Store(sharedMCPClock.Unix())
	status, err = store.ContentStatus(ctx, contractSite, draft.ContentID)
	must(err)
	if status.Version != 5 {
		t.Fatal("expired native write committed")
	}
	// A same-named custom role capability change invalidates the issuing session.
	_, err = store.SetSiteRole(ctx, contractSite, "custom:shared", "Shared", []string{"content.read_draft", "content.edit"}, 0)
	must(err)
	custom := session(contractSite, "shared-custom", "custom:shared", "", false)
	customGrant := issueSharedMCPFixture(t, ctx, store, custom, draft.ContentID, config, scope, [32]byte{})
	customAuth := sharedMCPNativeAuthority(t, store, customGrant, PersonalKeyArticle)
	customRead, err := store.ReadEditorialDraft(ctx, customAuth, draft.ContentID)
	must(err)
	_, err = store.SetSiteRole(ctx, contractSite, "custom:shared", "Shared", []string{"content.read_draft"}, 1)
	must(err)
	want(store.FenceEditorialDraftRelease(ctx, customRead.Release), ErrEditorialCredentials)
	// A release cannot outlive its grant while waiting for the live config lock.
	expiryFixture := issueSharedMCPFixture(t, ctx, store, admin, draft.ContentID, config, scope, [32]byte{})
	expiryAuth := sharedMCPNativeAuthority(t, store, expiryFixture, PersonalKeyArticle)
	expiryRead, err := store.ReadEditorialDraft(ctx, expiryAuth, draft.ContentID)
	must(err)
	configTx, err := peer.db.BeginTx(ctx, nil)
	must(err)
	var lockedSite uuid.UUID
	must(configTx.QueryRowContext(ctx, store.bind("SELECT site_id FROM remote_mcp_admission WHERE site_id=? FOR UPDATE"), store.id(contractSite)).Scan(&lockedSite))
	expiryDone := make(chan error, 1)
	go func() { expiryDone <- store.FenceEditorialDraftRelease(ctx, expiryRead.Release) }()
	select {
	case err := <-expiryDone:
		t.Fatalf("release crossed held configuration: %v", err)
	case <-time.After(75 * time.Millisecond):
	}
	clock.Store(sharedMCPClock.Add(16 * time.Minute).Unix())
	must(configTx.Commit())
	want(<-expiryDone, ErrEditorialCredentials)
	clock.Store(sharedMCPClock.Unix())
	// Retain a successfully advanced primary and a real secondary native grant.
	retained := issueSharedMCPFixture(t, ctx, store, admin, draft.ContentID, config, scope, sha256.Sum256([]byte("retained primary native OAuth token")))
	retainedAuth := sharedMCPNativeAuthority(t, store, retained, PersonalKeySave)
	saved, err = store.SaveEditorialDraft(ctx, retainedAuth, EditorialDraftChange{ContentID: draft.ContentID, ExpectedVersion: 5, Title: "Retained native saved article", Body: []byte("[]"), Values: freshProjection.Snapshot.Values})
	must(err)
	must(store.FenceEditorialDraftRelease(ctx, saved.Release))
	secondary := session(sharedMCPSecondarySite, "shared-secondary-admin", "admin", "", true)
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: sharedMCPSecondarySite, TypeID: sharedMCPSecondaryType, Namespace: "shared", Key: "article", Label: "Secondary"}))
	_, err = store.CreateDraft(ctx, CreateDraftInput{SiteID: sharedMCPSecondarySite, TypeID: sharedMCPSecondaryType, ContentID: sharedMCPSecondaryContent, OwnerID: secondary.ActorID, EditorID: secondary.ActorID, Locale: "uk", Title: "Secondary", Body: []byte("[]")})
	must(err)
	secondaryConfig, err := store.ConfigureRemoteMCP(ctx, sharedMCPSecondarySite, 0, true, sha256.Sum256([]byte("secondary native shared config")))
	must(err)
	issueSharedMCPFixture(t, ctx, store, secondary, sharedMCPSecondaryContent, secondaryConfig, scope, sha256.Sum256([]byte("retained secondary native OAuth token")))
	// With an established ready guard, maintenance waits behind the write's
	// shared recovery lock, then excludes release of its committed receipt.
	readyEpoch := uuid.New()
	_, err = store.db.ExecContext(ctx, store.bind("INSERT INTO "+store.restoreTable()+"(singleton,site_id,cache_epoch,runtime_digest,phase) VALUES(1,?,?,?,'ready')"), contractSite.String(), readyEpoch.String(), strings.Repeat("0", 64))
	must(err)
	retainedAuth = sharedMCPNativeAuthority(t, store, retained, PersonalKeySave)
	readyEntered, readyRelease := make(chan struct{}), make(chan struct{})
	var readyOnce sync.Once
	store.provisionHook = func(point string) error {
		if point == "editorial:authority-locked" {
			readyOnce.Do(func() {
				close(readyEntered)
				select {
				case <-readyRelease:
				case <-ctx.Done():
				}
			})
		}
		return nil
	}
	guardSave := make(chan saveResult, 1)
	go func() {
		result, err := store.SaveEditorialDraft(ctx, retainedAuth, EditorialDraftChange{ContentID: draft.ContentID, ExpectedVersion: 6, Title: "Saved before maintenance", Body: []byte("[]"), Values: freshProjection.Snapshot.Values})
		guardSave <- saveResult{result, err}
	}()
	<-readyEntered
	maintenance := make(chan error, 1)
	go func() {
		_, err := peer.db.ExecContext(ctx, "UPDATE "+store.restoreTable()+" SET phase='restoring' WHERE singleton=1")
		maintenance <- err
	}()
	select {
	case err := <-maintenance:
		t.Fatalf("maintenance crossed native recovery lock: %v", err)
	case <-time.After(75 * time.Millisecond):
	}
	close(readyRelease)
	beforeMaintenance := <-guardSave
	must(beforeMaintenance.err)
	must(<-maintenance)
	store.provisionHook = nil
	want(store.FenceEditorialDraftRelease(ctx, beforeMaintenance.result.Release), ErrRestoreMaintenance)
	_, err = store.db.ExecContext(ctx, "DELETE FROM "+store.restoreTable())
	must(err)
	must(store.VerifyRemoteMCPState(ctx))
	checkGuardedDowngrade(t, store, "000290_remote_mcp_shared_scopes", "verified pre-update backup")
}

func TestRemoteMCPSharedDraftRestored(t *testing.T) {
	ctx, store, _, _ := contractStore(t, true)
	store.now = func() time.Time { return sharedMCPClock }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(store.VerifyRemoteMCPState(ctx))
	epoch := uuid.New()
	_, err := store.db.ExecContext(ctx, store.bind("INSERT INTO "+store.restoreTable()+"(singleton,site_id,cache_epoch,runtime_digest,phase) VALUES(1,?,?,?,'restoring')"), contractSite.String(), epoch.String(), strings.Repeat("0", 64))
	must(err)
	must(store.ClearRestoredAccountAccess(ctx))
	must(store.changeRestorePhase(ctx, contractSite, "restoring", "verified"))
	_, err = store.FinishRestore(ctx, contractSite, [32]byte{}, func() error { return nil })
	must(err)
	for _, site := range []uuid.UUID{contractSite, sharedMCPSecondarySite} {
		name, content, token := "shared-admin", sharedMCPContent, sha256.Sum256([]byte("retained primary native OAuth token"))
		if site == sharedMCPSecondarySite {
			name = "shared-secondary-admin"
			content = sharedMCPSecondaryContent
			token = sha256.Sum256([]byte("retained secondary native OAuth token"))
		}
		config, err := store.ReadRemoteMCPConfig(ctx, site)
		must(err)
		if config.Enabled || config.Generation != 2 {
			t.Fatal("restore did not disarm every retained site")
		}
		old := RemoteMCPAuthority{SiteID: site, TokenDigest: token, Generation: 1, Configuration: sha256.Sum256([]byte("native shared config")), Resource: "https://desk.example/mcp"}
		if site == sharedMCPSecondarySite {
			old.Configuration = sha256.Sum256([]byte("secondary native shared config"))
		}
		if _, err := store.RemoteMCPPermissions(ctx, old); err == nil {
			t.Fatal("copied native token survived restore")
		}
		credential, err := store.SiteUserCredential(ctx, site, name)
		must(err)
		digest := sha256.Sum256([]byte(uuid.NewString()))
		must(store.CreateUserSession(ctx, site, credential.UserID, credential.Version, digest, sharedMCPClock.Add(time.Hour)))
		session := EditorialAuthority{Kind: EditorialSession, SiteID: site, ActorID: credential.UserID, SessionDigest: digest, ExpectedEpoch: epoch}
		config, err = store.ConfigureRemoteMCP(ctx, site, config.Generation, true, old.Configuration)
		must(err)
		// Reusing the prior fingerprint still advances generation and cannot revive it.
		if _, err := store.RemoteMCPPermissions(ctx, old); err == nil {
			t.Fatal("configuration ABA revived copied native token")
		}
		fresh := issueSharedMCPFixture(t, ctx, store, session, content, config, EditorialMCPScope{ShareFullRead: true, ShareSave: true}, [32]byte{})
		authority := sharedMCPNativeAuthority(t, store, fresh, PersonalKeySave)
		read, err := store.ReadEditorialDraft(ctx, authority, content)
		must(err)
		must(store.FenceEditorialDraftRelease(ctx, read.Release))
		saved, err := store.SaveEditorialDraft(ctx, authority, EditorialDraftChange{ContentID: content, ExpectedVersion: read.Status.Version, Title: "Fresh delegated save after restore", Body: []byte("[]"), Values: read.Snapshot.Values})
		must(err)
		must(store.FenceEditorialDraftRelease(ctx, saved.Release))
		bad := authority
		bad.ExpectedEpoch = uuid.Nil
		_, err = store.ReadEditorialDraft(ctx, bad, content)
		if !errors.Is(err, ErrRestoreMaintenance) {
			t.Fatal("fresh native grant bypassed global epoch", err)
		}
	}
	must(store.VerifyRemoteMCPState(ctx))
}
