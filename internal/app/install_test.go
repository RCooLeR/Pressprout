package app

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// ManagedTestDatabase verifies that a contract which runs migrations targets
// its own generated loopback database. External host tests use the same guard.
func ManagedTestDatabase(t *testing.T) (storage.Engine, string) {
	t.Helper()
	dsn, database := os.Getenv("PRESSPROUT_TEST_DSN"), os.Getenv("PRESSPROUT_TEST_DATABASE")
	engine := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE"))
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || dsn == "" {
		t.Skip("requires a dedicated disposable database")
	}
	if !regexp.MustCompile(`^ps_[a-f0-9]{32}$`).MatchString(database) {
		t.Fatal("expected a generated fixture database")
	}
	checkBackupTestDSN(t, engine, dsn, database)
	return engine, dsn
}

func TestSiteInitCLIContract(t *testing.T) {
	testSiteInitCLI(t, false)
}

func TestManualSiteInitCLIContract(t *testing.T) {
	testSiteInitCLI(t, true)
}

func testSiteInitCLI(t *testing.T, manual bool) {
	engine, dsn := ManagedTestDatabase(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	driver, schema := "mysql", "DATABASE()"
	if engine == storage.PostgreSQL {
		driver, schema = "pgx", "'public'"
	}
	db, err := sql.Open(driver, dsn)
	if err != nil {
		t.Fatal("could not open disposable database")
	}
	defer db.Close()
	tables := func(want int) {
		t.Helper()
		var count int
		must(db.QueryRowContext(ctx, "SELECT COUNT(*) FROM information_schema.tables WHERE table_type='BASE TABLE' AND table_schema="+schema).Scan(&count))
		if count != want {
			t.Fatalf("got %d tables, want %d", count, want)
		}
	}
	tables(0)
	emptyStore, err := storage.Open(ctx, engine, dsn)
	must(err)
	must(emptyStore.CheckRestoreMaintenance(ctx))
	must(emptyStore.Close())
	tables(0)
	dir := t.TempDir()
	dsnFile := filepath.Join(dir, "database.dsn")
	must(os.WriteFile(dsnFile, []byte(dsn), 0600))
	password, changedPassword, alternatePassword := uuid.NewString(), uuid.NewString(), uuid.NewString()
	passFile, changedFile, invalidFile := filepath.Join(dir, "password"), filepath.Join(dir, "changed"), filepath.Join(dir, "invalid")
	alternateFile := filepath.Join(dir, "alternate")
	must(os.WriteFile(passFile, []byte(password+"\r\n"), 0600))
	must(os.WriteFile(changedFile, []byte(changedPassword), 0600))
	must(os.WriteFile(invalidFile, []byte("short"), 0600))
	must(os.WriteFile(alternateFile, []byte(alternatePassword), 0600))
	run := func(args ...string) (string, error) {
		t.Helper()
		var out bytes.Buffer
		params := []string{"pressprout", "--engine", string(engine), "--dsn-file", dsnFile}
		err := Run(ctx, append(params, args...), &out)
		for _, secret := range []string{password, changedPassword, alternatePassword, dsn} {
			if strings.Contains(out.String(), secret) || err != nil && strings.Contains(err.Error(), secret) {
				return "", errors.New("site command exposed a credential")
			}
		}
		return out.String(), err
	}
	checkReceipt := func(want string) {
		t.Helper()
		out, err := run("site", "show", "--receipt-only")
		must(err)
		if strings.TrimSpace(out) != want {
			t.Fatalf("receipt probe: %s", out)
		}
	}
	checkReceipt(`{"installed":false}`)
	tables(0)
	for _, args := range [][]string{
		{"site", "show"},
		{"site", "init", "--username", "bad/name", "--password-file", passFile},
		{"site", "init", "--username", "Owner", "--password-file", invalidFile},
		{"site", "init", "--username", "Owner", "--password-file", passFile, "unexpected"},
	} {
		if out, err := run(args...); err == nil || out != "" {
			t.Fatalf("expected site %s to fail without a receipt", args[1])
		}
		tables(0)
	}
	_, err = db.ExecContext(ctx, "CREATE TABLE foreign_fixture (id INT)")
	must(err)
	initArgs := []string{"site", "init", "--username", "First-Admin", "--password-file", passFile}
	if out, err := run(initArgs...); err == nil || out != "" {
		t.Fatal("site init accepted a foreign database")
	}
	tables(1)
	_, err = db.ExecContext(ctx, "DROP TABLE foreign_fixture")
	must(err)
	if manual {
		t.Setenv("PRESSPROUT_AUTO_MIGRATE", "false")
		requireMigration := func() {
			t.Helper()
			if out, err := run(initArgs...); err == nil || !strings.Contains(err.Error(), "run pressprout migrate") || out != "" {
				t.Fatalf("expected manual site init to require migration, got %v", err)
			}
		}
		requireMigration()
		tables(0)
		must(storage.Migrate(ctx, engine, dsn))
		requireMigration() // Core alone lacks the compiled module registration.
		_, err = run("migrate")
		must(err)
	}

	type outcome struct {
		out string
		err error
	}
	start := make(chan struct{})
	results := make(chan outcome, 2)
	for _, args := range [][]string{initArgs, {"site", "init", "--username", "Alternate", "--password-file", alternateFile}} {
		go func() {
			<-start
			out, err := run(args...)
			results <- outcome{out, err}
		}()
	}
	close(start)
	one, two := <-results, <-results
	must(one.err)
	must(two.err)
	if one.out != two.out {
		t.Fatal("concurrent init returned different receipts")
	}
	original := one.out
	var receipt storage.InstalledSite
	must(json.Unmarshal([]byte(original), &receipt))
	var fields map[string]json.RawMessage
	must(json.Unmarshal([]byte(original), &fields))
	ids := []uuid.UUID{receipt.SiteID, receipt.HostID, receipt.PostTypeID, receipt.PageTypeID}
	for i, id := range ids {
		if id == uuid.Nil {
			t.Fatal("installation returned a zero identifier")
		}
		for _, previous := range ids[:i] {
			if id == previous {
				t.Fatal("installation returned duplicate identifiers")
			}
		}
	}
	if len(fields) != 4 {
		t.Fatal("installation exposed fields beyond the four identifiers")
	}
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer store.Close()
	for key, id := range map[string]uuid.UUID{"post": receipt.PostTypeID, "page": receipt.PageTypeID} {
		got, err := store.ActiveTypeKey(ctx, receipt.SiteID, id)
		must(err)
		if got != key {
			t.Fatalf("default %s type resolved as %s", key, got)
		}
	}
	items, err := store.EditorialList(ctx, storage.EditorialScope{SiteID: receipt.SiteID, Reach: storage.EverythingReach()}, uuid.Nil, 10)
	must(err)
	if len(items) != 0 {
		t.Fatal("site init inserted sample articles")
	}
	identity := access.New(store)
	winner, winningPassword, loser := "first-admin", password, "alternate"
	if _, err := store.SiteAccountID(ctx, receipt.SiteID, winner); errors.Is(err, storage.ErrNotFound) {
		winner, winningPassword, loser = loser, alternatePassword, winner
	} else {
		must(err)
	}
	if _, err := store.SiteAccountID(ctx, receipt.SiteID, loser); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal("concurrent init created a second administrator")
	}
	session, err := identity.SignIn(ctx, receipt.SiteID, winner, winningPassword)
	must(err)
	principal, err := identity.Authenticate(ctx, receipt.SiteID, session.Token)
	must(err)
	if principal.Role != access.Admin || !principal.Access.Site(access.Settings) {
		t.Fatal("normalized first login lacks the site-wide administrator grant")
	}
	demote := func() error {
		_, err := run("user", "grant", "--site-id", receipt.SiteID.String(), "--username", winner, "--role", "editor")
		return err
	}
	if err := demote(); !errors.Is(err, storage.ErrLastAdministrator) {
		t.Fatalf("last administrator demotion returned %v", err)
	}
	principal, err = identity.Authenticate(ctx, receipt.SiteID, session.Token)
	must(err)
	if principal.Role != access.Admin {
		t.Fatal("refused demotion changed the active grant")
	}
	// Change credentials, the initial grant and the post type. Replay should
	// leave both changes in place and never provision the new username.
	_, err = identity.CreateUser(ctx, receipt.SiteID, "next-admin", uuid.NewString(), access.Admin, "", false)
	must(err)
	must(identity.RecoverUser(ctx, receipt.SiteID, winner, changedPassword))
	must(demote())
	post, err := store.TypeSchemaStatus(ctx, receipt.SiteID, receipt.PostTypeID)
	must(err)
	field := storage.FieldDefinition{ID: uuid.New(), Key: "editorial_note", Kind: "text"}
	post.Definition.Fields = []storage.FieldDefinition{field}
	version, err := store.UpdateTypeSchema(ctx, post.Definition, post.Version)
	must(err)
	for _, args := range [][]string{initArgs, {"site", "init", "--username", "Replacement", "--password-file", changedFile}, {"site", "show"}} {
		out, err := run(args...)
		must(err)
		if out != original {
			t.Fatalf("site %s returned a different receipt", args[1])
		}
	}
	if _, err := store.SiteAccountID(ctx, receipt.SiteID, "replacement"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal("site init replay provisioned another account")
	}
	session, err = identity.SignIn(ctx, receipt.SiteID, winner, changedPassword)
	must(err)
	principal, err = identity.Authenticate(ctx, receipt.SiteID, session.Token)
	must(err)
	if principal.Role != access.Editor {
		t.Fatal("site init replay restored the initial administrator grant")
	}
	if _, err := identity.SignIn(ctx, receipt.SiteID, winner, winningPassword); !errors.Is(err, access.ErrCredentials) {
		t.Fatal("site init replay restored the original password")
	}
	post, err = store.TypeSchemaStatus(ctx, receipt.SiteID, receipt.PostTypeID)
	must(err)
	if post.Version != version || len(post.Definition.Fields) != 1 || post.Definition.Fields[0].ID != field.ID {
		t.Fatal("site init replay overwrote the customized post type")
	}

	for _, name := range []string{"PRESSPROUT_SITE_ID", "PRESSPROUT_HOST_ID", "PRESSPROUT_SEARCH_VECTOR_DSN_FILE"} {
		t.Setenv(name, "")
		must(os.Unsetenv(name))
	}
	// A new site starts with semantic search off; its commands refuse until it is on.
	if _, err := run("search", "index", "--locale", "en"); err == nil || !strings.Contains(err.Error(), "the semantic-search module is off") {
		t.Fatalf("search index with the module off: %v", err)
	}
	if _, err := run("module", "enable", "--module", "semantic-search"); err != nil {
		t.Fatal(err)
	}
	indexArgs := []string{"search", "index", "--locale", "en"}
	expectIndexError := func(want string, extra ...string) {
		t.Helper()
		out, err := run(append(append([]string(nil), indexArgs...), extra...)...)
		if err == nil || !strings.Contains(err.Error(), want) || out != "" {
			t.Fatalf("search index did not reject the request at %q: %v", want, err)
		}
	}
	expectIndexError("requires a search-vector-dsn-file and search-model-digest")
	expectIndexError("supply both --site-id and --host-id", "--site-id", receipt.SiteID.String())
	expectIndexError("supply both --site-id and --host-id", "--host-id", receipt.HostID.String())

	// Receipt-only inspection remains available between binary and schema upgrades.
	_, err = db.ExecContext(ctx, "UPDATE schema_migrations SET version=version-1 WHERE version>0")
	must(err)
	checkReceipt(`{"installed":true}`)
	if _, err := run("site", "show"); err == nil {
		t.Fatal("normal site show accepted a stale schema")
	}
	_, err = db.ExecContext(ctx, "UPDATE schema_migrations SET version=version+1 WHERE version>0")
	must(err)
	// Model an existing site migrated from a release that had no receipt.
	_, err = db.ExecContext(ctx, "DELETE FROM site_installation WHERE singleton=1")
	must(err)
	for _, args := range [][]string{{"site", "init", "--username", "Replacement", "--password-file", passFile}, {"site", "show"}} {
		if out, err := run(args...); err == nil || out != "" {
			t.Fatalf("site %s issued a receipt for a populated legacy database", args[1])
		}
	}
	expectIndexError("no site initialized")
	expectIndexError("requires a search-vector-dsn-file and search-model-digest", "--site-id", receipt.SiteID.String(), "--host-id", receipt.HostID.String())
	if _, err := store.InstalledSite(ctx); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal("refused legacy installation changed the receipt")
	}
	if _, err := store.SiteAccountID(ctx, receipt.SiteID, "replacement"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal("refused legacy installation created an account")
	}
}
