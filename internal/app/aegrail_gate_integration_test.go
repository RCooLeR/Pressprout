package app

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	gate "github.com/RCooLeR/AegrailGate"
	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestAegrailGateHTTPStack uses only a dedicated disposable loopback database.
// The marker is a deterministic demo rule, never an attack payload.
func TestAegrailGateHTTPStack(t *testing.T) {
	name := os.Getenv("PRESSPROUT_TEST_DATABASE")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || !regexp.MustCompile(`^ps_(gate_http|[a-f0-9]{32})$`).MatchString(name) {
		t.Skip("requires a dedicated disposable database, ps_gate_http or one of the storage runner")
	}
	dsn := os.Getenv("PRESSPROUT_TEST_DSN")
	parsed, err := url.Parse(dsn)
	if err != nil || parsed.Hostname() != "127.0.0.1" || parsed.Path != "/"+name {
		t.Fatal("expected dedicated loopback PostgreSQL fixture")
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx := t.Context()
	check(storage.Migrate(ctx, storage.PostgreSQL, dsn))
	db, err := storage.Open(ctx, storage.PostgreSQL, dsn)
	check(err)
	t.Cleanup(func() { _ = db.Close() })
	site, other, host, typ := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	identity, password := access.New(db), uuid.NewString()
	actor, err := identity.CreateUser(ctx, site, "gate-admin", password, access.Admin, "", true)
	check(err)
	_, err = identity.CreateUser(ctx, site, "gate-editor", password, access.Editor, "", false)
	check(err)
	_, err = identity.CreateUser(ctx, other, "gate-other", password, access.Admin, "", true)
	check(err)
	check(db.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "qa", Key: "gate", Label: "Gate fixture"}))
	draft, err := db.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Harmless Gate fixture", Slug: "gate-fixture", Body: json.RawMessage(`[]`)})
	check(err)
	_, err = db.Publish(ctx, storage.PublishInput{SiteID: site, ContentID: draft.ContentID, ActorID: actor, HostID: host, ExpectedVersion: 1, Revision: 1, Path: "/en/gate-fixture", Visibility: "public"})
	check(err)
	state := filepath.Join(t.TempDir(), "gate.json")
	guard, err := gate.OpenDemo(state, []string{site.String(), other.String()})
	check(err)
	server := httptest.NewUnstartedServer(nil)
	_, port, err := net.SplitHostPort(server.Listener.Addr().String())
	check(err)
	public, desk, themesDir := "http://public.localhost:"+port, "http://desk.localhost:"+port, filepath.Join(t.TempDir(), "themes")
	h, err := siteHandler(ctx, site, host, db, siteConfig{public: public, admin: desk, gate: guard, themesDir: themesDir})
	check(err)
	server.Config.Handler = h
	server.Start()
	t.Cleanup(server.Close)
	const endpoint = "/api/v1/security/aegrail-gate"
	call := func(method, host, path, token, origin, contentType string, body []byte, marker bool, want int) []byte {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, server.URL+path, bytes.NewReader(body))
		check(err)
		req.Host = host + ":" + port
		if token != "" {
			req.AddCookie(&http.Cookie{Name: "pressprout_dev", Value: token})
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		req.Header.Set("Accept", "application/json")
		if marker {
			req.Header.Set("X-AegrailGate-Demo", "marker")
		}
		res, err := server.Client().Do(req)
		check(err)
		defer res.Body.Close()
		raw, err := io.ReadAll(res.Body)
		check(err)
		if res.StatusCode != want {
			t.Fatalf("%s %s (%s): HTTP %d, want %d", method, path, host, res.StatusCode, want)
		}
		return raw
	}
	login := func(name string) string {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"username": name, "password": password})
		req, err := http.NewRequestWithContext(ctx, "POST", server.URL+"/api/v1/session", bytes.NewReader(body))
		check(err)
		req.Host = "desk.localhost:" + port
		req.Header.Set("Origin", desk)
		req.Header.Set("Content-Type", "application/json")
		res, err := server.Client().Do(req)
		check(err)
		defer res.Body.Close()
		if res.StatusCode != 200 {
			t.Fatalf("normal login HTTP %d", res.StatusCode)
		}
		for _, c := range res.Cookies() {
			if c.Name == "pressprout_dev" {
				return c.Value
			}
		}
		t.Fatal("missing normal session cookie")
		return ""
	}
	admin, editor := login("gate-admin"), login("gate-editor")
	if os.Getenv("PRESSPROUT_TEST_GATE_BROWSER") == "1" {
		command := exec.CommandContext(ctx, "node", "-e", `
const {chromium}=require('playwright');
(async()=>{
 const browser=await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL || 'chrome',args:['--host-resolver-rules=MAP desk.localhost 127.0.0.1']});
 try {
  const context=await browser.newContext({locale:'en-US'});
  await context.addCookies([{name:'pressprout_dev',value:process.env.GATE_QA_SESSION,url:process.env.GATE_QA_ORIGIN,httpOnly:true,sameSite:'Lax'}]);
  const page=await context.newPage();page.setDefaultTimeout(10000);
  await page.goto(process.env.GATE_QA_ORIGIN+'/admin/security');
  await page.getByRole('list',{name:'Security at a glance',exact:true}).getByText('Detect only',{exact:true}).waitFor();
  await page.getByRole('heading',{name:'Aegrail Gate firewall',exact:true}).waitFor();
  // The Status screen changes the mode through Gate's versioned JSON apply, then restores it.
  await page.getByRole('button',{name:'Switch to enforce',exact:true}).click();
  await page.getByRole('group',{name:'Refuse requests that match a detector from now on?'}).getByRole('button',{name:'Switch to enforce',exact:true}).click();
  await page.getByText('Firewall policy saved.',{exact:true}).waitFor();
  await page.getByRole('list',{name:'Security at a glance',exact:true}).getByText('Enforcing',{exact:true}).waitFor();
  await page.getByRole('button',{name:'Switch to detect only',exact:true}).click();
  await page.getByRole('group',{name:'Stop refusing requests that match a detector?'}).getByRole('button',{name:'Switch to detect only',exact:true}).click();
  await page.getByRole('list',{name:'Security at a glance',exact:true}).getByText('Detect only',{exact:true}).waitFor();
  await page.goto(process.env.GATE_QA_ORIGIN+'/admin/security/aegrail-gate');
  await page.getByRole('heading',{name:'Aegrail Gate',exact:true}).waitFor();
  const panel=page.frameLocator('iframe[title="Aegrail Gate"]');
  await panel.getByLabel('Policy mode',{exact:true}).waitFor();
  const [validation]=await Promise.all([page.waitForResponse(response=>response.url().includes('/security/aegrail-gate') && response.request().method()==='POST'),panel.getByRole('button',{name:'Validate',exact:true}).click()]);
  if(validation.status()!==200) throw new Error('Native policy POST HTTP '+validation.status()+'; origin='+validation.request().headers()['origin']);
  await panel.getByRole('status').filter({hasText:'Validation passed'}).waitFor();
  await panel.getByRole('link',{name:'Live traffic',exact:true}).click();
  await panel.getByRole('heading',{name:'Live traffic',exact:true}).waitFor();
  const publicPage=await context.newPage();
  const publicResponse=await publicPage.goto(process.env.GATE_QA_PUBLIC+'/en/gate-fixture');
  if(publicResponse.status()!==200)throw Error('ordinary public request failed');
  const requestID=publicResponse.headers()['x-request-id'];
  if(!requestID)throw Error('missing inspected public request ID');
  await panel.getByText(requestID,{exact:true}).waitFor({timeout:14000});
  await publicPage.close();
  // The desk renders the same live traffic from Gate's JSON state.
  await page.goto(process.env.GATE_QA_ORIGIN+'/admin/security/traffic');
  await page.getByRole('table',{name:'Live traffic',exact:true}).getByText(requestID,{exact:true}).waitFor();
  console.log('Desk Security screens, embedded panel forms and live traffic passed.');
 }finally{await browser.close();}
})().catch(error=>{console.error(String(error.message).split(process.env.GATE_QA_SESSION).join('[session]'));process.exitCode=1});
`)
		command.Dir, err = filepath.Abs(filepath.Join("..", "..", "admin"))
		check(err)
		command.Env = append(os.Environ(), "GATE_QA_SESSION="+admin, "GATE_QA_ORIGIN="+desk, "GATE_QA_PUBLIC="+public)
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("browser smoke: %s", output)
		}
		t.Log(string(output))
	}
	foreign, err := identity.SignIn(ctx, other, "gate-other", password)
	check(err)
	call("GET", "desk.localhost", "/admin/", "", "", "", nil, false, 200)
	call("GET", "desk.localhost", "/admin/admin.js", "", "", "", nil, false, 200)
	call("GET", "desk.localhost", endpoint, "", "", "", nil, false, 401)
	call("GET", "desk.localhost", endpoint, editor, "", "", nil, false, 403)
	call("GET", "desk.localhost", endpoint, foreign.Token, "", "", nil, false, 401)
	call("GET", "public.localhost", endpoint, admin, "", "", nil, false, 404)
	call("POST", "desk.localhost", endpoint, admin, "", "application/json", []byte(`{}`), false, 403)
	call("POST", "desk.localhost", endpoint, admin, "http://foreign.localhost", "application/json", []byte(`{}`), false, 403)
	raw := call("GET", "desk.localhost", endpoint, admin, "", "", nil, false, 200)
	if strings.Contains(string(raw), other.String()) {
		t.Fatal("foreign site leaked")
	}
	version := func() int64 {
		t.Helper()
		raw := call("GET", "desk.localhost", endpoint, admin, "", "", nil, false, 200)
		var snapshot struct {
			Sites []struct {
				Active struct {
					Version int64 `json:"version"`
				} `json:"active"`
			} `json:"sites"`
		}
		check(json.Unmarshal(raw, &snapshot))
		if len(snapshot.Sites) != 1 {
			t.Fatal("expected one scoped site")
		}
		return snapshot.Sites[0].Active.Version
	}
	policy := gate.Policy{SchemaVersion: 1, Mode: "detect-only"}
	mutate := func(action string, p gate.Policy, want int) {
		t.Helper()
		body, err := json.Marshal(map[string]any{"site_id": site.String(), "expected_version": version(), "action": action, "policy": p})
		check(err)
		call("POST", "desk.localhost", endpoint, admin, desk, "application/json", body, false, want)
	}
	call("GET", "public.localhost", "/en/gate-fixture", "", "", "", nil, false, 200)
	call("GET", "public.localhost", "/en/gate-fixture", "", "", "", nil, true, 200)
	policy.Mode = "enforce"
	mutate("apply", policy, 200)
	call("GET", "public.localhost", "/en/gate-fixture", "", "", "", nil, true, 403)
	call("GET", "desk.localhost", endpoint, admin, "", "", nil, true, 200)
	call("GET", "public.localhost", "/en/gate-fixture", "", "", "", nil, false, 200)
	invalid := policy
	invalid.Mode = "invalid"
	mutate("apply", invalid, 422)
	call("GET", "public.localhost", "/en/gate-fixture", "", "", "", nil, true, 403)
	policy.Exceptions = []gate.Exception{{RuleID: gate.DemoRuleID, Route: "/allowed", Method: "GET"}}
	mutate("apply", policy, 200)
	call("GET", "public.localhost", "/allowed", "", "", "", nil, true, 404)
	call("GET", "public.localhost", "/other", "", "", "", nil, true, 403)
	mutate("rollback", policy, 200)
	call("GET", "public.localhost", "/allowed", "", "", "", nil, true, 403)
	policy.Mode = "detect-only"
	policy.Exceptions = nil
	mutate("apply", policy, 200)
	call("GET", "public.localhost", "/en/gate-fixture", "", "", "", nil, true, 200)

	// Real application failures feed login protection; management remains reachable.
	rawPolicy := call("GET", "desk.localhost", endpoint, admin, "", "", nil, false, 200)
	var controlSnapshot struct {
		Sites []struct {
			Active struct {
				Policy gate.Policy `json:"policy"`
			} `json:"active"`
		} `json:"sites"`
	}
	check(json.Unmarshal(rawPolicy, &controlSnapshot))
	saved := controlSnapshot.Sites[0].Active.Policy
	loginPolicy := saved
	settings := gate.Protection{RequestsPerMinute: 600, LoginFailures: 2, WindowMinutes: 10, LockoutMinutes: 1, BruteForce: true, LoginPaths: []string{"/api/v1/session"}}
	if saved.Protection != nil {
		settings = *saved.Protection
	}
	settings.LoginFailures = 2
	settings.BruteForce = true
	loginPolicy.SchemaVersion = 2
	loginPolicy.Mode = "enforce"
	loginPolicy.Protection = &settings
	mutate("apply", loginPolicy, 200)
	badCredentials, err := json.Marshal(map[string]string{"username": "gate-admin", "password": "harmless incorrect fixture password"})
	check(err)
	call("POST", "desk.localhost", "/api/v1/session", "", desk, "application/json", badCredentials, false, 401)
	call("POST", "desk.localhost", "/api/v1/session", "", desk, "application/json", badCredentials, false, 401)
	call("POST", "desk.localhost", "/api/v1/session", "", desk, "application/json", badCredentials, false, 429)
	call("GET", "desk.localhost", endpoint, admin, "", "", nil, false, 200)
	unblock := url.Values{"site_id": {site.String()}, "expected_version": {strconv.FormatInt(version(), 10)}, "section": {"access"}, "action": {"unblock-temporary"}, "ip": {"127.0.0.1"}}
	call("POST", "desk.localhost", endpoint, admin, desk, "application/x-www-form-urlencoded", []byte(unblock.Encode()), false, 200)
	mutate("apply", saved, 200)
	reopened, err := gate.OpenDemo(state, []string{site.String(), other.String()})
	check(err)
	restart, err := siteHandler(ctx, site, host, db, siteConfig{public: public, admin: desk, gate: reopened, themesDir: themesDir})
	check(err)
	restarted := httptest.NewServer(restart)
	t.Cleanup(restarted.Close)
	server = restarted
	call("GET", "public.localhost", "/en/gate-fixture", "", "", "", nil, false, 200)
	call("GET", "public.localhost", "/en/gate-fixture", "", "", "", nil, true, 200)
}
