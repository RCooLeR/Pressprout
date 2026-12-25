package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

func TestIssuerProofContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	var clock atomic.Int64
	initial := time.Date(2031, 3, 1, 12, 0, 0, 0, time.UTC)
	clock.Store(initial.Unix())
	store.now = func() time.Time { return time.Unix(clock.Load(), 0).UTC() }

	competitor, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer competitor.Close()
	competitor.now = store.now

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

	// Base fixtures shared across cases.
	admin, err := store.CreateSiteUser(ctx, contractSite, "issuer-admin", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	admin2, err := store.CreateSiteUser(ctx, contractSite, "issuer-admin-2", "fixture-verifier", UserGrant{Role: "admin"}, false)
	must(err)
	_, err = store.SetModule(ctx, builtinmodules.Sections, true)
	must(err)
	_, err = store.SetModule(ctx, builtinmodules.Forms, true)
	must(err)

	fieldID := uuid.New()
	pageTypeID := uuid.New()
	must(store.ProvisionType(ctx, TypeDefinition{
		SiteID: contractSite, TypeID: pageTypeID, Namespace: "core", Key: "page", Label: "Page",
		Fields: []FieldDefinition{{ID: fieldID, Key: "summary", Label: "Summary", Kind: "text"}},
	}))
	pageSnap, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: contractSite, TypeID: pageTypeID, OwnerID: admin, EditorID: admin,
		Locale: "en", Title: "Issuer Page", Slug: "issuer-page", Body: []byte(`[]`),
	})
	must(err)

	catTerm, err := store.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{
		SiteID: contractSite, Kind: "category", Locale: "en",
		Label: "Issuer News", Slug: "issuer-news",
	})
	must(err)
	_, err = store.SaveForm(ctx, contractSite, 0, FormDefinition{
		Key: "issuer-form", Title: "Issuer Form", Locale: "en", TypeID: pageTypeID,
		FieldIDs: []uuid.UUID{fieldID}, Enabled: true, NotifyFrom: "desk@example.org", NotifyTo: "team@example.org",
	})
	must(err)
	fileVersion, err := store.RegisterPrivateFileVersion(ctx, contractSite, PrivateFileVersion{
		FileID: uuid.New(), Checksum: strings.Repeat("a", 64),
		Size: 128, ContentType: "image/png", Name: "issuer.png",
	})
	must(err)

	readUser := func(actor uuid.UUID) ManagedSiteUser {
		t.Helper()
		u, err := store.ReadManagedSiteUser(ctx, contractSite, admin, actor)
		must(err)
		return u
	}

	makeSession := func(actor uuid.UUID, label string) (EditorialAuthority, Access, context.Context) {
		t.Helper()
		user := readUser(actor)
		digest := sha256.Sum256([]byte(label))
		must(store.CreateUserSession(ctx, contractSite, actor, user.Version, digest, store.now().Add(time.Hour)))
		live, err := store.UserForSession(ctx, contractSite, digest, store.now())
		must(err)
		epoch, err := store.RuntimeEpoch(ctx)
		must(err)
		auth := EditorialAuthority{Kind: EditorialSession, SiteID: contractSite, ActorID: actor, SessionDigest: digest, ExpectedEpoch: epoch}
		acc := live.UserGrant.Access()
		return auth, acc, WithIssuer(ctx, auth, acc)
	}

	atBeforeProof := func(fn func()) {
		var once sync.Once
		store.provisionHook = func(point string) error {
			if point == "issuer:before-proof" {
				once.Do(fn)
			}
			return nil
		}
	}

	// -------------------------------------------------------------------------
	// Case 1: Session deleted after write began, before proof -> ErrEditorialCredentials,
	// nothing stored. Exercise one function from every unprotected area.
	// -------------------------------------------------------------------------
	t.Run("Case1_SessionDeletedAcrossAllAreas", func(t *testing.T) {
		defer func() { store.provisionHook = nil }()
		revokeBeforeProof := func(label string) context.Context {
			auth, _, ic := makeSession(admin, label)
			atBeforeProof(func() {
				must(competitor.RevokeUserSession(ctx, contractSite, auth.SessionDigest))
			})
			return ic
		}

		// 1. Page tree
		ic := revokeBeforeProof("c1-pagetree")
		_, err := store.PlacePageTreeNode(ic, contractSite, pageSnap.TranslationGroupID, uuid.Nil, 0, 1)
		want(err, ErrEditorialCredentials)
		tree, err := store.PageTree(ctx, contractSite)
		must(err)
		if len(tree.Nodes) != 0 {
			t.Fatalf("page tree mutated after revoked session: %d nodes", len(tree.Nodes))
		}

		// 2. Menus
		ic = revokeBeforeProof("c1-menu")
		_, err = store.SaveNavigationMenu(ic, contractSite, admin, "en", "primary", 0, []NavigationEntry{{Label: "Home", URL: "/"}})
		want(err, ErrEditorialCredentials)
		menu, err := store.NavigationMenu(ctx, contractSite, "en", "primary")
		must(err)
		if menu.Version != 0 || len(menu.Entries) != 0 {
			t.Fatalf("menu mutated after revoked session: %+v", menu)
		}

		// 3. Redirects
		ic = revokeBeforeProof("c1-redirect")
		_, err = store.SetPatternRedirect(ic, contractSite, contractHost, 0, PatternRedirect{Source: "/old/*", Target: "/new/*", Status: 301})
		want(err, ErrEditorialCredentials)
		rules, err := store.ListPatternRedirects(ctx, contractSite, contractHost, "", 10)
		must(err)
		if len(rules) != 0 {
			t.Fatalf("pattern redirect stored after revoked session: %+v", rules)
		}

		// 4. Articles (translation draft)
		ic = revokeBeforeProof("c1-translation")
		_, err = store.CreateTranslationDraft(ic, TranslationDraftInput{
			SiteID: contractSite, SourceContentID: pageSnap.ContentID, SourceRevision: pageSnap.Revision,
			ExpectedSourceVersion: pageSnap.Version, OwnerID: admin, EditorID: admin,
			Locale: "fr", Title: "Page FR", Slug: "issuer-page-fr", Body: []byte(`[]`),
		})
		want(err, ErrEditorialCredentials)
		trans, err := store.EditorialTranslations(ctx, EditorialScope{SiteID: contractSite, Reach: EverythingReach()}, pageSnap.ContentID, uuid.Nil, 10)
		must(err)
		if len(trans) != 0 {
			t.Fatalf("translation stored after revoked session: %d", len(trans))
		}

		// 5. Categories
		ic = revokeBeforeProof("c1-category")
		_, err = store.CreateTaxonomyTranslation(ic, contractSite, catTerm.ID, "fr", "Nouvelles", "nouvelles", "")
		want(err, ErrEditorialCredentials)
		catTrans, err := store.ListTaxonomyTranslations(ctx, contractSite, catTerm.ID, "", 10)
		must(err)
		if len(catTrans) != 1 {
			t.Fatalf("category translation stored after revoked session: %d", len(catTrans))
		}

		// 6. Forms
		ic = revokeBeforeProof("c1-form")
		_, err = store.SaveFormEdit(ic, contractSite, "issuer-form", FormEdit{
			ExpectedVersion: 1, Title: "Mutated Form", Locale: "en", TypeID: pageTypeID,
			FieldIDs: []uuid.UUID{fieldID}, Enabled: true, NotifyFrom: "desk@example.org", NotifyTo: "team@example.org",
		})
		want(err, ErrEditorialCredentials)
		formRead, err := store.PublicForm(ctx, contractSite, "issuer-form")
		must(err)
		if formRead.Title != "Issuer Form" {
			t.Fatalf("form mutated after revoked session: %q", formRead.Title)
		}

		// 7. Files (media editorial switch)
		ic = revokeBeforeProof("c1-media")
		err = store.SetMediaEditorial(ic, contractSite, fileVersion.ID, true)
		want(err, ErrEditorialCredentials)
		var editorial bool
		must(store.db.QueryRowContext(ctx, store.bind("SELECT editorial FROM private_file_versions WHERE site_id=? AND version_id=?"), store.id(contractSite), store.id(fileVersion.ID)).Scan(&editorial))
		if editorial {
			t.Fatal("media editorial flag mutated after revoked session")
		}

		// 8. Downloads
		ic = revokeBeforeProof("c1-download")
		_, err = store.CreateDownloadPackage(ic, DownloadPackageInput{
			SiteID: contractSite, Versions: []uuid.UUID{fileVersion.ID}, Label: "Blocked Pack",
			ExpiresAt: store.now().Add(24 * time.Hour),
		})
		want(err, ErrEditorialCredentials)
		var pkgCount int
		must(store.db.QueryRowContext(ctx, store.bind("SELECT COUNT(*) FROM download_packages WHERE site_id=?"), store.id(contractSite)).Scan(&pkgCount))
		if pkgCount != 0 {
			t.Fatalf("download package created after revoked session: %d", pkgCount)
		}

		// 9. Types, options
		ic = revokeBeforeProof("c1-typesettings")
		_, err = store.SaveTypeSettings(ic, contractSite, pageTypeID, 0, TypeSettings{PluralLabel: "Blocked Pages"})
		want(err, ErrEditorialCredentials)
		ts, err := store.TypeSettings(ctx, contractSite, pageTypeID)
		must(err)
		if ts.Settings.PluralLabel != "" {
			t.Fatalf("type settings mutated after revoked session: %+v", ts.Settings)
		}

		// 10. Settings
		ic = revokeBeforeProof("c1-permalinks")
		_, err = store.SavePermalinkBases(ic, contractSite, 0, PermalinkBases{CategoryBase: "topics"})
		want(err, ErrEditorialCredentials)
		pb, err := store.ReadPermalinkBases(ctx, contractSite)
		must(err)
		if pb.CategoryBase != "" {
			t.Fatalf("permalink bases mutated after revoked session: %+v", pb)
		}

		// 11. Security
		ic = revokeBeforeProof("c1-iprule")
		_, err = store.AddIPRule(ic, contractSite, admin, netip.MustParsePrefix("203.0.113.10/32"), "block", "blocked", time.Hour)
		want(err, ErrEditorialCredentials)
		ipRules, err := store.IPRules(ctx, contractSite)
		must(err)
		if len(ipRules) != 0 {
			t.Fatalf("IP rule created after revoked session: %d", len(ipRules))
		}

		// 12. Webhooks
		ic = revokeBeforeProof("c1-webhook")
		_, err = store.CreateWebhook(ic, contractSite, OutboundWebhookInput{
			Name: "Blocked Hook", TargetURL: "https://hooks.example.org/receive", Events: []string{"content.published"}, Enabled: true,
		})
		want(err, ErrEditorialCredentials)
		hooks, err := store.ListWebhooks(ctx, contractSite, "")
		must(err)
		if len(hooks.Items) != 0 {
			t.Fatalf("webhook created after revoked session: %d", len(hooks.Items))
		}

		// 13. Operations
		ic = revokeBeforeProof("c1-ops")
		err = store.SetQueuePaused(ic, contractSite, "webhooks", true)
		want(err, ErrEditorialCredentials)
		var paused bool
		qErr := store.db.QueryRowContext(ctx, store.bind("SELECT paused FROM queue_controls WHERE site_id=? AND queue=?"), store.id(contractSite), "webhooks").Scan(&paused)
		if qErr == nil && paused {
			t.Fatal("queue paused after revoked session")
		} else if qErr != nil && !errors.Is(qErr, sql.ErrNoRows) {
			t.Fatal(qErr)
		}

		// 14. Own preferences
		ic = revokeBeforeProof("c1-prefs")
		_, err = store.SaveEditorPreferences(ic, contractSite, admin, 0, EditorPreferences{
			Boxes: map[string]PostBoxLayout{"default": {Collapsed: []string{"seo"}}},
		})
		want(err, ErrEditorialCredentials)
		prefs, err := store.EditorPreferencesOf(ctx, contractSite, admin)
		must(err)
		if prefs.Version != 0 {
			t.Fatalf("editor preferences saved after revoked session: version=%d", prefs.Version)
		}
	})

	// -------------------------------------------------------------------------
	// Case 2: Role or language changed at issuer:before-proof -> ErrEditorialCredentials
	// -------------------------------------------------------------------------
	t.Run("Case2_RoleOrLocaleChanged", func(t *testing.T) {
		defer func() { store.provisionHook = nil }()
		editor, err := store.CreateSiteUser(ctx, contractSite, "issuer-editor-c2", "fixture-verifier", UserGrant{Role: "editor", Locale: "en"}, false)
		must(err)
		_, _, ic := makeSession(editor, "c2-role")
		// Mutate locale directly (leaving the session row intact) to exercise Access.Equal.
		// Use a write without a foreign key to site_users so InnoDB FK shared locks
		// do not block the test hook's synchronous UPDATE on site_users.
		atBeforeProof(func() {
			_, err := competitor.db.ExecContext(ctx, competitor.bind("UPDATE site_user_grant_locales SET locale='fr' WHERE site_id=? AND user_id=? AND ordinal=0"), competitor.id(contractSite), competitor.id(editor))
			must(err)
		})
		_, err = store.SetPatternRedirect(ic, contractSite, contractHost, 0, PatternRedirect{Source: "/c2/*", Target: "/c2-new/*", Status: 301})
		want(err, ErrEditorialCredentials)
		rules, err := store.ListPatternRedirects(ctx, contractSite, contractHost, "", 10)
		must(err)
		if len(rules) != 0 {
			t.Fatal("write committed after locale changed")
		}
	})

	// -------------------------------------------------------------------------
	// Case 3: Custom role loses a capability at issuer:before-proof -> ErrEditorialCredentials
	// -------------------------------------------------------------------------
	t.Run("Case3_CustomRoleNarrowed", func(t *testing.T) {
		defer func() { store.provisionHook = nil }()
		_, err := store.SetSiteRole(ctx, contractSite, "custom:issuer-seo", "Issuer SEO", []string{"content", "seo"}, 0)
		must(err)
		holder, err := store.CreateSiteUser(ctx, contractSite, "issuer-custom-c3", "fixture-verifier", UserGrant{Role: "custom:issuer-seo"}, false)
		must(err)
		_, _, ic := makeSession(holder, "c3-custom")
		atBeforeProof(func() {
			_, err := competitor.SetSiteRole(ctx, contractSite, "custom:issuer-seo", "Issuer SEO", []string{"content"}, 1)
			must(err)
		})
		_, err = store.SetPatternRedirect(ic, contractSite, contractHost, 0, PatternRedirect{Source: "/c3/*", Target: "/c3-new/*", Status: 301})
		want(err, ErrEditorialCredentials)
		rules, err := store.ListPatternRedirects(ctx, contractSite, contractHost, "", 10)
		must(err)
		if len(rules) != 0 {
			t.Fatal("write committed after custom role narrowed")
		}
	})

	// -------------------------------------------------------------------------
	// Case 4: Session expires at issuer:before-proof -> ErrEditorialCredentials
	// -------------------------------------------------------------------------
	t.Run("Case4_SessionExpired", func(t *testing.T) {
		defer func() {
			store.provisionHook = nil
			clock.Store(initial.Unix())
		}()
		_, _, ic := makeSession(admin, "c4-expire")
		atBeforeProof(func() {
			clock.Store(initial.Add(2 * time.Hour).Unix())
		})
		_, err := store.SavePermalinkBases(ic, contractSite, 0, PermalinkBases{TagBase: "labels"})
		want(err, ErrEditorialCredentials)
		pb, err := store.ReadPermalinkBases(ctx, contractSite)
		must(err)
		if pb.TagBase != "" {
			t.Fatal("write committed after session expiry")
		}
	})

	// -------------------------------------------------------------------------
	// Case 5: Removal starts after proof -> waits on FOR SHARE lock, write commits,
	// next write fails with ErrEditorialCredentials.
	// -------------------------------------------------------------------------
	t.Run("Case5_RemovalAfterProofWaitsAndCommits", func(t *testing.T) {
		defer func() { store.provisionHook = nil }()
		auth, _, ic := makeSession(admin, "c5-after-proof")
		entered, release := make(chan struct{}), make(chan struct{})
		var once sync.Once
		store.provisionHook = func(point string) error {
			if point == "issuer:after-proof" {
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
		writeDone := make(chan error, 1)
		go func() {
			_, err := store.SavePermalinkBases(ic, contractSite, 0, PermalinkBases{SearchBase: "find"})
			writeDone <- err
		}()
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		revoked := make(chan error, 1)
		go func() {
			revoked <- competitor.RevokeUserSession(ctx, contractSite, auth.SessionDigest)
		}()
		select {
		case err := <-revoked:
			t.Fatalf("session revocation did not wait for FOR SHARE lock: %v", err)
		case <-time.After(50 * time.Millisecond):
		}
		close(release)
		must(<-writeDone)
		must(<-revoked)
		store.provisionHook = nil

		pb, err := store.ReadPermalinkBases(ctx, contractSite)
		must(err)
		if pb.SearchBase != "find" {
			t.Fatalf("expected committed search base, got %q", pb.SearchBase)
		}
		_, err = store.SavePermalinkBases(ic, contractSite, pb.Version, PermalinkBases{SearchBase: "find2"})
		want(err, ErrEditorialCredentials)
	})

	// -------------------------------------------------------------------------
	// Case 6: Restore epoch changed -> ErrRestoreMaintenance, nothing stored
	// -------------------------------------------------------------------------
	t.Run("Case6_RestoreEpochChanged", func(t *testing.T) {
		defer func() {
			store.provisionHook = nil
			_, _ = competitor.db.ExecContext(ctx, "DELETE FROM "+competitor.restoreTable())
		}()
		_, _, ic := makeSession(admin, "c6-epoch")
		atBeforeProof(func() {
			digest := sha256.Sum256([]byte("c6-restore"))
			_, err := competitor.db.ExecContext(ctx, competitor.bind("INSERT INTO "+competitor.restoreTable()+" (singleton,site_id,cache_epoch,runtime_digest,phase) VALUES (1,?,?,?,'ready')"),
				contractSite.String(), uuid.New().String(), hex.EncodeToString(digest[:]))
			must(err)
		})
		_, err := store.SetPatternRedirect(ic, contractSite, contractHost, 0, PatternRedirect{Source: "/epoch/*", Target: "/epoch-new/*", Status: 301})
		want(err, ErrRestoreMaintenance)
		rules, err := store.ListPatternRedirects(ctx, contractSite, contractHost, "", 10)
		must(err)
		if len(rules) != 0 {
			t.Fatal("write committed after restore epoch changed")
		}
	})

	// -------------------------------------------------------------------------
	// Case 7: Personal key revoked/narrowed, AI connection revoked/narrowed
	// -------------------------------------------------------------------------
	t.Run("Case7_PersonalKeyAndAIConnection", func(t *testing.T) {
		defer func() { store.provisionHook = nil }()
		adminAuth, _, _ := makeSession(admin, "c7-admin-session")

		// 7a: Personal key revoked at issuer:before-proof
		issued, err := store.CreatePersonalKey(ctx, adminAuth, "c7-key-revoke", PersonalKeyPolicy{
			Capabilities: []string{"settings", "seo"},
			ExpiresAt:    store.now().Add(time.Hour),
		})
		must(err)
		keyID1, keyDigest1, err := ParsePersonalKeyCredential(issued.Credential)
		must(err)
		id1, err := store.LookupPersonalKey(ctx, contractSite, keyID1)
		must(err)
		epoch, err := store.RuntimeEpoch(ctx)
		must(err)
		keyAuth1 := EditorialAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: id1.OwnerID, KeyID: keyID1, KeyVersion: id1.Version, KeyDigest: keyDigest1, ExpectedEpoch: epoch}
		icKey1 := WithIssuer(ctx, keyAuth1, id1.Access)
		atBeforeProof(func() {
			_, err := competitor.RevokePersonalKey(ctx, adminAuth, issued.Key.ID, issued.Key.Version)
			must(err)
		})
		_, err = store.CreateWebhook(icKey1, contractSite, OutboundWebhookInput{
			Name: "Key Revoked Hook", TargetURL: "https://hooks.example.org/k1", Events: []string{"content.published"}, Enabled: true,
		})
		want(err, ErrEditorialCredentials)

		// 7b: Personal key policy narrowed at issuer:before-proof
		issued2, err := store.CreatePersonalKey(ctx, adminAuth, "c7-key-narrow", PersonalKeyPolicy{
			Capabilities: []string{"settings", "seo"},
			ExpiresAt:    store.now().Add(time.Hour),
		})
		must(err)
		keyID2, keyDigest2, err := ParsePersonalKeyCredential(issued2.Credential)
		must(err)
		id2, err := store.LookupPersonalKey(ctx, contractSite, keyID2)
		must(err)
		keyAuth2 := EditorialAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: id2.OwnerID, KeyID: keyID2, KeyVersion: id2.Version, KeyDigest: keyDigest2, ExpectedEpoch: epoch}
		icKey2 := WithIssuer(ctx, keyAuth2, id2.Access)
		atBeforeProof(func() {
			_, err := competitor.ReducePersonalKey(ctx, adminAuth, issued2.Key.ID, issued2.Key.Version, PersonalKeyPolicy{
				Capabilities: []string{"settings"},
				ExpiresAt:    issued2.Key.Policy.ExpiresAt,
			})
			must(err)
		})
		_, err = store.CreateWebhook(icKey2, contractSite, OutboundWebhookInput{
			Name: "Key Narrowed Hook", TargetURL: "https://hooks.example.org/k2", Events: []string{"content.published"}, Enabled: true,
		})
		want(err, ErrEditorialCredentials)

		// 7c: AI connection (OAuth) revoked at issuer:before-proof
		_, err = store.SetModule(ctx, builtinmodules.Agents, true)
		must(err)
		mcpCfg, err := store.ConfigureRemoteMCP(ctx, contractSite, 0, true, sha256.Sum256([]byte("c7-mcp-cfg")))
		must(err)
		f := agentFixture{config: mcpCfg, client: "c7-agent"}

		p1, b1 := f.pending(t, ctx, store, "settings seo")
		code1, err := f.approve(ctx, store, adminAuth, p1, b1, "settings", "seo")
		must(err)
		tok1, _, err := f.exchange(ctx, store, p1, code1)
		must(err)
		ag1, err := store.ReadAgentSession(ctx, tok1)
		must(err)
		agAuth1 := EditorialAuthority{Kind: EditorialOAuth, SiteID: contractSite, ActorID: ag1.ActorID, OAuth: tok1, ExpectedEpoch: ag1.Epoch}
		icAg1 := WithIssuer(ctx, agAuth1, ag1.Access)
		atBeforeProof(func() {
			must(competitor.RevokeAgentConnection(ctx, adminAuth, ag1.ConnectionID))
		})
		_, err = store.CreateWebhook(icAg1, contractSite, OutboundWebhookInput{
			Name: "Agent Revoked Hook", TargetURL: "https://hooks.example.org/a1", Events: []string{"content.published"}, Enabled: true,
		})
		want(err, ErrEditorialCredentials)

		// 7d: AI connection scope narrowed via owner's custom role losing a capability
		_, err = store.SetSiteRole(ctx, contractSite, "custom:c7-agent-role", "Agent Role", []string{"agents", "settings", "seo"}, 0)
		must(err)
		agUser, err := store.CreateSiteUser(ctx, contractSite, "issuer-c7-agent-owner", "fixture-verifier", UserGrant{Role: "custom:c7-agent-role"}, false)
		must(err)
		agOwnerAuth, _, _ := makeSession(agUser, "c7-agent-owner-sess")
		p2, b2 := f.pending(t, ctx, store, "settings seo")
		code2, err := f.approve(ctx, store, agOwnerAuth, p2, b2, "settings", "seo")
		must(err)
		tok2, _, err := f.exchange(ctx, store, p2, code2)
		must(err)
		ag2, err := store.ReadAgentSession(ctx, tok2)
		must(err)
		agAuth2 := EditorialAuthority{Kind: EditorialOAuth, SiteID: contractSite, ActorID: ag2.ActorID, OAuth: tok2, ExpectedEpoch: ag2.Epoch}
		icAg2 := WithIssuer(ctx, agAuth2, ag2.Access)
		atBeforeProof(func() {
			_, err := competitor.SetSiteRole(ctx, contractSite, "custom:c7-agent-role", "Agent Role", []string{"agents", "settings"}, 1)
			must(err)
		})
		_, err = store.CreateWebhook(icAg2, contractSite, OutboundWebhookInput{
			Name: "Agent Narrowed Hook", TargetURL: "https://hooks.example.org/a2", Events: []string{"content.published"}, Enabled: true,
		})
		want(err, ErrEditorialCredentials)

		hooks, err := store.ListWebhooks(ctx, contractSite, "")
		must(err)
		if len(hooks.Items) != 0 {
			t.Fatalf("unexpected hooks created in Case 7: %d", len(hooks.Items))
		}
	})

	// -------------------------------------------------------------------------
	// Case 8: Special Case B — own password change, own TOTP, ending other sessions
	// -------------------------------------------------------------------------
	t.Run("Case8_SelfRevokingAccountActions", func(t *testing.T) {
		defer func() { store.provisionHook = nil }()
		u, err := store.CreateSiteUser(ctx, contractSite, "issuer-self-c8", "fixture-verifier", UserGrant{Role: "editor"}, false)
		must(err)

		// End other sessions keeps current session alive.
		authKeep, _, icKeep := makeSession(u, "c8-keep")
		authOther, _, _ := makeSession(u, "c8-other")
		removed, err := store.RevokeOtherUserSessions(icKeep, contractSite, u, authKeep.SessionDigest)
		must(err)
		if removed != 1 {
			t.Fatalf("expected 1 other session removed, got %d", removed)
		}
		// Other session is gone, kept session still works.
		_, err = store.SaveEditorPreferences(WithIssuer(ctx, authOther, UserGrant{Role: "editor"}.Access()), contractSite, u, 0, EditorPreferences{})
		want(err, ErrEditorialCredentials)
		_, err = store.SaveEditorPreferences(icKeep, contractSite, u, 0, EditorPreferences{
			Boxes: map[string]PostBoxLayout{"default": {Opened: []string{"meta"}}},
		})
		must(err)

		// Own password change succeeds once and ends the session.
		cur := readUser(u)
		must(store.ReplaceSiteUserPassword(icKeep, contractSite, u, cur.Version, "new-verifier"))
		_, err = store.SaveEditorPreferences(icKeep, contractSite, u, 1, EditorPreferences{})
		want(err, ErrEditorialCredentials)

		// Own second factor enable + disable succeed with fresh sessions.
		_, _, icTOTP := makeSession(u, "c8-totp-enable")
		cur = readUser(u)
		codes := make([][32]byte, RecoveryCodeCount)
		for i := range codes {
			codes[i] = sha256.Sum256([]byte{byte(i + 1), 'r', 'e', 'c'})
		}
		must(store.EnableUserTOTP(icTOTP, contractSite, u, cur.Version, []byte("sealed-secret"), 1, codes))
		_, err = store.SaveEditorPreferences(icTOTP, contractSite, u, 1, EditorPreferences{})
		want(err, ErrEditorialCredentials)

		// After enabling TOTP, a new session requires CreateUserSessionWithTOTP.
		cur = readUser(u)
		disableDigest := sha256.Sum256([]byte("c8-totp-disable"))
		must(store.CreateUserSessionWithTOTP(ctx, contractSite, u, cur.Version, disableDigest, store.now().Add(time.Hour), 2))
		liveDisable, err := store.UserForSession(ctx, contractSite, disableDigest, store.now())
		must(err)
		epoch, err := store.RuntimeEpoch(ctx)
		must(err)
		disableAuth := EditorialAuthority{Kind: EditorialSession, SiteID: contractSite, ActorID: u, SessionDigest: disableDigest, ExpectedEpoch: epoch}
		icDisable := WithIssuer(ctx, disableAuth, liveDisable.UserGrant.Access())
		must(store.DisableUserTOTPWithCode(icDisable, contractSite, u, cur.Version, 3))
		_, err = store.SaveEditorPreferences(icDisable, contractSite, u, 1, EditorPreferences{})
		want(err, ErrEditorialCredentials)
	})

	// -------------------------------------------------------------------------
	// Case 9: Admin changes another account, own role, and own custom role
	// -------------------------------------------------------------------------
	t.Run("Case9_AdminGrantAndOwnRoleChanges", func(t *testing.T) {
		defer func() { store.provisionHook = nil }()
		target, err := store.CreateSiteUser(ctx, contractSite, "issuer-target-c9", "fixture-verifier", UserGrant{Role: "editor"}, false)
		must(err)
		mgr, err := store.CreateSiteUser(ctx, contractSite, "issuer-mgr-c9", "fixture-verifier", UserGrant{Role: "admin"}, false)
		must(err)
		mgrAuth, _, icMgr := makeSession(mgr, "c9-mgr")

		// Changing another account succeeds and keeps manager's session alive.
		tUser := readUser(target)
		_, err = store.SetDeskSiteUserGrant(icMgr, mgrAuth, target, tUser.Version, UserGrant{Role: "translator", Locale: "en"})
		must(err)

		// Changing own role succeeds once, then own session is gone.
		mUser := readUser(mgr)
		_, err = store.SetDeskSiteUserGrant(icMgr, mgrAuth, mgr, mUser.Version, UserGrant{Role: "editor"})
		must(err)
		_, err = store.SaveEditorPreferences(icMgr, contractSite, mgr, 0, EditorPreferences{})
		want(err, ErrEditorialCredentials)

		// Custom role holder editing own custom role succeeds once, then session is gone.
		_, err = store.SetSiteRole(ctx, contractSite, "custom:c9-own-role", "Own Role", []string{"users", "content"}, 0)
		must(err)
		roleHolder, err := store.CreateSiteUser(ctx, contractSite, "issuer-role-holder-c9", "fixture-verifier", UserGrant{Role: "custom:c9-own-role"}, false)
		must(err)
		_, _, icRoleHolder := makeSession(roleHolder, "c9-role-holder")
		_, signedOut, err := store.UpdateManagedSiteRole(icRoleHolder, contractSite, roleHolder, "custom:c9-own-role", "Own Role", []string{"users"}, 1)
		must(err)
		if signedOut != 1 {
			t.Fatalf("expected 1 holder signed out, got %d", signedOut)
		}
		_, err = store.SaveEditorPreferences(icRoleHolder, contractSite, roleHolder, 0, EditorPreferences{})
		want(err, ErrEditorialCredentials)
	})

	// -------------------------------------------------------------------------
	// Case 10: CLI and worker without issuer work as before
	// -------------------------------------------------------------------------
	t.Run("Case10_WithoutIssuerCLIAndWorker", func(t *testing.T) {
		defer func() { store.provisionHook = nil }()
		rule, err := store.SetPatternRedirect(ctx, contractSite, contractHost, 0, PatternRedirect{
			Source: "/cli/*", Target: "/cli-new/*", Status: 301,
		})
		must(err)
		if rule.Version != 1 {
			t.Fatalf("expected version 1, got %d", rule.Version)
		}
		must(store.RemovePatternRedirect(ctx, contractSite, contractHost, "/cli/*", rule.Version))
	})

	// -------------------------------------------------------------------------
	// Case 11: Two administrators change each other concurrently — one wins,
	// the other gets conflict or ErrEditorialCredentials, no hang.
	// -------------------------------------------------------------------------
	t.Run("Case11_TwoAdminsChangeEachOtherConcurrently", func(t *testing.T) {
		defer func() { store.provisionHook = nil }()
		// Keep a third admin so neither demotion hits ErrLastAdministrator.
		_, err := store.CreateSiteUser(ctx, contractSite, "issuer-admin-anchor", "fixture-verifier", UserGrant{Role: "admin"}, false)
		must(err)
		a1Auth, _, ic1 := makeSession(admin, "c11-a1")
		a2Auth, _, ic2 := makeSession(admin2, "c11-a2")
		u1 := readUser(admin)
		u2 := readUser(admin2)

		start := make(chan struct{})
		done := make(chan error, 2)
		go func() {
			<-start
			_, err := store.SetDeskSiteUserGrant(ic1, a1Auth, admin2, u2.Version, UserGrant{Role: "editor"})
			done <- err
		}()
		go func() {
			<-start
			_, err := competitor.SetDeskSiteUserGrant(ic2, a2Auth, admin, u1.Version, UserGrant{Role: "editor"})
			done <- err
		}()
		close(start)

		wins, rejected := 0, 0
		for range 2 {
			select {
			case err := <-done:
				switch {
				case err == nil:
					wins++
				case errors.Is(err, ErrEditorialCredentials), errors.Is(err, ErrConflict):
					rejected++
				default:
					t.Fatalf("unexpected concurrent admin error: %v", err)
				}
			case <-time.After(15 * time.Second):
				t.Fatal("concurrent mutual admin demotion hung")
			}
		}
		if wins != 1 || rejected != 1 {
			t.Fatalf("expected 1 win and 1 conflict/credentials refusal, got wins=%d rejected=%d", wins, rejected)
		}
	})
}
