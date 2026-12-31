package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database"
)

func TestMigrateRejectsNonpositiveStatementTimeout(t *testing.T) {
	for _, timeout := range []time.Duration{0, -time.Second} {
		err := MigrateWithStatementTimeout(t.Context(), MySQL, "", timeout)
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "statement timeout must be positive") {
			t.Errorf("timeout %s: %v", timeout, err)
		}
	}
}

// The squashed baseline is the first core migration; later migrations follow it without gaps and
// each has a down script. The baseline has none: nothing exists below it.
func TestCoreMigrationVersions(t *testing.T) {
	for _, engine := range []Engine{PostgreSQL, MySQL, MariaDB} {
		t.Run(string(engine), func(t *testing.T) {
			source, err := newCoreMigrationSource(engine)
			if err != nil {
				t.Fatal(err)
			}
			defer source.Close()
			version, err := source.First()
			for want := uint(coreBaselineVersion); want <= coreSchemaVersion; want++ {
				if err != nil || version != want {
					t.Fatalf("version %d: got %d, %v", want, version, err)
				}
				up, _, err := source.ReadUp(version)
				if err != nil {
					t.Fatal(err)
				}
				up.Close()
				if version > coreBaselineVersion {
					down, _, err := source.ReadDown(version)
					if err != nil {
						t.Fatal(err)
					}
					down.Close()
				}
				version, err = source.Next(version)
				if want == coreSchemaVersion && err == nil {
					t.Fatal("unexpected migration beyond required version")
				}
			}
		})
	}
}

type futureMigrationDriver struct {
	database.Driver
	writes int
}

func (d *futureMigrationDriver) Version() (int, bool, error) {
	return coreSchemaVersion + 1, false, nil
}
func (d *futureMigrationDriver) Lock() error                { return nil }
func (d *futureMigrationDriver) Unlock() error              { return nil }
func (d *futureMigrationDriver) Close() error               { return nil }
func (d *futureMigrationDriver) SetVersion(int, bool) error { d.writes++; return nil }
func (d *futureMigrationDriver) Run(io.Reader) error        { d.writes++; return nil }

func TestMigrateFutureVersionDoesNotWrite(t *testing.T) {
	source, err := newCoreMigrationSource(PostgreSQL)
	if err != nil {
		t.Fatal(err)
	}
	driver := &futureMigrationDriver{}
	runner, err := migrate.NewWithInstance("iofs", source, "postgres", guardedMigrationDriver{driver})
	if err != nil {
		t.Fatal(err)
	}
	defer runner.Close()
	if err := runner.Up(); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("unexpected future-version result: %v", err)
	}
	if driver.writes != 0 {
		t.Fatalf("future schema received %d mutations", driver.writes)
	}
	if err := migrationVersionAllowed(coreSchemaVersion+1, false); err == nil {
		t.Fatal("preflight accepted future schema")
	}
	if err := migrationVersionAllowed(coreSchemaVersion, true); err == nil {
		t.Fatal("preflight accepted dirty schema")
	}
	if err := migrationVersionAllowed(0, false); err != nil {
		t.Fatalf("preflight rejected an empty database: %v", err)
	}
	var old errPreBaselineSchema
	if err := migrationVersionAllowed(coreBaselineVersion-1, false); !errors.As(err, &old) {
		t.Fatalf("preflight accepted a schema older than the baseline: %v", err)
	}
	if err := migrationVersionAllowed(coreBaselineVersion, false); err != nil {
		t.Fatalf("preflight rejected the baseline: %v", err)
	}
}

func TestMigrationTableCollation(t *testing.T) {
	const ddl = "CREATE TABLE labels (\n label VARCHAR(100) NOT NULL\n) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin"
	explicit := strings.Replace(ddl, " NOT NULL", " COLLATE utf8mb4_bin NOT NULL", 1)
	if mysqlTableShape(ddl) == "" || mysqlTableShape(ddl) != mysqlTableShape(explicit) {
		t.Fatal("redundant column collation changed the table shape")
	}
	if mysqlTableShape(ddl) == mysqlTableShape(strings.Replace(explicit, "utf8mb4_bin", "utf8mb4_general_ci", 1)) {
		t.Fatal("unexpected column collation was ignored")
	}
}

func TestAlteredObjects(t *testing.T) {
	const step = `-- why
ALTER TABLE pages
    MODIFY COLUMN garden_id BINARY(16) NOT NULL,
    DROP PRIMARY KEY,
    DROP KEY pages_menu,
    DROP INDEX pages_old,
    DROP CHECK pages_state,
    DROP FOREIGN KEY pages_role_fk,
    DROP COLUMN locale,
    ADD PRIMARY KEY (site_id, garden_id),
    ADD UNIQUE KEY pages_menu (site_id, menu),
    ADD CONSTRAINT pages_scoped CHECK (role IS NULL OR role <> 'main, (a)' OR NOT all_gardens),
    ADD CONSTRAINT pages_garden_fk FOREIGN KEY (site_id, garden_id) REFERENCES gardens(site_id, garden_id) ON DELETE CASCADE;
`
	table, want, replaced, err := alteredObjects(step)
	if err != nil || table != "pages" {
		t.Fatalf("table %q: %v", table, err)
	}
	if !replaced["primary key"] || !replaced["key pages_menu"] || !replaced["column garden_id"] || replaced["check pages_scoped"] {
		t.Fatalf("replaced objects: %v", replaced)
	}
	for _, server := range []string{
		"CREATE TABLE `pages` (\n  `site_id` binary(16) NOT NULL,\n  `garden_id` binary(16) NOT NULL,\n  PRIMARY KEY (`site_id`,`garden_id`),\n" +
			"  UNIQUE KEY `pages_menu` (`site_id`,`menu`),\n  CONSTRAINT `pages_garden_fk` FOREIGN KEY (`site_id`, `garden_id`) REFERENCES `gardens` (`site_id`, `garden_id`) ON DELETE CASCADE,\n" +
			"  CONSTRAINT `pages_scoped` CHECK (((`role` is null) or (`role` <> _latin1'main, (a)') or (0 = `all_gardens`)))\n) ENGINE=InnoDB",
		"CREATE TABLE `pages` (\n  `site_id` binary(16) NOT NULL,\n  `garden_id` binary(16) NOT NULL,\n  PRIMARY KEY (`site_id`,`garden_id`),\n" +
			"  UNIQUE KEY `pages_menu` (`site_id`,`menu`),\n  CONSTRAINT `pages_garden_fk` FOREIGN KEY (`site_id`, `garden_id`) REFERENCES `gardens` (`site_id`, `garden_id`) ON DELETE CASCADE,\n" +
			"  CONSTRAINT `pages_scoped` CHECK (`role` is null or `role` <> 'main, (a)' or `all_gardens` = 0)\n) ENGINE=InnoDB",
	} {
		have := tableObjects(server)
		for object, definition := range want {
			if have[object] != definition {
				t.Errorf("%s: have %q, want %q", object, have[object], definition)
			}
		}
	}
	for _, gone := range []string{"key pages_old", "check pages_state", "foreign key pages_role_fk", "column locale"} {
		if definition, ok := want[gone]; !ok || definition != "" {
			t.Errorf("%s is not dropped: %q", gone, definition)
		}
	}
	if _, _, _, err := alteredObjects("RENAME TABLE pages TO articles;"); err == nil {
		t.Error("read a statement that changes no table definition")
	}
}

func TestMySQLPublicDownloadMigrationRecoveryContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	if engine == PostgreSQL {
		t.Skip("MySQL and MariaDB commit DDL separately")
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := store.db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	scripts, err := loadCoreUpMigrations(engine)
	if err != nil {
		t.Fatal(err)
	}
	// The gardens change several of these tables, so every retry starts below them.
	const beforeGardens = 386
	below := func() {
		t.Helper()
		if err := runDownRange(ctx, engine, dsn, coreSchemaVersion, beforeGardens); err != nil {
			t.Fatal(err)
		}
	}
	below()
	exec(`INSERT INTO download_packages (site_id,package_id,label,generation,grant_quota,grants_issued,revoked)
		VALUES (1,2,'retained',1,0,0,FALSE)`)
	exec(`INSERT INTO download_audit (site_id,audit_id,package_id,event_name,range_requested,occurred_at)
		VALUES (1,3,2,'retained',FALSE,UTC_TIMESTAMP())`)
	// Check the 365 CREATE definition before the captions migration extends it.
	down, err := coreMigrations.ReadFile("migrations/" + string(engine) + "/000376_video_captions.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec(string(down))
	for _, script := range scripts {
		switch script.version {
		case 318, 364, 365, 373, 375, 378, 379, 383, 384, 385, 386:
			applied, err := migrationAlreadyApplied(ctx, store.db, script)
			if err != nil || !applied {
				table := map[uint]string{318: "page_tree", 364: "public_video_media", 365: "video_companions", 373: "deleted_form_versions", 375: "pending_admin_emails", 378: "publication_subscriptions", 379: "feed_changes", 383: "site_announcements", 384: "announcement_statistics", 385: "analytics_announcement_days", 386: "retained_article_routes"}[script.version]
				var name, definition string
				if err := store.db.QueryRowContext(ctx, "SHOW CREATE TABLE "+table).Scan(&name, &definition); err != nil {
					t.Fatal(err)
				}
				t.Errorf("committed CREATE step %d was not recognized: %v\nhave %s\nwant %s", script.version, err, mysqlTableShape(definition), mysqlTableShape(script.sql))
			}
		}
	}
	// Simulate a committed 366 with a stale journal and 367 still pending.
	exec("ALTER TABLE download_packages DROP COLUMN public_version_id")
	for version := 365; version <= beforeGardens; version++ {
		retry := version
		if version == beforeGardens {
			retry = coreSchemaVersion - 1 // the newest step
		} else if version > 365 {
			below()
		}
		exec("UPDATE schema_migrations SET version=?", retry)
		if err := Migrate(ctx, engine, dsn); err != nil {
			t.Fatal(err)
		}
		if err := store.CheckSchema(ctx); err != nil {
			t.Fatal(err)
		}
		var retained int
		err := store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM download_packages p JOIN download_audit a
			USING (site_id,package_id) WHERE p.label='retained' AND a.event_name='retained'
			AND p.public_version_id IS NULL AND a.public_version_id IS NULL`).Scan(&retained)
		if err != nil || retained != 1 {
			t.Fatalf("retry from %d retained %d rows: %v", version, retained, err)
		}
	}
	below()
	exec("ALTER TABLE deleted_form_versions DROP PRIMARY KEY")
	exec("UPDATE schema_migrations SET version=372")
	if err := Migrate(ctx, engine, dsn); err == nil || !strings.Contains(err.Error(), "unexpected definition of deleted_form_versions") {
		t.Fatalf("accepted missing primary key: %v", err)
	}
	exec("UPDATE schema_migrations SET version=371")
	exec("ALTER TABLE audit_entries MODIFY COLUMN redirect_details VARBINARY(1024) NULL")
	if err := Migrate(ctx, engine, dsn); err == nil || !strings.Contains(err.Error(), "unexpected definition of audit_entries.redirect_details") {
		t.Fatalf("accepted an undersized audit column: %v", err)
	}
	exec("UPDATE schema_migrations SET version=369")
	exec("ALTER TABLE download_package_files MODIFY COLUMN archived BOOLEAN NOT NULL DEFAULT TRUE")
	if err := Migrate(ctx, engine, dsn); err == nil || !strings.Contains(err.Error(), "unexpected definition of download_package_files.archived") {
		t.Fatalf("accepted a default that would archive every new download: %v", err)
	}
	exec("UPDATE schema_migrations SET version=366")
	exec("ALTER TABLE download_packages MODIFY COLUMN public_version_id VARBINARY(16) NULL")
	if err := Migrate(ctx, engine, dsn); err == nil || !strings.Contains(err.Error(), "unexpected definition of download_packages.public_version_id") {
		t.Fatalf("expected definition mismatch, got %v", err)
	}
	if v, dirty, count, err := readCoreJournal(ctx, store.db); err != nil || v != 366 || dirty || count != 1 {
		t.Fatalf("drift changed journal: version=%d dirty=%t count=%d err=%v", v, dirty, count, err)
	}
	exec("UPDATE schema_migrations SET version=317, dirty=TRUE")
	for _, migrate := range []func(context.Context, Engine, string) error{Migrate, MigrateAtStartup} {
		if err := migrate(ctx, engine, dsn); err == nil || !strings.Contains(err.Error(), "incomplete initial schema") {
			t.Fatalf("incomplete baseline: %v", err)
		}
	}
}

// MySQL and MariaDB commit each DDL statement on its own, so a migration after the baseline holds one
// statement and cannot fail half applied. The baseline creates an empty schema and runs statement by
// statement.
func TestMySQLMigrationsHaveOneStatement(t *testing.T) {
	baseline := fmt.Sprintf("%06d_baseline.up.sql", coreBaselineVersion)
	for _, family := range []string{"mysql", "mariadb"} {
		files, err := coreMigrations.ReadDir("migrations/" + family)
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			body, err := coreMigrations.ReadFile("migrations/" + family + "/" + file.Name())
			if err != nil {
				t.Fatal(err)
			}
			statements := splitMigrationStatements(string(body))
			if file.Name() == baseline {
				if len(statements) < 100 || statements[0] != "SET FOREIGN_KEY_CHECKS=0;" {
					t.Errorf("%s/%s does not read as the baseline: %d statements", family, file.Name(), len(statements))
				}
				continue
			}
			if len(statements) != 1 || !strings.HasSuffix(statements[0], ";") {
				t.Errorf("%s/%s must contain exactly one statement", family, file.Name())
			}
		}
	}
}

func TestSplitMigrationStatements(t *testing.T) {
	got := splitMigrationStatements("-- heading\r\n\r\nCREATE TABLE a (\n  b TEXT -- a; note\n);\n-- between\nINSERT INTO a VALUES ('x;y');\nSELECT 1")
	want := []string{"CREATE TABLE a (\n  b TEXT -- a; note\n);", "INSERT INTO a VALUES ('x;y');", "SELECT 1"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestCoreVersionRejectsDirtyMissingAndFuture(t *testing.T) {
	for _, tc := range []struct {
		version int64
		dirty   bool
		valid   bool
	}{
		{coreSchemaVersion, false, true}, {coreSchemaVersion, true, false}, {0, false, false}, {coreSchemaVersion - 1, false, false}, {coreSchemaVersion + 1, false, false},
	} {
		t.Run(fmt.Sprintf("%d_%t", tc.version, tc.dirty), func(t *testing.T) {
			if got := checkCoreVersion(tc.version, tc.dirty); (got == nil) != tc.valid {
				t.Fatalf("unexpected validation result: %v", got)
			}
		})
	}
}

func TestLoadCoreUpMigrationsSequential(t *testing.T) {
	for _, engine := range []Engine{PostgreSQL, MySQL, MariaDB} {
		list, err := loadCoreUpMigrations(engine)
		if err != nil {
			t.Fatalf("%s: loadCoreUpMigrations: %v", engine, err)
		}
		if len(list) == 0 {
			t.Fatalf("%s: expected migrations", engine)
		}
		if int(list[0].version) != coreBaselineVersion {
			t.Fatalf("%s: first version = %d, want %d", engine, list[0].version, coreBaselineVersion)
		}
		if int(list[len(list)-1].version) != coreSchemaVersion {
			t.Fatalf("%s: last version = %d, want %d", engine, list[len(list)-1].version, coreSchemaVersion)
		}
		for i := 1; i < len(list); i++ {
			if list[i].version != list[i-1].version+1 {
				t.Fatalf("%s: gap between %d and %d", engine, list[i-1].version, list[i].version)
			}
		}
	}
}

func TestMigratePostgresRecoversDirty(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	if engine != PostgreSQL {
		t.Skip("MySQL and MariaDB steps are covered by the step retry contract")
	}
	recovered := func(scenario string) {
		t.Helper()
		if err := Migrate(ctx, engine, dsn); err != nil {
			t.Fatalf("%s: Migrate: %v", scenario, err)
		}
		if version, dirty, count, err := readCoreJournal(ctx, store.db); err != nil || count != 1 || version != coreSchemaVersion || dirty {
			t.Fatalf("%s: journal = (%d, %v, %d, %v), want (%d, false, 1, nil)", scenario, version, dirty, count, err, coreSchemaVersion)
		}
		if err := store.CheckSchema(ctx); err != nil {
			t.Fatalf("%s: CheckSchema: %v", scenario, err)
		}
	}
	dirtyAt340 := func(scenario string, below int) {
		t.Helper()
		if err := runDownRange(ctx, engine, dsn, coreSchemaVersion, below); err != nil {
			t.Fatalf("%s: %v", scenario, err)
		}
		if _, err := store.db.ExecContext(ctx, "UPDATE schema_migrations SET version = 340, dirty = TRUE"); err != nil {
			t.Fatalf("%s: %v", scenario, err)
		}
	}

	// Step 340 was rolled back, so its table is absent.
	dirtyAt340("rolled back", 339)
	recovered("rolled back")

	// Steps 340 to 342 are there: the process stopped after the commit and before dirty=false.
	dirtyAt340("committed", 342)
	recovered("committed")
}

func TestMigrationMultilineCheck(t *testing.T) {
	const ddl = `CREATE TABLE example (
 mode VARCHAR(16) NOT NULL DEFAULT 'override',
 amount DECIMAL(10,2) NOT NULL,
 CHECK (
  (mode = 'inherit' AND amount = 0)
  OR (mode = 'override' AND amount > 0)
 )
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`
	compact := strings.ReplaceAll(ddl, "\n"+"  ", " ")
	if mysqlTableShape(ddl) == "" || mysqlTableShape(ddl) != mysqlTableShape(compact) {
		t.Fatal("multiline check changed the table shape")
	}
	if mysqlTableShape(ddl) == mysqlTableShape(strings.Replace(compact, "amount > 0", "amount >= 0", 1)) {
		t.Fatal("altered check constraint was ignored")
	}
}

func TestMigrationTableDefinitions(t *testing.T) {
	valid := "name VARCHAR(64) DEFAULT 'a,b''c', amount DECIMAL(10,2), CHECK (amount IN (1,2))"
	if got := mysqlTableDefinitions(valid); len(got) != 3 || got[0] != "name VARCHAR(64) DEFAULT 'a,b''c'" {
		t.Fatalf("quoted defaults or nested commas split incorrectly: %q", got)
	}
	for _, invalid := range []string{"name VARCHAR(64) DEFAULT 'unfinished", "amount DECIMAL(10,2", "amount INT)", "amount INT,", "amount INT,,label TEXT"} {
		if got := mysqlTableDefinitions(invalid); got != nil {
			t.Fatalf("malformed definitions accepted: %q", got)
		}
		if got := mysqlTableShape("CREATE TABLE example (\n" + invalid + "\n) ENGINE=InnoDB"); got != "" {
			t.Fatalf("malformed shape accepted: %q", got)
		}
	}
}
