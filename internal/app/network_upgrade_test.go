package app

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/storage"
)

func TestNetworkUpgradeManifest(t *testing.T) {
	target := networkUpgradeTarget{SiteID: uuid.New(), Engine: storage.PostgreSQL, DSNFile: filepath.Join(t.TempDir(), "target.dsn")}
	entry, err := json.Marshal(target)
	if err != nil {
		t.Fatal(err)
	}
	valid := `{"sites":[` + string(entry) + `]}`
	parsed, err := parseNetworkUpgradeTargets([]byte(valid))
	if err != nil || parsed[target.SiteID] != target {
		t.Fatalf("valid target manifest: %+v, %v", parsed, err)
	}
	for _, input := range []string{
		`{}`, `null`, `{"sites":null}`, `{"sites":[null]}`, `{"sites":[],"sites":[]}`, valid + `{}`,
		`{"sites":[` + string(entry) + "," + string(entry) + `]}`,
		strings.Replace(valid, `"site_id":`, `"Site_ID":`, 1),
		strings.Replace(valid, `"engine":`, `"password":"redacted","engine":`, 1),
		strings.Replace(valid, `"postgres"`, `"unknown"`, 1),
		`{"sites":[{"site_id":"` + target.SiteID.String() + `","engine":"postgres","dsn_file":"relative.dsn"}]}`,
	} {
		if _, err := parseNetworkUpgradeTargets([]byte(input)); err == nil {
			t.Fatal("invalid target manifest was accepted")
		}
	}
	primary, pending := uuid.New(), uuid.New()
	entries := []storage.NetworkSite{{SiteID: target.SiteID}, {SiteID: primary}, {SiteID: pending, ProvisionState: "pending"}}
	if selected, err := selectNetworkUpgradeSites(entries, primary, parsed); err != nil || len(selected) != 1 || selected[0].SiteID != target.SiteID {
		t.Fatalf("unexpected selection %+v, %v", selected, err)
	}
	for _, excluded := range []uuid.UUID{primary, pending, uuid.New()} {
		parsed[excluded] = target
		if _, err := selectNetworkUpgradeSites(entries, primary, parsed); err == nil {
			t.Fatal("an out-of-scope target was accepted")
		}
		delete(parsed, excluded)
	}
	if _, err := selectNetworkUpgradeSites(entries, primary, nil); err == nil {
		t.Fatal("an incomplete target manifest was accepted")
	}
}

func TestNetworkUpgradeCLIContract(t *testing.T) {
	engine := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE"))
	primaryDSN, firstDSN := os.Getenv("PRESSPROUT_TEST_DSN"), os.Getenv("PRESSPROUT_TEST_DESTINATION_DSN")
	predecessor := os.Getenv("PRESSPROUT_TEST_NETWORK_UPGRADE_PREVIOUS")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || engine == "" || primaryDSN == "" || firstDSN == "" || predecessor == "" {
		t.Skip("requires paired disposable databases and a schema 190 or 193 predecessor binary")
	}
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	driver, primaryName, databaseDSN := networkProvisionFixtureDSN(t, engine, primaryDSN)
	_, firstName, _ := networkProvisionFixtureDSN(t, engine, firstDSN)
	if primaryName == firstName || primaryName != os.Getenv("PRESSPROUT_TEST_DATABASE") || !filepath.IsAbs(predecessor) {
		t.Fatal("requires independent disposable database fixtures and an absolute predecessor path")
	}
	broker, err := sql.Open(driver, primaryDSN)
	must(err)
	defer broker.Close()
	newDatabase := func() string {
		t.Helper()
		name := "ps_" + strings.ReplaceAll(uuid.NewString(), "-", "")
		_, err := broker.ExecContext(ctx, "CREATE DATABASE "+name)
		must(err)
		t.Cleanup(func() {
			broker, err := sql.Open(driver, primaryDSN)
			if err != nil {
				t.Error("could not open the disposable cleanup connection")
				return
			}
			defer broker.Close()
			if _, err := broker.Exec("DROP DATABASE " + name); err != nil {
				t.Error("could not drop the disposable network upgrade database")
			}
		})
		return databaseDSN(name)
	}
	secondDSN, unrelatedDSN := newDatabase(), newDatabase()
	dir := t.TempDir()
	write := func(name, data string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		must(os.WriteFile(path, []byte(data), 0600))
		return path
	}
	writeJSON := func(name string, data any) string {
		t.Helper()
		encoded, err := json.Marshal(data)
		must(err)
		return write(name, string(encoded))
	}
	primaryFile, firstFile := write("primary.dsn", primaryDSN), write("first.dsn", firstDSN)
	secondFile, unrelatedFile := write("second.dsn", secondDSN), write("unrelated.dsn", unrelatedDSN)
	password := uuid.NewString()
	passwordFile := write("password", password)
	const username = "upgrade-owner"
	flags := []string{"site", "init", "--username", username, "--password-file", passwordFile}
	run := func(file string, args ...string) ([]byte, error) {
		t.Helper()
		var out bytes.Buffer
		err := Run(ctx, append([]string{"pressprout", "--engine", string(engine), "--dsn-file", file}, args...), &out)
		return out.Bytes(), err
	}
	readVersion := func(dsn string) int {
		t.Helper()
		db, err := sql.Open(driver, dsn)
		must(err)
		defer db.Close()
		var version int
		var dirty bool
		must(db.QueryRowContext(ctx, "SELECT version,dirty FROM schema_migrations").Scan(&version, &dirty))
		if dirty {
			t.Fatal("unexpected dirty fixture")
		}
		return version
	}
	old := func(file string, args ...string) []byte {
		t.Helper()
		raw, err := exec.CommandContext(ctx, predecessor, append([]string{"--engine", string(engine), "--dsn-file", file}, args...)...).Output()
		must(err)
		return raw
	}
	installOld := func(file string) storage.InstalledSite {
		t.Helper()
		var installed storage.InstalledSite
		must(json.Unmarshal(old(file, flags...), &installed))
		return installed
	}
	raw, err := run(primaryFile, flags...)
	must(err)
	var home storage.InstalledSite
	must(json.Unmarshal(raw, &home))
	first, second := installOld(firstFile), installOld(secondFile)
	installOld(unrelatedFile)
	oldVersion := readVersion(firstDSN)
	if (oldVersion != 190 && oldVersion != 193) || readVersion(secondDSN) != oldVersion || readVersion(unrelatedDSN) != oldVersion {
		t.Fatal("all target installations must be on the supported predecessor schema")
	}
	primary, err := storage.Open(ctx, engine, primaryDSN)
	must(err)
	defer primary.Close()
	owner, err := primary.SiteUserCredential(ctx, home.SiteID, username)
	must(err)
	must(primary.EnableNetworkDirectory(ctx, home.SiteID, owner.UserID))
	digest := [32]byte{1}
	must(primary.CreateUserSession(ctx, home.SiteID, owner.UserID, 1, digest, time.Now().Add(time.Hour)))
	for _, item := range []struct {
		ids  storage.InstalledSite
		name string
	}{{first, "first"}, {second, "second"}} {
		_, err := primary.AddNetworkSite(ctx, home.SiteID, digest, storage.NetworkSite{SiteID: item.ids.SiteID, HostID: item.ids.HostID,
			DisplayName: item.name, PublicOrigin: "https://" + item.name + ".example", DeskOrigin: "https://desk." + item.name + ".example"})
		must(err)
	}
	_, err = primary.PrepareNetworkSite(ctx, home.SiteID, digest, "pending", "Pending",
		"https://pending.example", "https://desk.pending.example")
	must(err)

	secondStore, err := storage.Open(ctx, engine, secondDSN)
	must(err)
	defer secondStore.Close()
	editor, err := secondStore.SiteUserCredential(ctx, second.SiteID, username)
	must(err)
	const title, path = "Retained network article", "/en/retained-network-article"
	var draft contentReceipt
	must(json.Unmarshal(old(secondFile, "content", "create", "--file", writeJSON("draft.json", storage.CreateDraftInput{
		SiteID: second.SiteID, TypeID: second.PostTypeID, OwnerID: editor.UserID, EditorID: editor.UserID,
		Locale: "en", Title: title, Slug: "retained-network-article", Body: json.RawMessage(`[]`),
	})), &draft))
	old(secondFile, "content", "publish", "--file", writeJSON("publish.json", storage.PublishInput{
		PublicationChange: storage.PublicationChange{SiteID: second.SiteID, ActorID: editor.UserID, ContentID: draft.ContentID, ExpectedVersion: draft.Version},
		HostID:            second.HostID, Revision: draft.Revision, Path: path, Visibility: "public",
	}))
	must(secondStore.RestartReferenceUsageRebuild(ctx, second.SiteID))

	upgrade := func(file string) (map[uuid.UUID]networkUpgradeOutcome, error) {
		t.Helper()
		targets := []networkUpgradeTarget{{SiteID: second.SiteID, Engine: engine, DSNFile: secondFile}, {SiteID: first.SiteID, Engine: engine, DSNFile: file}}
		manifest := writeJSON("targets.json", map[string]any{"sites": targets})
		raw, err := run(primaryFile, "network", "upgrade", "--targets-file", manifest)
		var report struct{ Sites []networkUpgradeOutcome }
		must(json.Unmarshal(raw, &report))
		if len(report.Sites) != 2 || bytes.Compare(report.Sites[0].SiteID[:], report.Sites[1].SiteID[:]) >= 0 ||
			bytes.Contains(raw, []byte(secondDSN)) || bytes.Contains(raw, []byte(unrelatedFile)) {
			t.Fatal("unexpected network upgrade report shape, order or credential exposure")
		}
		return map[uuid.UUID]networkUpgradeOutcome{report.Sites[0].SiteID: report.Sites[0], report.Sites[1].SiteID: report.Sites[1]}, err
	}
	outcomes, err := upgrade(unrelatedFile)
	if err == nil || outcomes[first.SiteID].Reason != "installation_identity_mismatch" || outcomes[second.SiteID].Status != "upgraded" {
		t.Fatalf("partial upgrade produced %+v, %v", outcomes, err)
	}
	if readVersion(unrelatedDSN) != oldVersion || readVersion(firstDSN) != oldVersion {
		t.Fatal("the unrelated or omitted installation was migrated")
	}
	public, redirected, err := secondStore.ResolvePublic(ctx, second.SiteID, second.HostID, path)
	must(err)
	if redirected || public.ContentID != draft.ContentID || public.Title != title || public.Revision != draft.Revision {
		t.Fatalf("the upgrade changed the retained publication: %+v", public)
	}
	count, ready, err := secondStore.ReindexReferenceUsageBatch(ctx, second.SiteID)
	must(err)
	if count != 0 || !ready {
		t.Fatal("the coordinator did not finish the queued site-scoped rebuild")
	}
	outcomes, err = upgrade(firstFile)
	must(err)
	if outcomes[first.SiteID].Status != "upgraded" || outcomes[second.SiteID].Status != "already_current" {
		t.Fatalf("resumed upgrade produced %+v", outcomes)
	}
	outcomes, err = upgrade(firstFile)
	must(err)
	for _, outcome := range outcomes {
		if outcome.Status != "already_current" {
			t.Fatalf("a repeated upgrade was not idempotent: %+v", outcome)
		}
	}
	for _, file := range []string{firstFile, secondFile} {
		_, err := run(file, "check")
		must(err)
	}
	firstSQL, err := sql.Open(driver, firstDSN)
	must(err)
	defer firstSQL.Close()
	execSQL := func(query string) {
		t.Helper()
		_, err := firstSQL.ExecContext(ctx, query)
		must(err)
	}
	assertBlocked := func(reason string, version int, dirty bool) {
		t.Helper()
		outcomes, err := upgrade(firstFile)
		if err == nil || outcomes[first.SiteID].Reason != reason || outcomes[second.SiteID].Status != "already_current" {
			t.Fatalf("target guard produced %+v, %v", outcomes, err)
		}
		var gotVersion int
		var gotDirty bool
		must(firstSQL.QueryRowContext(ctx, "SELECT version,dirty FROM schema_migrations").Scan(&gotVersion, &gotDirty))
		if gotVersion != version || gotDirty != dirty {
			t.Fatal("the coordinator mutated a guarded migration journal")
		}
	}
	current := storage.RequiredSchemaVersion()
	execSQL("UPDATE schema_migrations SET dirty=TRUE")
	assertBlocked("migration_failed", current, true)
	execSQL(fmt.Sprintf("UPDATE schema_migrations SET dirty=FALSE, version=%d", current+1))
	assertBlocked("migration_failed", current+1, false)
	execSQL(fmt.Sprintf("UPDATE schema_migrations SET version=%d", current))
	execSQL(fmt.Sprintf("INSERT INTO pressprout_restore_state (singleton,site_id,cache_epoch,runtime_digest,phase) "+
		"VALUES (1,'%s','%s','fixture','restoring')", first.SiteID, uuid.New()))
	assertBlocked("restore_maintenance", current, false)
	if readVersion(unrelatedDSN) != oldVersion || readVersion(primaryDSN) != storage.RequiredSchemaVersion() {
		t.Fatal("the coordinator modified the wrong installation")
	}
	t.Logf("%s schema %d to %d preserved the publication, resumed the site rebuild, and refused unrelated and guarded targets", engine, oldVersion, current)
}
