package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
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
	dsn := os.Getenv("PRESSPROUT_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("PRESSPROUT_TEST_POSTGRES_DSN not set")
	}
	ctx := context.Background()
	if err := Migrate(ctx, PostgreSQL, dsn); err != nil {
		t.Fatalf("initial Migrate: %v", err)
	}
	db, err := openPool(PostgreSQL, dsn, true)
	if err != nil {
		t.Fatalf("openPool: %v", err)
	}
	defer db.Close()

	source, err := newCoreMigrationSource(PostgreSQL)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	downBody, _, err := source.ReadDown(343)
	if err != nil {
		t.Fatal(err)
	}
	downSQL, err := io.ReadAll(downBody)
	downBody.Close()
	if err != nil {
		t.Fatal(err)
	}

	// Scenario A: dirty at 340 after a rolled-back migration 340 (table absent).
	for _, stmt := range []string{
		string(downSQL),
		"DROP TABLE IF EXISTS site_operational_settings",
		"DROP TABLE IF EXISTS site_geoip_settings",
		"DROP TABLE IF EXISTS site_permalink_settings",
		"UPDATE schema_migrations SET version = 340, dirty = TRUE",
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("setup scenario A: %v", err)
		}
	}
	if err := Migrate(ctx, PostgreSQL, dsn); err != nil {
		t.Fatalf("Migrate scenario A (dirty 340, table absent) failed: %v", err)
	}
	ver, dirty, count, err := readCoreJournal(ctx, db)
	if err != nil || count != 1 || ver != coreSchemaVersion || dirty {
		t.Fatalf("scenario A journal = (%d, %v, %d, %v), want (%d, false, 1, nil)", ver, dirty, count, err, coreSchemaVersion)
	}

	// Scenario B: dirty at 340 when 340..342 tables already exist (crash after COMMIT before dirty=false).
	if _, err := db.ExecContext(ctx, string(downSQL)); err != nil {
		t.Fatalf("downgrade 343 for scenario B: %v", err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE schema_migrations SET version = 340, dirty = TRUE"); err != nil {
		t.Fatalf("setup scenario B: %v", err)
	}
	if err := Migrate(ctx, PostgreSQL, dsn); err != nil {
		t.Fatalf("Migrate scenario B (dirty 340, table present) failed: %v", err)
	}
	ver, dirty, count, err = readCoreJournal(ctx, db)
	if err != nil || count != 1 || ver != coreSchemaVersion || dirty {
		t.Fatalf("scenario B journal = (%d, %v, %d, %v), want (%d, false, 1, nil)", ver, dirty, count, err, coreSchemaVersion)
	}
	store, err := Open(ctx, PostgreSQL, dsn)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()
	if err := store.CheckSchema(ctx); err != nil {
		t.Fatalf("CheckSchema after dirty recovery: %v", err)
	}
}
