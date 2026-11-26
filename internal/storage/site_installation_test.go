package storage

import (
	"errors"
	"testing"

	"github.com/google/uuid"
)

func TestSiteInstallationContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	expect := func(err, want error) {
		t.Helper()
		if !errors.Is(err, want) {
			t.Fatalf("expected %v, got %v", want, err)
		}
	}
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := store.db.ExecContext(ctx, store.bind(query), args...)
		must(err)
	}
	count := func(query string, want int) {
		t.Helper()
		var got int
		must(store.db.QueryRowContext(ctx, query).Scan(&got))
		if got != want {
			t.Fatalf("%s returned %d, want %d", query, got, want)
		}
	}

	migrateUpgradeFixture(t, ctx, engine, dsn, 162)
	_, err := store.InstalledSite(ctx)
	expect(err, ErrNotFound)
	must(store.CheckSiteInstallTarget(ctx))
	foreignSite := uuid.New()
	exec("INSERT INTO site_seo_settings(site_id,version,definition) VALUES (?,1,'{}')", store.id(foreignSite))
	expect(store.CheckSiteInstallTarget(ctx), ErrSiteInstallOccupied)
	// InstallSite checks readiness before checking whether a site is occupied.
	// Finish the data upgrades so the legacy row is what prevents installation.
	must(Migrate(ctx, engine, dsn))
	expect(store.CheckSiteInstallTarget(ctx), ErrSiteInstallOccupied)
	_, err = store.InstallSite(ctx, "unwanted", "fixture")
	expect(err, ErrSiteInstallOccupied)
	_, err = store.InstalledSite(ctx)
	expect(err, ErrNotFound)
	exec("DELETE FROM site_seo_settings WHERE site_id=?", store.id(foreignSite))

	exec("INSERT INTO dependency_generations(site_id,scope,scope_key,generation) VALUES (?,'access','',1)", store.id(foreignSite))
	expect(store.CheckSiteInstallTarget(ctx), ErrSiteInstallOccupied)
	exec("DELETE FROM dependency_generations WHERE site_id=?", store.id(foreignSite))
	must(store.CheckSiteInstallTarget(ctx))

	hookFailure := errors.New("failed to provision second type")
	verified := 0
	failing, err := Open(ctx, engine, dsn, WithProvisionHook(func(point string) error {
		if point == "provision.verified" {
			verified++
			if verified == 2 {
				return hookFailure
			}
		}
		return nil
	}))
	must(err)
	defer failing.Close()
	_, err = failing.InstallSite(ctx, "rolled-back", "fixture")
	expect(err, hookFailure)
	count("SELECT COUNT(*) FROM content_types", 0)
	count("SELECT COUNT(*) FROM schema_versions", 0)
	count("SELECT COUNT(*) FROM site_users", 0)
	count("SELECT COUNT(*) FROM dependency_generations", 0)
	_, err = store.InstalledSite(ctx)
	expect(err, ErrNotFound)

	type outcome struct {
		InstalledSite
		err error
	}
	start := make(chan struct{})
	outcomes := make(chan outcome, 2)
	for _, username := range []string{"initial-one", "initial-two"} {
		go func() {
			<-start
			site, err := store.InstallSite(ctx, username, "fixture-"+username)
			outcomes <- outcome{site, err}
		}()
	}
	close(start)
	first, second := <-outcomes, <-outcomes
	must(first.err)
	must(second.err)
	site := first.InstalledSite
	if site != second.InstalledSite || site.SiteID == uuid.Nil || site.HostID == uuid.Nil || site.PostTypeID == site.PageTypeID {
		t.Fatal("concurrent installs returned inconsistent identities")
	}
	count("SELECT COUNT(*) FROM site_users", 1)
	count("SELECT COUNT(*) FROM dependency_generations WHERE scope='access' AND generation=1", 1)
	count("SELECT COUNT(*) FROM content_types", 2)
	for _, want := range []struct {
		id         uuid.UUID
		key, label string
	}{{site.PostTypeID, "post", "Post"}, {site.PageTypeID, "page", "Page"}} {
		state, err := store.TypeSchemaStatus(ctx, site.SiteID, want.id)
		must(err)
		if state.Definition.Namespace != "core" || state.Definition.Key != want.key || state.Definition.Label != want.label || len(state.Definition.Fields) != 0 {
			t.Fatalf("incorrect installed type: %+v", state)
		}
	}
	var username string
	must(store.db.QueryRowContext(ctx, "SELECT username FROM site_users WHERE role='admin'").Scan(&username))
	previous, err := store.SiteUserCredential(ctx, site.SiteID, username)
	must(err)
	exec("UPDATE content_types SET label='Edited' WHERE type_id=?", store.id(site.PostTypeID))
	must(store.ChangeSiteUserGrant(ctx, site.SiteID, username, UserGrant{Role: "editor"}))
	replay, err := store.InstallSite(ctx, username, "replacement")
	must(err)
	if replay != site {
		t.Fatal("installer replay changed site identity")
	}
	current, err := store.SiteUserCredential(ctx, site.SiteID, username)
	must(err)
	if current.Verifier != previous.Verifier || current.UserID != previous.UserID {
		t.Fatal("installer replay replaced the existing account")
	}
	count("SELECT COUNT(*) FROM site_users WHERE role='editor'", 1)
	count("SELECT COUNT(*) FROM content_types WHERE label='Edited'", 1)
	_, err = store.EraseSiteAccount(ctx, site.SiteID, previous.UserID)
	must(err)
	replay, err = store.InstallSite(ctx, "new-user", "fixture")
	must(err)
	if replay != site {
		t.Fatal("installer replay after erasure changed the receipt")
	}
	count("SELECT COUNT(*) FROM site_users WHERE username IS NOT NULL", 0)

	exec("INSERT INTO "+store.restoreTable()+"(singleton,site_id,cache_epoch,runtime_digest,phase) VALUES(1,?,?,?,'restoring')",
		site.SiteID.String(), uuid.NewString(), "fixture")
	expect(store.CheckSiteInstallTarget(ctx), ErrRestoreMaintenance)
	_, err = store.InstalledSite(ctx)
	expect(err, ErrRestoreMaintenance)
	_, err = store.InstallSite(ctx, "new-user", "fixture")
	expect(err, ErrRestoreMaintenance)
	exec("UPDATE " + store.restoreTable() + " SET phase='ready' WHERE singleton=1")
	must(store.CheckSiteInstallTarget(ctx))
	replay, err = store.InstallSite(ctx, "new-user", "fixture")
	must(err)
	if replay != site {
		t.Fatal("restored installer receipt was not replayed")
	}
}
