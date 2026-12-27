package storage

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

// The server commits a step before the journal knows about it. A process that stops in between has
// to be able to start again: every step runs a second time here, alone, on a site with content. The
// repeated step may change nothing, and a table that something else changed must stop the upgrade.
func TestMySQLMigrationStepRetryContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	if engine == PostgreSQL {
		t.Skip("PostgreSQL commits a step together with its journal entry")
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	installed, err := store.InstallSite(ctx, "retry-owner", "fixture-verifier", builtinmodules.Defaults())
	must(err)
	site, host := installed.SiteID, installed.HostID
	actor, err := store.CreateSiteUser(ctx, site, "retry-admin", "fixture-verifier", UserGrant{Role: "admin"}, false)
	must(err)
	for _, name := range []string{"retry-translator", "retry-translator-two"} {
		_, err = store.CreateSiteUser(ctx, site, name, "fixture-verifier", UserGrant{Role: "translator", Locale: "en"}, false)
		must(err)
	}
	for i := range 3 {
		draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: installed.PostTypeID, OwnerID: actor, EditorID: actor,
			Locale: "en", Title: fmt.Sprint("Post ", i), Slug: fmt.Sprint("post-", i), Body: []byte("[]")})
		must(err)
		change := PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version}
		_, err = store.Publish(ctx, PublishInput{PublicationChange: change, HostID: host, Revision: draft.Revision, Path: fmt.Sprint("/post-", i), Visibility: "public"})
		must(err)
		switch i {
		case 0:
			_, err = store.SaveNavigationMenu(ctx, site, actor, "en", "primary", 0, []NavigationEntry{{Label: "Post", ContentID: &draft.ContentID}})
			must(err)
		case 1:
			status, err := store.ContentStatus(ctx, site, draft.ContentID)
			must(err)
			change.ExpectedVersion = status.Version
			must(store.Unpublish(ctx, change))
		}
	}
	_, err = store.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: site, Kind: "tag", Locale: "en", Label: "Retry", Slug: "retry"})
	must(err)
	_, err = store.RegisterPrivateFileVersion(ctx, site, PrivateFileVersion{Checksum: strings.Repeat("ab", 32), Size: 9, ContentType: "image/png", Name: "retry.png"})
	must(err)

	const start = 364
	must(runDownRange(ctx, engine, dsn, coreSchemaVersion, start))
	db, err := openPool(engine, dsn, true)
	must(err)
	defer db.Close()
	driver, err := newCoreMigrationDriver(ctx, db, engine, DefaultMigrationStatementTimeout)
	must(err)
	scripts, err := loadCoreUpMigrations(engine)
	must(err)
	exec := func(statement string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	snapshot := func() string {
		t.Helper()
		rows, err := db.QueryContext(ctx, "SELECT table_name FROM information_schema.tables WHERE table_schema=DATABASE() AND table_type='BASE TABLE' AND table_name<>'schema_migrations' ORDER BY 1")
		must(err)
		var names []string
		for rows.Next() {
			var name string
			must(rows.Scan(&name))
			names = append(names, name)
		}
		must(rows.Err())
		must(rows.Close())
		var out strings.Builder
		for _, table := range names {
			var name, ddl string
			var checksum sql.NullInt64
			must(db.QueryRowContext(ctx, "SHOW CREATE TABLE "+quoteMigrationIdentifier(table)).Scan(&name, &ddl))
			must(db.QueryRowContext(ctx, "CHECKSUM TABLE "+quoteMigrationIdentifier(table)).Scan(&name, &checksum))
			fmt.Fprintln(&out, ddl, checksum.Int64)
		}
		return out.String()
	}
	// What something else may have left behind, how to put it right, and the words that stop the step.
	type drift struct {
		version                 uint
		damage, repair, message string
	}
	drifts := map[uint]drift{}
	for _, d := range []drift{
		{394, "ALTER TABLE gardens MODIFY COLUMN name VARCHAR(90) NOT NULL", "ALTER TABLE gardens MODIFY COLUMN name VARCHAR(120) NOT NULL", "unexpected definition of gardens"},
		{404, "ALTER TABLE content_items DROP FOREIGN KEY content_items_garden_fkey",
			"ALTER TABLE content_items ADD CONSTRAINT content_items_garden_fkey FOREIGN KEY (site_id, translation_group_id, garden_id) REFERENCES translation_groups(site_id, translation_group_id, garden_id) ON UPDATE CASCADE",
			"unexpected definition of content_items: only a part of the step is there, foreign key content_items_garden_fkey is not"},
		{405, "ALTER TABLE content_items DROP KEY content_items_garden_idx, ADD KEY content_items_garden_idx (site_id, garden_id)",
			"ALTER TABLE content_items DROP KEY content_items_garden_idx, ADD KEY content_items_garden_idx (site_id, trashed, garden_id, locale, content_id)",
			"unexpected definition of content_items: key content_items_garden_idx"},
		{432, "UPDATE site_user_grants SET role='editor' WHERE role='admin'", "UPDATE site_user_grants SET role='admin' WHERE role='editor'", "unexpected rows in site_user_grants"},
		{433, "UPDATE site_user_grant_locales SET locale='de' LIMIT 1", "UPDATE site_user_grant_locales SET locale='en'", "unexpected rows in site_user_grant_locales"},
		{436, "ALTER TABLE site_users ADD COLUMN locale VARCHAR(35) NULL", "ALTER TABLE site_users DROP COLUMN locale",
			"unexpected definition of site_users: only a part of the step is there, column locale is not"},
		{450, "ALTER TABLE navigation_locations ADD CONSTRAINT older_name FOREIGN KEY (site_id, locale, menu_key) REFERENCES navigation_menus(site_id, locale, menu_key) ON DELETE CASCADE",
			"ALTER TABLE navigation_locations DROP FOREIGN KEY older_name", "navigation_locations_ibfk_1"},
		{455, "ALTER TABLE navigation_menu_targets DROP PRIMARY KEY, ADD PRIMARY KEY (site_id, content_id, locale, menu_key)",
			"ALTER TABLE navigation_menu_targets DROP PRIMARY KEY, ADD PRIMARY KEY (site_id, content_id, garden_id, locale, menu_key)",
			"unexpected definition of navigation_menu_targets: only a part of the step is there, primary key is not"},
		{481, "ALTER TABLE navigation_menus MODIFY COLUMN public_api BOOLEAN NOT NULL DEFAULT TRUE", "ALTER TABLE navigation_menus MODIFY COLUMN public_api BOOLEAN NOT NULL DEFAULT FALSE",
			"unexpected definition of navigation_menus.public_api"},
	} {
		drifts[d.version] = d
	}
	journal := func(want uint) {
		t.Helper()
		version, dirty, count, err := readCoreJournal(ctx, db)
		if err != nil || version != int64(want) || dirty || count != 1 {
			t.Fatalf("journal: version %d, want %d, dirty %t, %d rows: %v", version, want, dirty, count, err)
		}
	}
	for _, step := range scripts {
		if step.version <= start {
			continue
		}
		must(runMySQLMigration(ctx, db, driver, step))
		stopped := func() { must(driver.SetVersion(int(step.version)-1, false)) }

		if d, ok := drifts[step.version]; ok {
			stopped()
			exec(d.damage)
			if err := runMySQLMigration(ctx, db, driver, step); err == nil || !strings.Contains(err.Error(), d.message) {
				t.Errorf("step %d on a changed table: %v, want %q", step.version, err, d.message)
			} else {
				journal(step.version - 1)
			}
			exec(d.repair)
		}

		stopped()
		recognized, err := migrationAlreadyApplied(ctx, db, step)
		before := ""
		if err == nil && !recognized {
			before = snapshot()
		}
		if err := errors.Join(err, runMySQLMigration(ctx, db, driver, step)); err != nil {
			t.Errorf("step %d a second time: %v", step.version, err)
			if _, table, ok := strings.Cut(err.Error(), "unexpected definition of "); ok {
				table, _, _ = strings.Cut(table, "\n")
				var name, ddl string
				if err := db.QueryRowContext(ctx, "SHOW CREATE TABLE "+quoteMigrationIdentifier(table)).Scan(&name, &ddl); err == nil {
					t.Logf("have %s\nwant %s", mysqlTableShape(ddl), mysqlTableShape(step.sql))
				}
			}
			must(driver.SetVersion(int(step.version), false))
			continue
		}
		journal(step.version)
		if !recognized && snapshot() != before {
			t.Errorf("step %d changes the site when it runs a second time", step.version)
		}
	}
	must(store.CheckSchema(ctx))
	menu, err := store.NavigationMenu(ctx, site, "en", "primary")
	if err != nil || len(menu.Entries) != 1 {
		t.Fatalf("menu after the steps: %+v, %v", menu, err)
	}
}
