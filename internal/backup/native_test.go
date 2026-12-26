package backup

import (
	"context"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestNativePostgreSQLConnectionSettings(t *testing.T) {
	t.Setenv("PGSERVICE", "")
	t.Setenv("PGHOSTADDR", "")
	for _, key := range postgresEnvironmentKeys {
		if key != "PGHOST" && key != "PGUSER" && key != "PGDATABASE" {
			t.Setenv(key, "")
		}
	}
	t.Setenv("PGHOST", "unrelated")
	for _, dsn := range []string{
		"postgresql://backup:s%20e%27cret@db.test:5544/press?sslrootcert=system",
		`host=db.test port=5544 user=backup password='s e\'cret' dbname=press sslmode=verify-full sslrootcert=system`,
	} {
		for _, restore := range []bool{false, true} {
			name, args, env, err := nativeDatabaseCommand(storage.PostgreSQL, dsn, restore)
			if err != nil {
				t.Fatal(err)
			}
			assertNativeItems(t, env, "PGHOST=db.test", "PGPORT=5544", "PGUSER=backup", "PGDATABASE=press", "PGPASSWORD=s e'cret", "PGSSLMODE=verify-full", "PGSSLROOTCERT=system")
			assertNativeItems(t, args, "--format=custom", "--no-password", "--no-owner", "--no-acl", "--no-tablespaces")
			if restore {
				if name != "pg_restore" {
					t.Fatal("wrong PostgreSQL restore client")
				}
				assertNativeItems(t, args, "--single-transaction", "--exit-on-error")
			} else {
				if name != "pg_dump" {
					t.Fatal("wrong PostgreSQL dump client")
				}
				assertNativeItems(t, args, "--exclude-table=public.pressprout_restore_state")
			}
			for _, arg := range args {
				if strings.Contains(arg, "cret") || strings.Contains(arg, "db.test") {
					t.Fatal("connection configuration appeared in argv")
				}
			}
		}
	}
	env, err := postgresEnvironment("postgresql://backup@[::1]:5544/press?sslmode=disable&password=literal+plus")
	if err != nil {
		t.Fatal(err)
	}
	assertNativeItems(t, env, "PGHOST=::1", "PGPORT=5544", "PGPASSWORD=literal+plus")
	t.Setenv("PGPORT", "5544")
	if _, err := postgresEnvironment("host=db.test user=backup dbname=press"); err == nil {
		t.Fatal("ambient PostgreSQL port silently changed the connection")
	}
	for _, dsn := range []string{"service=production", "host=first,second user=backup dbname=press", "host=db.test user=backup dbname=press options='-c search_path=custom'"} {
		if _, err := postgresEnvironment(dsn); err == nil {
			t.Fatal("accepted unsupported PostgreSQL DSN")
		}
	}
}

func TestNativePostgreSQLPassfileUsesApplicationCredentials(t *testing.T) {
	for _, key := range postgresEnvironmentKeys {
		t.Setenv(key, "")
	}
	t.Setenv("PGSERVICE", "")
	t.Setenv("PGHOSTADDR", "")
	passwordFile := filepath.Join(t.TempDir(), "explicit passfile")
	if err := os.WriteFile(passwordFile, []byte("db.test:5544:press:backup:escaped\\:password\\\\tail\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	urlSettings := "postgresql://backup@db.test:5544/press?sslmode=disable&passfile=" + strings.ReplaceAll(url.QueryEscape(passwordFile), "+", "%20")
	escapedPath := strings.NewReplacer(`\`, `\\`, "'", `\'`).Replace(passwordFile)
	for _, connection := range []string{
		urlSettings,
		"host=db.test port=5544 user=backup dbname=press sslmode=disable passfile='" + escapedPath + "'",
	} {
		env, err := postgresEnvironment(connection)
		if err != nil {
			t.Fatal(err)
		}
		assertNativeItems(t, env, `PGPASSWORD=escaped:password\tail`, "PGPASSFILE="+os.DevNull)
	}
	if _, err := postgresEnvironment(strings.Replace(urlSettings, "/press?", "/different?", 1)); err == nil {
		t.Fatal("explicit passfile without a matching entry was accepted")
	}
	t.Setenv("PGPASSFILE", passwordFile)
	if _, err := postgresEnvironment("postgresql://backup@db.test:5544/press?sslmode=disable"); err == nil {
		t.Fatal("ambient passfile was accepted")
	}
}

func TestNativePostgreSQLRejectsAmbiguousSettingsAndRedactsErrors(t *testing.T) {
	for _, dsn := range []string{
		"postgresql://backup:syntheticsecret@db.test:5544/press?host=elsewhere",
		"host=db.test user=backup password=syntheticsecret dbname=press port=65536",
		"host=db.test user=backup password=syntheticsecret dbname=press target_session_attrs=unknown",
		"host=@abstract user=backup password=syntheticsecret dbname=press",
	} {
		if _, err := postgresEnvironment(dsn); err == nil || strings.Contains(err.Error(), "syntheticsecret") {
			t.Fatal("ambiguous DSN was accepted or leaked credentials")
		}
	}
}

func TestNativeMySQLCommands(t *testing.T) {
	for _, engine := range []storage.Engine{storage.MySQL, storage.MariaDB} {
		t.Run(string(engine), func(t *testing.T) {
			dsn := "backup:s e'cret@tcp(127.0.0.1:3309)/press?tls=skip-verify"
			name, args, env, err := nativeDatabaseCommand(engine, dsn, false)
			if err != nil {
				t.Fatal(err)
			}
			assertNativeItems(t, env, "MYSQL_PWD=s e'cret")
			assertNativeItems(t, args, "--no-defaults", "--protocol=TCP", "--port=3309", "--default-character-set=utf8mb4",
				"--single-transaction", "--hex-blob", "--skip-add-drop-table", "--routines", "--no-tablespaces",
				"--ignore-table=press.pressprout_restore_state")
			if name == "mysqldump" {
				assertNativeItems(t, args, "--no-login-paths", "--set-gtid-purged=OFF", "--ssl-mode=REQUIRED")
			} else if name == "mariadb-dump" {
				assertNativeItems(t, args, "--ssl", "--disable-ssl-verify-server-cert")
			} else {
				t.Fatal("wrong MySQL-family dump executable")
			}
			name, args, _, err = nativeDatabaseCommand(engine, dsn, true)
			if err != nil {
				t.Fatal(err)
			}
			if name != string(engine) {
				t.Fatal("wrong MySQL-family restore executable")
			}
			assertNativeItems(t, args, "--batch", "--binary-mode", "--local-infile=0", "--skip-reconnect", "--database=press")
			if strings.Contains(strings.Join(args, " "), "cret") {
				t.Fatal("database password appeared in argv")
			}
		})
	}
	for _, dsn := range []string{"backup@tcp(localhost)/press?tls=unknown", "backup@tcp(localhost)/press?readTimeout=5s", "backup@tcp(localhost)/press?sql_mode=unmapped"} {
		if _, _, _, err := nativeDatabaseCommand(storage.MySQL, dsn, false); err == nil {
			t.Fatal("accepted unsupported MySQL DSN")
		}
	}
}

func assertNativeItems(t *testing.T, got []string, want ...string) {
	t.Helper()
	for _, value := range want {
		if !slices.Contains(got, value) {
			// Values may include connection credentials even in this helper.
			t.Fatal("native option set is missing an expected entry")
		}
	}
}

func TestNativeClientEnvironment(t *testing.T) {
	got := nativeClientEnvironment([]string{"PATH=/tools", "USER=operator", "PGOPTIONS=stale", "pgService=another",
		"MYSQL_PWD=stale", "MYSQL_TEST_LOGIN_FILE=another", "MARIADB_PLUGIN_DIR=stale", "LIBMYSQL_ENABLE_CLEARTEXT_PLUGIN=stale"})
	if !slices.Equal(got, []string{"PATH=/tools", "USER=operator"}) {
		t.Fatal("unexpected native client environment")
	}
}

func TestNativeCommandDoesNotExposeSubprocessDiagnostics(t *testing.T) {
	switch os.Getenv("PRESSPROUT_NATIVE_TEST_CHILD") {
	case "exit":
		_, _ = io.WriteString(os.Stderr, "sensitive diagnostic")
		os.Exit(9)
	case "wait":
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	args := []string{"-test.run=^TestNativeCommandDoesNotExposeSubprocessDiagnostics$"}
	err := runNativeCommand(t.Context(), os.Args[0], args, []string{"PRESSPROUT_NATIVE_TEST_CHILD=exit"}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "exit status 9") || strings.Contains(err.Error(), "sensitive diagnostic") {
		t.Fatal("native process failure was not safely surfaced")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := DumpDatabase(ctx, storage.PostgreSQL, "unparsed", io.Discard); !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected cancellation result: %v", err)
	}
	ctx, cancel = context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	if err := runNativeCommand(ctx, os.Args[0], args, []string{"PRESSPROUT_NATIVE_TEST_CHILD=wait"}, nil, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unexpected subprocess deadline result: %v", err)
	}
}

// A backup dumps the whole database, whatever built-in modules are on: the
// only table left out is the restore state, so switched-off modules keep their
// data in every bundle.
func TestNativeDumpCoversEveryTable(t *testing.T) {
	for engine, dsn := range map[storage.Engine]string{
		storage.PostgreSQL: "postgres://backup:secret@127.0.0.1:5432/press?sslmode=disable",
		storage.MySQL:      "backup:secret@tcp(127.0.0.1:3306)/press",
		storage.MariaDB:    "backup:secret@tcp(127.0.0.1:3306)/press",
	} {
		_, args, _, err := nativeDatabaseCommand(engine, dsn, false)
		if err != nil {
			t.Fatal(err)
		}
		excluded := 0
		for _, arg := range args {
			switch {
			case strings.HasPrefix(arg, "--exclude-table="), strings.HasPrefix(arg, "--ignore-table="):
				if !strings.HasSuffix(arg, ".pressprout_restore_state") {
					t.Fatalf("%s dump leaves out %s", engine, arg)
				}
				excluded++
			case strings.HasPrefix(arg, "--table="), strings.HasPrefix(arg, "-t"), strings.HasPrefix(arg, "--tables"), strings.HasPrefix(arg, "--exclude-table-data"):
				t.Fatalf("%s dump selects tables: %s", engine, arg)
			}
		}
		if excluded != 1 {
			t.Fatalf("%s dump exclusions: %d", engine, excluded)
		}
	}
}

func TestFormatNativeCommandErrorDiagnostics(t *testing.T) {
	mismatch := formatNativeCommandError("pg_dump", 1, "pg_dump: error: server version: 19.0; pg_dump version: 17.5\npg_dump: error: aborting because of server version mismatch")
	if !strings.Contains(mismatch.Error(), "PostgreSQL client/server version mismatch") ||
		!strings.Contains(mismatch.Error(), "server 19.0, pg_dump 17.5") ||
		!strings.Contains(mismatch.Error(), "PATH") {
		t.Fatalf("expected actionable version mismatch guidance, got %q", mismatch)
	}
	hidden := formatNativeCommandError("pg_restore", 1, "pg_restore: error: connection failed password=supersecretvalue PGPASSWORD=othersecret")
	if strings.Contains(hidden.Error(), "supersecretvalue") || strings.Contains(hidden.Error(), "othersecret") || hidden.Error() != "pg_restore failed with exit status 1" {
		t.Fatalf("unexpected non-version stderr leakage: %q", hidden)
	}
}
