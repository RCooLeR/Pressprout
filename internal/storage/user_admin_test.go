package storage

import (
	"errors"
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
		_, err = store.db.ExecContext(ctx, string(statement))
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
}
