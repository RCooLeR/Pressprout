package storage

import (
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestManagedSiteUserContract(t *testing.T) {
	ctx, store, engine, _ := contractStore(t, false)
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
	family := "mysql"
	if engine == PostgreSQL {
		family = "postgres"
	}
	migrate := func(direction string) error {
		t.Helper()
		statement, err := coreMigrations.ReadFile("migrations/" + family + "/000151_site_user_grant_changes." + direction + ".sql")
		must(err)
		if family == "mysql" && direction == "down" {
			return (mysqlMigrationDriver{db: store.db, ctx: ctx}).dropEmptyManagedTable("site_user_grant_changes", "retained site user grant changes require a verified pre-update backup")
		}
		if _, err = store.db.ExecContext(ctx, string(statement)); err != nil || direction == "down" {
			return err
		}
		// The table is current again only with the first-grant check of 000232.
		source, err := newCoreMigrationSource(engine)
		must(err)
		defer source.Close()
		script, _, err := source.ReadUp(239)
		must(err)
		defer script.Close()
		relaxed, err := io.ReadAll(script)
		must(err)
		_, err = store.db.ExecContext(ctx, string(relaxed))
		return err
	}
	must(migrate("down"))
	admin := create(site, "operator", "admin", true)
	secondAdmin := create(site, "second-operator", "admin", false)
	editor := create(site, "editor_test", "editor", false)
	_ = create(site, "editor-other", "editor", false)
	foreign := create(otherSite, "editor_test", "admin", true)
	legacy, err := store.SiteUserCredential(ctx, site, "editor_test")
	must(err)
	must(migrate("up"))
	readback, err := store.SiteUserCredential(ctx, site, "editor_test")
	must(err)
	if readback != legacy {
		t.Fatal("schema upgrade changed the seeded account")
	}
	history, err := store.ManagedUserGrantHistory(ctx, site, admin, editor, 0, 101)
	must(err)
	if len(history) != 0 {
		t.Fatal("schema upgrade invented earlier grant changes")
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
	_, err = store.SetManagedSiteUserGrant(ctx, site, admin, editor, legacy.Version, UserGrant{Role: "custom:missing"})
	want(err, ErrInvalid)
	_, err = store.SetManagedSiteUserGrant(ctx, site, admin, editor, legacy.Version, UserGrant{Role: "editor", ObjectID: uuid.New()})
	want(err, ErrInvalid)
	credential := [32]byte{71}
	must(store.CreateUserSession(ctx, site, editor, legacy.Version, credential, now.Add(time.Hour)))
	readGeneration := func() int64 {
		t.Helper()
		var value int64
		must(store.db.QueryRowContext(ctx, store.bind(`SELECT generation FROM dependency_generations WHERE site_id=? AND scope='access' AND scope_key=''`), store.id(site)).Scan(&value))
		return value
	}
	baseline := readGeneration()
	unchanged, err := store.SetManagedSiteUserGrant(ctx, site, admin, editor, legacy.Version, UserGrant{Role: "editor"})
	must(err)
	if unchanged.Version != legacy.Version || readGeneration() != baseline {
		t.Fatal("no-op advanced the account or access generation")
	}
	_, err = store.UserForSession(ctx, site, credential, now)
	must(err)
	translator := UserGrant{Role: "translator", Locale: "UK"}
	updated, err := store.SetManagedSiteUserGrant(ctx, site, admin, editor, legacy.Version, translator)
	must(err)
	if updated.Locale != "uk" || updated.Role != "translator" || updated.Version != legacy.Version+1 || readGeneration() != baseline+1 {
		t.Fatalf("grant change = %+v", updated)
	}
	_, err = store.UserForSession(ctx, site, credential, now)
	want(err, ErrNotFound)
	_, err = store.SetManagedSiteUserGrant(ctx, site, admin, editor, legacy.Version, translator)
	want(err, ErrConflict)
	publisher := UserGrant{Role: "publisher"}
	promoted, err := store.SetManagedSiteUserGrant(ctx, site, admin, editor, updated.Version, publisher)
	must(err)
	history, err = store.ManagedUserGrantHistory(ctx, site, admin, editor, 0, 1)
	must(err)
	if len(history) != 1 || history[0].Version != promoted.Version || history[0].ActorID != admin || !history[0].ChangedAt.Equal(now) ||
		history[0].Before != (UserGrant{Role: "translator", Locale: "uk"}) || history[0].After != publisher {
		t.Fatalf("latest history = %+v", history)
	}
	history, err = store.ManagedUserGrantHistory(ctx, site, admin, editor, history[0].Version, 101)
	must(err)
	if len(history) != 1 || history[0].Version != updated.Version {
		t.Fatalf("older history = %+v", history)
	}
	_, err = store.ManagedUserGrantHistory(ctx, site, foreign, editor, 0, 1)
	want(err, ErrForbidden)
	if err = migrate("down"); err == nil || !strings.Contains(err.Error(), "verified pre-update backup") {
		t.Fatalf("populated downgrade = %v", err)
	}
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
	_, err = store.SetSiteRole(ctx, viewSite, "custom:reader", "Reader", []string{"content.read_draft"}, 0)
	must(err)
	_, err = store.CreateManagedSiteUser(ctx, viewSite, viewEditor, "blocked", "fixture-verifier", UserGrant{Role: "editor"})
	want(err, ErrForbidden)
	_, err = store.CreateManagedSiteUser(ctx, viewSite, viewAdmin, "Upper", "fixture-verifier", UserGrant{Role: "editor"})
	want(err, ErrInvalid)
	_, err = store.CreateManagedSiteUser(ctx, viewSite, viewAdmin, "missing-role", "fixture-verifier", UserGrant{Role: "custom:missing"})
	want(err, ErrInvalid)
	_, err = store.CreateManagedSiteUser(ctx, viewSite, viewAdmin, "scoped-admin", "fixture-verifier", UserGrant{Role: "admin", Locale: "uk"})
	want(err, ErrInvalid)
	_, err = store.CreateManagedSiteUser(ctx, viewSite, viewAdmin, "view-editor", "fixture-verifier", UserGrant{Role: "editor"})
	want(err, ErrConflict)
	reader, err := store.CreateManagedSiteUser(ctx, viewSite, viewAdmin, "reader", "fixture-verifier", UserGrant{Role: "custom:reader", Locale: "UK"})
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
