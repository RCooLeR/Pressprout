package app

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/modules"
	"github.com/RCooLeR/Pressprout/internal/networkroutes"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestNetworkProvisionCLIContract(t *testing.T) {
	engine := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE"))
	primaryDSN, targetDSN := os.Getenv("PRESSPROUT_TEST_DSN"), os.Getenv("PRESSPROUT_TEST_DESTINATION_DSN")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || primaryDSN == "" || targetDSN == "" || engine == "" {
		t.Skip("network provisioning requires paired disposable databases")
	}
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	driver, primaryName, alternateDSN := networkProvisionFixtureDSN(t, engine, primaryDSN)
	_, targetName, _ := networkProvisionFixtureDSN(t, engine, targetDSN)
	if primaryName == targetName || primaryName != os.Getenv("PRESSPROUT_TEST_DATABASE") {
		t.Fatal("network provisioning requires distinct named disposable databases")
	}
	alternateName := "ps_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	alternate := alternateDSN(alternateName)
	broker, err := sql.Open(driver, primaryDSN)
	must(err)
	defer broker.Close()
	// Use an additional empty database on the same disposable server to prove
	// that the reservation is already bound before touching another target.
	_, err = broker.ExecContext(ctx, "CREATE DATABASE "+alternateName)
	must(err)
	defer func() {
		if _, err := broker.Exec("DROP DATABASE " + alternateName); err != nil {
			t.Error("could not remove the alternate disposable database")
		}
	}()
	dir := t.TempDir()
	write := func(name, data string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		must(os.WriteFile(path, []byte(data), 0o600))
		return path
	}
	primaryFile, targetFile, alternateFile := write("primary.dsn", primaryDSN), write("target.dsn", targetDSN), write("alternate.dsn", alternate)
	password, replacement := uuid.NewString(), uuid.NewString()
	passwordFile, replacementFile := write("operator.credential", password), write("replacement.credential", replacement)
	run := func(args ...string) ([]byte, error) {
		var output bytes.Buffer
		err := Run(ctx, append([]string{"pressprout", "--engine", string(engine), "--dsn-file", primaryFile}, args...), &output)
		return output.Bytes(), err
	}
	provision := func(key, file, account, credential string) (storage.NetworkSite, error) {
		var receipt storage.NetworkSite
		data, err := run("network", "provision", "--key", key, "--target-engine", string(engine), "--target-dsn-file", file,
			"--username", account, "--password-file", credential)
		if err == nil {
			err = json.Unmarshal(data, &receipt)
		}
		return receipt, err
	}
	var home storage.InstalledSite
	output, err := run("site", "init", "--username", "network-owner", "--password-file", passwordFile, "--modules", "analytics,collaboration,network")
	must(err)
	must(json.Unmarshal(output, &home))
	primary, err := storage.Open(ctx, engine, primaryDSN)
	must(err)
	defer primary.Close()
	operator, err := primary.SiteAccountID(ctx, home.SiteID, "network-owner")
	must(err)
	_, err = run("network", "enable", "--user-id", operator.String())
	must(err)
	primaryHTTP := networkProvisionFixtureHTTP(t, primary, home, "source")
	operatorCookie := primaryHTTP.login(t, "network-owner", password)
	reserve := func(key, name, subdomain string) storage.NetworkSite {
		t.Helper()
		request := map[string]string{"key": key, "display_name": name, "public_origin": "https://" + subdomain + ".example",
			"desk_origin": "https://desk." + subdomain + ".example"}
		var row storage.NetworkSite
		primaryHTTP.do(t, operatorCookie, http.MethodPost, "/api/v1/network/provisions", request, 0, http.StatusOK, &row)
		if row.ProvisionState != "pending" || row.ProvisionKey != key || row.SiteID == home.SiteID || row.SiteID == uuid.Nil ||
			row.HostID == home.HostID || row.HostID == uuid.Nil {
			t.Fatalf("reservation failed to assign new target identities: %+v", row)
		}
		return row
	}
	plan := reserve("initial-site", "Destination journal", "target")
	if retry := reserve("initial-site", "Destination journal", "target"); retry != plan {
		t.Fatal("repeating the reservation changed its assigned identity")
	}
	if _, err := provision(plan.ProvisionKey, primaryFile, "target-owner", passwordFile); !errors.Is(err, storage.ErrSiteInstallOccupied) {
		t.Fatalf("provisioning against the installed primary returned %v", err)
	}
	if existing, err := primary.InstalledSite(ctx); err != nil || existing != home {
		t.Fatal("attempt against the primary changed its installation receipt")
	}
	target, err := storage.Open(ctx, engine, targetDSN)
	must(err)
	defer target.Close()
	_, err = run("network", "disable")
	must(err)
	if _, err := provision(plan.ProvisionKey, targetFile, "target-owner", passwordFile); err == nil {
		t.Fatal("provisioning continued with the primary's directory disabled")
	}
	if err := target.CheckSchema(ctx); err == nil {
		t.Fatal("disabled primary caused an empty destination to migrate")
	}
	_, err = run("network", "enable", "--user-id", operator.String())
	must(err)

	const workers = 3
	var calls sync.WaitGroup
	results := make(chan storage.NetworkSite, workers)
	failures := make(chan error, workers)
	for range workers {
		calls.Go(func() {
			row, err := provision(plan.ProvisionKey, targetFile, "target-owner", passwordFile)
			results <- row
			failures <- err
		})
	}
	calls.Wait()
	var committed storage.NetworkSite
	for range workers {
		must(<-failures)
		receipt := <-results
		if receipt.SiteID != plan.SiteID || receipt.HostID != plan.HostID || receipt.ProvisionState != "installed" {
			t.Fatalf("concurrent provisioning did not return the assigned site: %+v", receipt)
		}
		if committed != (storage.NetworkSite{}) && receipt != committed {
			t.Fatal("concurrent retries returned different committed receipts")
		}
		committed = receipt
	}
	retry, err := provision(plan.ProvisionKey, targetFile, "replacement-owner", replacementFile)
	must(err)
	if retry != committed {
		t.Fatal("provisioning retry changed the ready directory entry")
	}
	targetReceipt, err := target.InstalledSite(ctx)
	must(err)
	if targetReceipt.SiteID != plan.SiteID || targetReceipt.HostID != plan.HostID {
		t.Fatal("target did not retain its reserved identity")
	}
	if _, err := access.New(target).SignIn(ctx, targetReceipt.SiteID, "replacement-owner", replacement); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("retry changed the target's credentials: %v", err)
	}
	alternateStore, err := storage.Open(ctx, engine, alternate)
	must(err)
	defer alternateStore.Close()
	if _, err := provision(plan.ProvisionKey, alternateFile, "alternate-owner", passwordFile); err == nil {
		t.Fatal("ready reservation provisioned a different database")
	}
	if err := alternateStore.CheckSchema(ctx); err == nil {
		t.Fatal("a bound key migrated another database")
	}

	// Stop at the durable boundary in the middle of a provision, after the
	// target commits and before the primary marks that reservation ready.
	recovery := reserve("recover-site", "Interrupted journal", "interrupted")
	binding, err := alternateStore.ProvisionDestination(ctx, alternate)
	must(err)
	_, err = primary.BindNetworkProvision(ctx, home.SiteID, recovery.ProvisionKey, recovery.SiteID, binding)
	must(err)
	registry, err := modules.Compile()
	must(err)
	must(prepareSiteSchema(ctx, alternateStore, engine, alternate, registry))
	verifier, err := access.NewPasswordVerifier(password)
	must(err)
	interrupted, err := alternateStore.InstallNetworkSite(ctx, "recovered-owner", verifier, recovery.SiteID, recovery.HostID, builtinmodules.Defaults())
	must(err)
	if pending, err := primary.NetworkProvision(ctx, home.SiteID, recovery.ProvisionKey); err != nil || pending.ProvisionState != "pending" {
		t.Fatalf("durable target belonged to a non-pending fixture: %+v %v", pending, err)
	}
	ready, err := provision(recovery.ProvisionKey, alternateFile, "replacement-owner", replacementFile)
	must(err)
	if ready.ProvisionState != "installed" || ready.SiteID != interrupted.SiteID || ready.HostID != interrupted.HostID {
		t.Fatalf("retry did not recover the committed destination: %+v", ready)
	}
	_, err = access.New(alternateStore).SignIn(ctx, interrupted.SiteID, "recovered-owner", password)
	must(err)
	if _, err := provision(plan.ProvisionKey, alternateFile, "alternate-owner", passwordFile); !errors.Is(err, storage.ErrSiteInstallOccupied) {
		t.Fatalf("other installed destination unexpectedly accepted the reservation: %v", err)
	}

	primaryHTTP.do(t, operatorCookie, http.MethodPost, "/api/v1/network/sites/"+ready.SiteID.String()+"/activate", map[string]uuid.UUID{"host_id": ready.HostID}, ready.Version, http.StatusOK, &ready)
	if ready.ProvisionState != "ready" || ready.Version != 3 {
		t.Fatalf("activation failed: %+v", ready)
	}
	primaryHTTP.do(t, operatorCookie, http.MethodDelete, "/api/v1/network/sites/"+ready.SiteID.String(), map[string]uuid.UUID{"host_id": ready.HostID}, ready.Version, http.StatusNoContent, nil)
	primaryHTTP.do(t, operatorCookie, http.MethodPost, "/api/v1/network/provisions", map[string]string{
		"key": "duplicate-desk", "display_name": "Rejected", "public_origin": plan.DeskOrigin + ":8443", "desk_origin": "https://newdesk.example",
	}, 0, http.StatusConflict, nil)
	snapshot, err := primary.NetworkDirectorySnapshot(ctx, home.SiteID)
	must(err)
	manifest := map[uuid.UUID]networkUpgradeTarget{plan.SiteID: {SiteID: plan.SiteID}}
	selected, err := selectNetworkUpgradeSites(snapshot, home.SiteID, manifest)
	must(err)
	if len(selected) != 1 || selected[0].SiteID != plan.SiteID {
		t.Fatalf("unexpected remaining targets: %+v", selected)
	}
	_, err = networkroutes.Caddyfile(snapshot, []byte(`{"sites":[{"site_id":"`+plan.SiteID.String()+`","upstream":"127.0.0.1:9000"}]}`))
	must(err)
	if _, err := networkroutes.Caddyfile(snapshot, []byte(`{"sites":[]}`)); err != nil {
		t.Fatalf("installed site must allow deferred routing: %v", err)
	}
	primaryHTTP.do(t, operatorCookie, http.MethodPost, "/api/v1/network/sites/"+retry.SiteID.String()+"/activate", map[string]uuid.UUID{"host_id": retry.HostID}, retry.Version, http.StatusOK, &retry)
	if retry.ProvisionState != "ready" {
		t.Fatalf("expected ready destination: %+v", retry)
	}
	snapshot, err = primary.NetworkDirectorySnapshot(ctx, home.SiteID)
	must(err)
	if _, err := networkroutes.Caddyfile(snapshot, []byte(`{"sites":[]}`)); err == nil {
		t.Fatal("missing backend accepted")
	}
	if receipt, err := alternateStore.InstalledSite(ctx); err != nil || receipt.SiteID != ready.SiteID {
		t.Fatal("unregister changed destination")
	}
	reserve("recover-site", "Replacement", "interrupted")

	targetHTTP := networkProvisionFixtureHTTP(t, target, targetReceipt, "target")
	targetCookie := targetHTTP.login(t, "target-owner", password)
	primaryHTTP.publish(t, operatorCookie, home.PostTypeID, "Northern field journal", "north")
	targetHTTP.publish(t, targetCookie, targetReceipt.PostTypeID, "Southern field journal", "south")
	for _, check := range []struct {
		server      provisionHTTP
		want, other string
	}{
		{primaryHTTP, "Northern field journal", "Southern field journal"},
		{targetHTTP, "Southern field journal", "Northern field journal"},
	} {
		rendered := check.server.do(t, nil, http.MethodGet, "/_pressprout/en/search?q=journal", nil, 0, http.StatusOK, nil)
		if !strings.Contains(rendered.Body.String(), check.want) || strings.Contains(rendered.Body.String(), check.other) {
			t.Fatal("public search included content outside its installation")
		}
	}
	t.Log("reservation, occupied targets, disabled primary, concurrent provisioning, committed-target recovery, independent credentials and public search passed")
}

func networkProvisionFixtureDSN(t *testing.T, engine storage.Engine, dsn string) (string, string, func(string) string) {
	t.Helper()
	fixtureName := regexp.MustCompile(`^ps_[a-f0-9]{32}$`)
	if engine == storage.PostgreSQL {
		config, err := pgx.ParseConfig(dsn)
		if err != nil || config.Host != "127.0.0.1" || config.Port != 5432 || len(config.Fallbacks) != 0 || !fixtureName.MatchString(config.Database) {
			t.Fatal("invalid disposable PostgreSQL database settings")
		}
		return "pgx", config.Database, func(name string) string {
			return strings.Replace(dsn, "/"+config.Database, "/"+name, 1)
		}
	}
	config, err := mysql.ParseDSN(dsn)
	if (engine != storage.MySQL && engine != storage.MariaDB) || err != nil ||
		config.Net != "tcp" || config.Addr != "127.0.0.1:3306" || !fixtureName.MatchString(config.DBName) {
		t.Fatal("invalid disposable MySQL-family database settings")
	}
	return "mysql", config.DBName, func(name string) string {
		copy := config.Clone()
		copy.DBName = name
		return copy.FormatDSN()
	}
}

type provisionHTTP struct {
	handler      http.Handler
	desk, public string
}

func networkProvisionFixtureHTTP(t *testing.T, store *storage.Store, install storage.InstalledSite, host string) provisionHTTP {
	t.Helper()
	public, desk := "https://"+host+".example", "https://desk."+host+".example"
	handler, err := siteHandler(t.Context(), install.SiteID, install.HostID, store,
		siteConfig{public: public, admin: desk, themesDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	return provisionHTTP{handler, desk, public}
}

func (server provisionHTTP) do(t *testing.T, cookie *http.Cookie, method, path string, input any, version int64, status int, output any) *httptest.ResponseRecorder {
	t.Helper()
	var raw []byte
	if input != nil {
		var err error
		raw, err = json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
	}
	origin := server.public
	if strings.HasPrefix(path, "/api/") {
		origin = server.desk
	}
	req := httptest.NewRequestWithContext(t.Context(), method, origin+path, bytes.NewReader(raw))
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", origin)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if version != 0 {
		req.Header.Set("If-Match", strconv.Quote(strconv.FormatInt(version, 10)))
	}
	response := httptest.NewRecorder()
	server.handler.ServeHTTP(response, req)
	if response.Code != status {
		t.Fatalf("%s %s returned %d, expected %d: %s", method, path, response.Code, status, response.Body)
	}
	if output != nil {
		if err := json.Unmarshal(response.Body.Bytes(), output); err != nil {
			t.Fatal(err)
		}
	}
	return response
}

func (server provisionHTTP) login(t *testing.T, username, password string) *http.Cookie {
	t.Helper()
	response := server.do(t, nil, http.MethodPost, "/api/v1/session", map[string]string{"username": username, "password": password}, 0, http.StatusOK, nil)
	if cookies := response.Result().Cookies(); len(cookies) != 0 {
		return cookies[0]
	}
	t.Fatal("successful login returned no session cookie")
	return nil
}

func (server provisionHTTP) publish(t *testing.T, cookie *http.Cookie, kind uuid.UUID, title, slug string) {
	t.Helper()
	var draft storage.ContentStatus
	server.do(t, cookie, http.MethodPost, "/api/v1/content", map[string]any{
		"type_id": kind, "locale": "en", "title": title, "slug": slug, "body": []any{}, "values": []any{},
	}, 0, http.StatusCreated, &draft)
	server.do(t, cookie, http.MethodPost, "/api/v1/content/"+draft.ContentID.String()+"/publication", map[string]any{
		"revision": draft.DraftRevision, "path": "/en/" + slug, "visibility": "public",
	}, draft.Version, http.StatusOK, nil)
}
