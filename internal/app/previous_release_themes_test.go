package app

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/backup"
	"pressprout/internal/storage"
	"pressprout/internal/themes"
)

func TestPreviousReleaseThemeUpgradeAndBackup(t *testing.T) {
	prior, candidate := os.Getenv("PRESSPROUT_TEST_PREVIOUS_RELEASE_CLI"), os.Getenv("PRESSPROUT_TEST_CURRENT_RELEASE_CLI")
	source, target, repeat := os.Getenv("PRESSPROUT_TEST_DSN"), os.Getenv("PRESSPROUT_TEST_BACKUP_DSN"), os.Getenv("PRESSPROUT_TEST_BACKUP_REPEAT_DSN")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || prior == "" || candidate == "" || source == "" || target == "" || repeat == "" {
		t.Skip("theme rehearsal requires exact packaged releases and three disposable databases")
	}
	engine := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE"))
	checkBackupTestDSN(t, engine, source, backupTestSource)
	checkBackupTestDSN(t, engine, target, backupTestTarget)
	checkBackupTestDSN(t, engine, repeat, backupTestRepeat)
	priorSHA, candidateSHA := fixtureBinarySHA256(t, prior), fixtureBinarySHA256(t, candidate)
	if priorSHA == candidateSHA || priorSHA != os.Getenv("PRESSPROUT_TEST_PREVIOUS_RELEASE_SHA256") ||
		candidateSHA != os.Getenv("PRESSPROUT_TEST_CURRENT_RELEASE_SHA256") {
		t.Fatal("fixture binaries differ from the explicit release checksums")
	}
	t.Logf("native engine %s, prior %s, candidate %s", engine, priorSHA, candidateSHA)
	ctx, work, site := t.Context(), t.TempDir(), demoType.SiteID
	const manager = "upgrade-theme-manager"
	const legacyRole = "custom:existing-editor"
	const managerRole = "custom:theme-manager"
	host := uuid.MustParse("019ac000-0000-7000-8000-000000000004")
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	write := func(name, value string) string {
		t.Helper()
		path := filepath.Join(work, name)
		check(os.MkdirAll(filepath.Dir(path), 0o700))
		check(os.WriteFile(path, []byte(value), 0o600))
		return path
	}
	sourceFile, targetFile, repeatFile := write("source.dsn", source), write("target.dsn", target), write("repeat.dsn", repeat)
	run := func(binary, dsnFile string, args ...string) []byte {
		t.Helper()
		var output bytes.Buffer
		p, err := startUpgradeCLI(ctx, binary, append([]string{"--engine", string(engine), "--dsn-file", dsnFile}, args...), &output)
		if err == nil {
			err = p.Wait()
		}
		if err != nil {
			t.Fatalf("%s %s failed: %v", filepath.Base(binary), args[0], err)
		}
		return output.Bytes()
	}
	read := func(raw []byte, result any) {
		t.Helper()
		check(json.Unmarshal(raw, result))
	}
	for _, release := range []struct {
		binary string
		schema int
		sha    string
	}{{prior, 159, priorSHA}, {candidate, 161, candidateSHA}} {
		var version struct {
			CoreSchema int    `json:"core_schema"`
			SHA256     string `json:"sha256"`
		}
		read(run(release.binary, sourceFile, "version", "--sha256"), &version)
		if version.CoreSchema != release.schema || version.SHA256 != release.sha {
			t.Fatalf("release version receipt did not match schema %d and checksum", release.schema)
		}
	}

	driver, tables := "mysql", "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE()"
	if engine == storage.PostgreSQL {
		driver, tables = "pgx", "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=current_schema()"
	}
	for _, db := range []string{source, target, repeat} {
		conn, err := sql.Open(driver, db)
		if err != nil {
			t.Fatal("could not open the disposable theme fixture")
		}
		var count int
		err = conn.QueryRowContext(ctx, tables).Scan(&count)
		conn.Close()
		if err != nil || count != 0 {
			t.Fatal("theme fixtures must begin with empty databases")
		}
	}
	run(prior, sourceFile, "migrate")
	run(prior, sourceFile, "demo", "--locale", "en")
	roleArgs := []string{"--site-id", site.String(), "--role", legacyRole}
	var priorRole storage.RoleDefinition
	read(run(prior, sourceFile, append([]string{"role", "set", "--expected-version", "0", "--label", "Retained editor",
		"--capability", "content.read_draft", "--capability", "content.edit", "--capability", "content.preview",
		"--capability", "content.publish", "--capability", "discussion.moderate"}, roleArgs...)...), &priorRole)
	library, private := filepath.Join(work, "installed"), filepath.Join(work, "private")
	check(os.Mkdir(private, 0o700))
	parentID, childID, unusedID := "rehearsal.parent", "rehearsal.child", "rehearsal.unused"
	write("parent/theme.json", `{"id":"rehearsal.parent","version":"1.0.0","theme_api":"1.0.0","assets":{"reading.css":"assets/reading.css"}}`)
	write("parent/templates/single.html", `<!doctype html><html><head>{{.Head}}</head><body>Legacy parent release: {{.Content.Title}}</body></html>`)
	write("parent/assets/reading.css", "article { color: navy; }")
	write("child/theme.json", `{"id":"rehearsal.child","version":"1.0.0","theme_api":"1.0.0","parent":{"id":"rehearsal.parent","version":"1.0.0"}}`)
	write("child/templates/single.html", `<!doctype html><html><head>{{.Head}}</head><body>Legacy child release: {{.Content.Title}}</body></html>`)
	write("unused/theme.json", `{"id":"rehearsal.unused","version":"1.0.0","theme_api":"1.0.0"}`)
	write("unused/templates/single.html", `<h1>{{.Content.Title}}</h1>`)
	for _, name := range []string{"parent", "child", "unused"} {
		run(prior, sourceFile, "theme", "install", "--themes-dir", library, "--source", filepath.Join(work, name))
	}
	activate := func(id, generation string) {
		run(prior, sourceFile, "theme", "activate", "--themes-dir", library, "--site-id", site.String(),
			"--id", id, "--version", "1.0.0", "--expected-generation", generation)
	}
	activate(parentID, "0")
	activate(childID, "1")
	status := func(binary, dsnFile string) storage.ThemeState {
		t.Helper()
		var state storage.ThemeState
		read(run(binary, dsnFile, "theme", "status", "--site-id", site.String()), &state)
		return state
	}
	legacy := status(prior, sourceFile)
	if legacy.Generation != 2 || legacy.Active == nil || legacy.Active.ID != childID ||
		legacy.Previous == nil || legacy.Previous.ID != parentID || legacy.ActorID != nil {
		t.Fatal("prior CLI did not create the parent/child theme selection")
	}
	run(candidate, sourceFile, "migrate")
	run(candidate, sourceFile, "check")
	if migrated := status(candidate, sourceFile); !reflect.DeepEqual(migrated, legacy) {
		t.Fatal("migration changed the active/previous theme or fabricated a legacy actor")
	}
	checkRoles := func(dsnFile string, wantManager storage.RoleDefinition) {
		t.Helper()
		var retained, managed storage.RoleDefinition
		read(run(candidate, dsnFile, append([]string{"role", "show"}, roleArgs...)...), &retained)
		read(run(candidate, dsnFile, "role", "show", "--site-id", site.String(), "--role", managerRole), &managed)
		if !reflect.DeepEqual(retained, priorRole) || !reflect.DeepEqual(managed, wantManager) {
			t.Fatal("retained role bits or theme manager grant changed")
		}
	}
	var themeRole storage.RoleDefinition
	read(run(candidate, sourceFile, "role", "set", "--site-id", site.String(), "--role", managerRole, "--label", "Theme manager",
		"--capability", "content.read_draft", "--capability", "site.manage_themes", "--expected-version", "0"), &themeRole)
	if !slices.Equal(themeRole.Capabilities, []string{"content.read_draft", "site.manage_themes"}) {
		t.Fatal("candidate assigned unexpected theme manager capabilities")
	}
	checkRoles(sourceFile, themeRole)
	password := uuid.NewString()
	run(candidate, sourceFile, "user", "create", "--site-id", site.String(), "--username", manager,
		"--role", managerRole, "--password-file", write("manager-password", password))
	signIn := func(dsn string, revoked ...string) (string, uuid.UUID) {
		t.Helper()
		store, err := storage.Open(ctx, engine, dsn)
		check(err)
		defer store.Close()
		identity := access.New(store)
		for _, token := range revoked {
			if _, err := identity.Authenticate(ctx, site, token); !errors.Is(err, access.ErrCredentials) {
				t.Fatal("an earlier installation session remained valid after restore")
			}
		}
		session, err := identity.SignIn(ctx, site, manager, password)
		check(err)
		p, err := identity.Authenticate(ctx, site, session.Token)
		check(err)
		if p.Role != managerRole || !p.Allows(access.ManageThemes, "", uuid.Nil) || p.Allows(access.Operate, "", uuid.Nil) {
			t.Fatal("authenticated theme manager lost its narrow authority")
		}
		return session.Token, p.UserID
	}
	token, actor := signIn(source)
	if !t.Run("managed_changes", func(t *testing.T) {
		desk := releaseDesk(t, candidate, engine, sourceFile, host, token, "--themes-dir", library, "--private-files-dir", private)
		_, raw := desk(http.MethodGet, "desk.example", "/api/v1/themes/selection", "", "", "", http.StatusOK)
		var state storage.ThemeState
		if err := json.Unmarshal(raw, &state); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(state, legacy) {
			t.Fatal("upgraded selection endpoint lost a legacy receipt")
		}
		patch, err := json.Marshal(legacy.Previous)
		check(err)
		desk(http.MethodPut, "desk.example", "/api/v1/themes/selection", string(patch), `"2"`, "", http.StatusOK)
		desk(http.MethodPost, "desk.example", "/api/v1/themes/selection/rollback", "{}", `"3"`, "", http.StatusOK)
	}) {
		t.FailNow()
	}
	want := storage.ThemeState{Generation: 4, Active: legacy.Active, Previous: legacy.Previous, ActorID: &actor}
	if got := status(candidate, sourceFile); !reflect.DeepEqual(got, want) {
		t.Fatal("managed activation and rollback did not record the theme manager")
	}
	checkAudit := func(dsn string) {
		t.Helper()
		conn, err := sql.Open(driver, dsn)
		if err != nil {
			t.Fatal("could not open the disposable theme audit fixture")
		}
		defer conn.Close()
		rows, err := conn.QueryContext(ctx, "SELECT generation, actor_id FROM theme_activations ORDER BY generation")
		check(err)
		defer rows.Close()
		var seen int
		for rows.Next() {
			var generation int
			var who uuid.NullUUID
			check(rows.Scan(&generation, &who))
			seen++
			if generation != seen || seen <= 2 && who.Valid || seen > 2 && (!who.Valid || who.UUID != actor) {
				t.Fatal("theme audit did not keep both legacy nil actors and both manager events")
			}
		}
		check(rows.Err())
		if seen != 4 {
			t.Fatal("theme audit lost a legacy or managed decision")
		}
	}
	checkAudit(source)
	files := themeFixtureFiles(t, library)
	for _, re := range []struct {
		name, db, credentials, input, inputThemes, inputPrivate string
	}{
		{"restore", target, targetFile, sourceFile, library, private},
		{"restore-again", repeat, repeatFile, targetFile, filepath.Join(work, "restore-assets", backup.ThemesDirectory),
			filepath.Join(work, "restore-assets", backup.PrivateDirectory)},
	} {
		bundle, assets := filepath.Join(work, re.name+"-bundle"), filepath.Join(work, re.name+"-assets")
		run(candidate, re.input, "backup", "--site-id", site.String(), "--output", bundle,
			"--themes-dir", re.inputThemes, "--private-files-dir", re.inputPrivate)
		run(candidate, re.credentials, "restore", "--input", bundle, "--assets-dir", assets)
		run(candidate, re.credentials, "restore", "finish", "--site-id", site.String(), "--assets-dir", assets)
		run(candidate, re.credentials, "check")
		checkRoles(re.credentials, themeRole)
		checkAudit(re.db)
		if got := status(candidate, re.credentials); !reflect.DeepEqual(got, want) {
			t.Fatal("native restore lost the active/previous theme, generation or actor")
		}
		restoredPath := filepath.Join(assets, backup.ThemesDirectory)
		if restoredFiles := themeFixtureFiles(t, restoredPath); !reflect.DeepEqual(restoredFiles, files) {
			t.Fatal("native restore changed the installed immutable theme files")
		}
		repo, err := themes.Open(restoredPath)
		check(err)
		items, next, err := repo.List(ctx, "", 3)
		if err != nil || len(items) != 3 || next != "" || items[2].ID != unusedID {
			t.Fatal("restored theme catalog lost an installed release")
		}
		child, err := repo.Validate(*want.Active)
		check(err)
		if child.Parent == nil || *child.Parent != *want.Previous {
			t.Fatal("restored child lost its exact installed parent digest")
		}
		newToken, restoredActor := signIn(re.db, token)
		if restoredActor != actor {
			t.Fatal("restored theme manager belongs to a different account")
		}
		if !t.Run(re.name, func(t *testing.T) {
			desk := releaseDesk(t, candidate, engine, re.credentials, host, newToken,
				"--themes-dir", restoredPath, "--private-files-dir", filepath.Join(assets, backup.PrivateDirectory))
			ref, err := json.Marshal(want.Active)
			if err != nil {
				t.Fatal(err)
			}
			_, raw := desk(http.MethodPut, "desk.example", "/api/v1/themes/selection", string(ref), `"4"`, "", http.StatusOK)
			var active storage.ThemeState
			if err := json.Unmarshal(raw, &active); err != nil || !reflect.DeepEqual(active, want) {
				t.Fatal("the reauthenticated manager could not retain the restored selection")
			}
			_, page := desk(http.MethodGet, "public.example", "/en/resources/field-guide", "", "", "", http.StatusOK)
			if !bytes.Contains(page, []byte("Legacy child release: Field guide")) {
				t.Fatal("restored public page did not render the selected child theme")
			}
		}) {
			t.FailNow()
		}
		token = newToken
	}
}

func themeFixtureFiles(t *testing.T, dir string) map[string][32]byte {
	t.Helper()
	files := make(map[string][32]byte)
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		name, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[name] = sha256.Sum256(content)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("the installed theme directory has no files")
	}
	return files
}
