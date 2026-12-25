package storage

import (
	"crypto/sha256"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func managedTestSession(t *testing.T, store *Store, site, actor uuid.UUID) EditorialAuthority {
	t.Helper()
	a := EditorialAuthority{Kind: EditorialSession, SiteID: site, ActorID: actor, SessionDigest: sha256.Sum256(actor[:])}
	if err := store.CreateUserSession(t.Context(), site, actor, 1, a.SessionDigest, store.now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestManagedSiteUserContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	now := time.Unix(1_800_000_000, 654321000).UTC()
	store.now = func() time.Time { return now }
	site, otherSite := uuid.New(), uuid.New()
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
	create := func(siteID uuid.UUID, name, role string, bootstrap bool) uuid.UUID {
		t.Helper()
		id, err := store.CreateSiteUser(ctx, siteID, name, "fixture-verifier", UserGrant{Role: role}, bootstrap)
		must(err)
		return id
	}
	admin := create(site, "operator", "admin", true)
	secondAdmin := create(site, "second-operator", "admin", false)
	editor := create(site, "editor_test", "editor", false)
	otherEditor := create(site, "editor-other", "editor", false)
	for _, id := range []uuid.UUID{editor, otherEditor} {
		_, err := store.SaveStaffDisplayName(ctx, site, id, 0, "Олена Петренко")
		must(err)
	}
	find := func(q, after string, want uuid.UUID) {
		t.Helper()
		found, err := store.QueryManagedSiteUsers(ctx, site, admin, ManagedUserQuery{Search: q, After: after}, 1)
		must(err)
		if want == uuid.Nil && len(found) == 0 {
			return
		}
		if len(found) != 1 || found[0].UserID != want || found[0].DisplayName != "Олена Петренко" {
			t.Fatalf("search %q: %+v", q, found)
		}
	}
	find("петренко", "", otherEditor)
	find("Петренко", "editor-other", editor)
	find("_test", "", editor)
	find("absent", "", uuid.Nil)
	foreign := create(otherSite, "editor_test", "admin", true)
	seeded, err := store.SiteUserCredential(ctx, site, "editor_test")
	must(err)
	history, err := store.ManagedUserGrantHistory(ctx, site, admin, editor, 0, 101)
	must(err)
	if len(history) != 0 {
		t.Fatal("accounts created without a grant change have history")
	}
	users, err := store.ListManagedSiteUsers(ctx, site, admin, "", "EDITOR", 1)
	must(err)
	if len(users) != 1 || users[0].Username != "editor-other" {
		t.Fatalf("first page = %+v", users)
	}
	users, err = store.ListManagedSiteUsers(ctx, site, admin, users[0].Username, "editor", 1)
	must(err)
	if len(users) != 1 || users[0].UserID != editor {
		t.Fatalf("second page = %+v", users)
	}
	users, err = store.ListManagedSiteUsers(ctx, site, admin, "", "editor_", 101)
	must(err)
	if len(users) != 1 || users[0].UserID != editor {
		t.Fatalf("literal prefix = %+v", users)
	}
	users, err = store.ListManagedSiteUsers(ctx, site, admin, "", "editor ", 101)
	must(err)
	if len(users) != 0 {
		t.Fatalf("space prefix = %+v", users)
	}
	_, err = store.ListManagedSiteUsers(ctx, site, foreign, "", "", 1)
	want(err, ErrForbidden)
	_, err = store.SetManagedSiteUserGrant(ctx, site, admin, foreign, 1, UserGrant{Role: "editor"})
	want(err, ErrNotFound)
	_, err = store.SetManagedSiteUserGrant(ctx, site, editor, admin, 1, UserGrant{Role: "editor"})
	want(err, ErrForbidden)
	_, err = store.SetManagedSiteUserGrant(ctx, site, admin, editor, seeded.Version, UserGrant{Role: "custom:missing"})
	want(err, ErrInvalid)
	credential := [32]byte{71}
	must(store.CreateUserSession(ctx, site, editor, seeded.Version, credential, now.Add(time.Hour)))
	readGeneration := func() int64 {
		t.Helper()
		var value int64
		must(store.db.QueryRowContext(ctx, store.bind(`SELECT generation FROM dependency_generations WHERE site_id=? AND scope='access' AND scope_key=''`), store.id(site)).Scan(&value))
		return value
	}
	baseline := readGeneration()
	unchanged, err := store.SetManagedSiteUserGrant(ctx, site, admin, editor, seeded.Version, UserGrant{Role: "editor"})
	must(err)
	if unchanged.Version != seeded.Version || readGeneration() != baseline {
		t.Fatal("no-op advanced the account or access generation")
	}
	_, err = store.UserForSession(ctx, site, credential, now)
	must(err)
	translator := UserGrant{Role: "translator", Locale: "UK"}
	updated, err := store.SetManagedSiteUserGrant(ctx, site, admin, editor, seeded.Version, translator)
	must(err)
	if updated.Locale != "uk" || updated.Role != "translator" || updated.Version != seeded.Version+1 || readGeneration() != baseline+1 {
		t.Fatalf("grant change = %+v", updated)
	}
	_, err = store.UserForSession(ctx, site, credential, now)
	want(err, ErrNotFound)
	_, err = store.SetManagedSiteUserGrant(ctx, site, admin, editor, seeded.Version, translator)
	want(err, ErrConflict)
	publisher := UserGrant{Role: "publisher"}
	promoted, err := store.SetManagedSiteUserGrant(ctx, site, admin, editor, updated.Version, publisher)
	must(err)
	history, err = store.ManagedUserGrantHistory(ctx, site, admin, editor, 0, 1)
	must(err)
	if len(history) != 1 || history[0].Version != promoted.Version || history[0].ActorID != admin || !history[0].ChangedAt.Equal(now) ||
		history[0].Before.Role != "translator" || history[0].Before.Locale != "uk" || history[0].After.Role != publisher.Role || history[0].After.Locale != publisher.Locale {
		t.Fatalf("latest history = %+v", history)
	}
	history, err = store.ManagedUserGrantHistory(ctx, site, admin, editor, history[0].Version, 101)
	must(err)
	if len(history) != 1 || history[0].Version != updated.Version {
		t.Fatalf("older history = %+v", history)
	}
	_, err = store.ManagedUserGrantHistory(ctx, site, foreign, editor, 0, 1)
	want(err, ErrForbidden)
	_, err = store.EraseSiteAccount(ctx, site, editor)
	must(err)
	var retained int
	must(store.db.QueryRowContext(ctx, store.bind(`SELECT COUNT(*) FROM site_user_grant_changes WHERE site_id=? AND user_id=?`), store.id(site), store.id(editor)).Scan(&retained))
	if retained != 2 {
		t.Fatalf("erasure left %d grant changes", retained)
	}
	_, err = store.ManagedUserGrantHistory(ctx, site, admin, editor, 0, 1)
	want(err, ErrNotFound)
	_, err = store.SetManagedSiteUserGrant(ctx, site, admin, editor, promoted.Version, translator)
	want(err, ErrNotFound)

	// Simultaneous self-demotions must leave exactly one unrestricted administrator.
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, operator := range []uuid.UUID{admin, secondAdmin} {
		go func() {
			<-start
			_, err := store.SetManagedSiteUserGrant(ctx, site, operator, operator, 1, UserGrant{Role: "editor"})
			results <- err
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first != nil {
		first, second = second, first
	}
	must(first)
	want(second, ErrLastAdministrator)
	// Role views, counts, one account and accounts added by an operator.
	viewSite := uuid.New()
	viewAdmin := create(viewSite, "view-admin", "admin", true)
	viewEditor := create(viewSite, "view-editor", "editor", false)
	adminSession := managedTestSession(t, store, viewSite, viewAdmin)
	editorSession := managedTestSession(t, store, viewSite, viewEditor)
	_, err = store.SetSiteRole(ctx, viewSite, "custom:reader", "Reader", []string{"seo"}, 0)
	must(err)
	_, err = store.CreateManagedSiteUser(ctx, editorSession, "blocked", "fixture-verifier", UserGrant{Role: "editor"})
	want(err, ErrForbidden)
	_, err = store.CreateManagedSiteUser(ctx, adminSession, "Upper", "fixture-verifier", UserGrant{Role: "editor"})
	want(err, ErrInvalid)
	_, err = store.CreateManagedSiteUser(ctx, adminSession, "missing-role", "fixture-verifier", UserGrant{Role: "custom:missing"})
	want(err, ErrInvalid)
	_, err = store.CreateManagedSiteUser(ctx, adminSession, "scoped-admin", "fixture-verifier", UserGrant{Role: "admin", Locale: "uk"})
	want(err, ErrInvalid)
	_, err = store.CreateManagedSiteUser(ctx, adminSession, "view-editor", "fixture-verifier", UserGrant{Role: "editor"})
	want(err, ErrConflict)
	reader, err := store.CreateManagedSiteUser(ctx, adminSession, "reader", "fixture-verifier", UserGrant{Role: "custom:reader", Locale: "UK"})
	must(err)
	if reader.Username != "reader" || reader.Role != "custom:reader" || reader.Locale != "uk" || reader.Version != 1 {
		t.Fatalf("created account = %+v", reader)
	}
	if credential, err := store.SiteUserCredential(ctx, viewSite, "reader"); err != nil || credential.UserID != reader.UserID || credential.Verifier != "fixture-verifier" {
		t.Fatalf("created credential = %+v, %v", credential, err)
	}
	counts, err := store.ManagedSiteUserCounts(ctx, viewSite, viewAdmin)
	must(err)
	if len(counts) != 3 || counts[0] != (ManagedRoleCount{"admin", 1}) || counts[1] != (ManagedRoleCount{"custom:reader", 1}) || counts[2] != (ManagedRoleCount{"editor", 1}) {
		t.Fatalf("counts = %+v", counts)
	}
	_, err = store.ManagedSiteUserCounts(ctx, viewSite, viewEditor)
	want(err, ErrForbidden)
	users, err = store.QueryManagedSiteUsers(ctx, viewSite, viewAdmin, ManagedUserQuery{Role: "custom:reader"}, 101)
	must(err)
	if len(users) != 1 || users[0].UserID != reader.UserID || users[0].Authenticator || users[0].LinkedSignIn {
		t.Fatalf("custom role view = %+v", users)
	}
	_, err = store.QueryManagedSiteUsers(ctx, viewSite, viewAdmin, ManagedUserQuery{Role: "owner"}, 101)
	want(err, ErrInvalid)
	must(store.EnableUserTOTP(ctx, viewSite, viewEditor, 1, []byte("sealed fixture"), 1, testRecoveryCodes(1)))
	must(store.LinkFederatedIdentity(ctx, viewSite, viewEditor, "https://idp.example", "view-editor"))
	one, err := store.ReadManagedSiteUser(ctx, viewSite, viewAdmin, viewEditor)
	must(err)
	if one.Username != "view-editor" || one.Role != "editor" || one.Version != 2 || !one.Authenticator || !one.LinkedSignIn {
		t.Fatalf("single account = %+v", one)
	}
	_, err = store.ReadManagedSiteUser(ctx, viewSite, viewAdmin, admin)
	want(err, ErrNotFound)
	_, err = store.ReadManagedSiteUser(ctx, viewSite, viewEditor, viewAdmin)
	want(err, ErrForbidden)
}
