package app

import (
	"bytes"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/RCooLeR/consent"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/modules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestSiteInitModulesHelp(t *testing.T) {
	var out bytes.Buffer
	if err := Run(t.Context(), []string{"pressprout", "site", "init", "--help"}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "First install only") {
		t.Fatal("site init help omitted the module selection limit")
	}
}

// TestBuiltinModuleCLIContract covers how a site picks its modules: site init
// --modules, module status, enable and disable, and the refusal of a switched-off
// module's commands, its public routes and its MCP endpoints.
func TestBuiltinModuleCLIContract(t *testing.T) {
	engine, dsn := ManagedTestDatabase(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	dsnFile, passFile := filepath.Join(dir, "database.dsn"), filepath.Join(dir, "password")
	must(os.WriteFile(dsnFile, []byte(dsn), 0600))
	must(os.WriteFile(passFile, []byte(uuid.NewString()), 0600))
	run := func(args ...string) (string, error) {
		t.Helper()
		var out bytes.Buffer
		err := Run(ctx, append([]string{"pressprout", "--engine", string(engine), "--dsn-file", dsnFile}, args...), &out)
		return out.String(), err
	}
	for _, list := range []string{"forms,blog", "agents"} {
		if _, err := run("site", "init", "--username", "owner", "--password-file", passFile, "--modules", list); err == nil {
			t.Fatalf("site init accepted modules %q", list)
		}
	}
	out, err := run("site", "init", "--username", "owner", "--password-file", passFile, "--modules", "forms,discussion,import")
	must(err)
	var receipt storage.InstalledSite
	must(json.Unmarshal([]byte(out), &receipt))
	status := func() map[string]bool {
		t.Helper()
		out, err := run("module", "status")
		must(err)
		var lines []struct {
			ID      string `json:"id"`
			Kind    string `json:"kind"`
			Enabled bool   `json:"enabled"`
		}
		must(json.Unmarshal([]byte(out), &lines))
		result := map[string]bool{}
		for _, line := range lines {
			if line.Kind == "built-in" {
				result[line.ID] = line.Enabled
			}
		}
		if len(result) != len(builtinmodules.All()) {
			t.Fatalf("module status lists %d built-in modules", len(result))
		}
		return result
	}
	var on []string
	for id, enabled := range status() {
		if enabled {
			on = append(on, id)
		}
	}
	if slices.Sort(on); !slices.Equal(on, []string{"discussion", "forms", "import"}) {
		t.Fatalf("site init turned on %v", on)
	}
	site := receipt.SiteID.String()
	if _, err := run("form", "show", "--site-id", site, "--key", "contact"); err != nil && strings.Contains(err.Error(), "module is off") {
		t.Fatalf("form command refused while forms is on: %v", err)
	}
	_, err = run("module", "disable", "--module", "forms")
	must(err)
	if _, err := run("form", "show", "--site-id", site, "--key", "contact"); err == nil || !strings.Contains(err.Error(), "the forms module is off") {
		t.Fatalf("form command with forms off: %v", err)
	}
	if _, err := run("module", "enable", "--module", "agents"); err == nil || !strings.Contains(err.Error(), "api-keys") {
		t.Fatalf("agents on without api-keys: %v", err)
	}
	_, err = run("module", "enable", "--module", "api-keys")
	must(err)
	_, err = run("module", "enable", "--module", "agents")
	must(err)
	if state := status(); state["forms"] || !state["agents"] {
		t.Fatalf("module status after changes %v", state)
	}
	if _, err := run("module", "disable", "--module", "api-keys"); err == nil {
		t.Fatal("api-keys turned off while agents is on")
	}

	before := status()
	registry, err := modules.Compile()
	must(err)
	var replay, warnings bytes.Buffer
	command := rootCommand(&replay, registry, nil)
	command.ErrWriter = &warnings
	must(command.Run(ctx, []string{"pressprout", "--engine", string(engine), "--dsn-file", dsnFile,
		"site", "init", "--username", "owner", "--password-file", passFile, "--modules", "forms"}))
	if replay.String() != out || !maps.Equal(before, status()) {
		t.Fatal("site init replay changed the receipt or module switches")
	}
	if !strings.Contains(warnings.String(), "unchanged") || !strings.Contains(warnings.String(), "module enable") {
		t.Fatalf("missing replay guidance on stderr: %q", warnings.String())
	}
	_, err = run("module", "enable", "--module", "forms")
	must(err)
	if !status()["forms"] {
		t.Fatal("module enable did not enable forms")
	}

	// Public routes of a module that is off answer 404 module_disabled.
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer store.Close()
	handler, err := siteHandler(ctx, receipt.SiteID, receipt.HostID, store, siteConfig{public: "https://public.example", themesDir: t.TempDir(), privateFiles: t.TempDir()})
	must(err)
	get := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "https://public.example"+path, nil))
		return response
	}
	routes := map[string][]string{
		builtinmodules.Announcements: {"/_pressprout/announcements/runtime.js", "/_pressprout/announcements/style.css", "/_pressprout/announcements/current?locale=en&path=/"},
		builtinmodules.Consent:       {"/_pressprout/consent/config", "/_pressprout/measurement/config"},
		builtinmodules.HeadlessAPI:   {"/_pressprout/api/v1/locales", "/llms.txt"},
		builtinmodules.Forms:         {"/_pressprout/forms/contact", "/_pressprout/api/v1/forms?key=contact"},
		builtinmodules.Downloads:     {"/download/" + uuid.NewString()},
		builtinmodules.Discussion:    {"/_pressprout/discussion/feed.rss", "/_pressprout/api/v1/discussion?content_id=" + uuid.NewString()},
	}
	turnOnModules(t, store, builtinmodules.HeadlessAPI)
	for module, paths := range routes {
		turnOffModules(t, store, module)
		for _, path := range paths {
			if response := get(path); response.Code != http.StatusNotFound || !strings.Contains(response.Body.String(), "module_disabled") {
				t.Fatalf("%s with %s off: %d %s", path, module, response.Code, response.Body)
			}
		}
		turnOnModules(t, store, module)
		for _, path := range paths {
			if response := get(path); strings.Contains(response.Body.String(), "module_disabled") {
				t.Fatalf("%s with %s on: %d %s", path, module, response.Code, response.Body)
			}
		}
	}
	if response := get("/_pressprout/announcements/current?locale=en&path=/"); response.Code != http.StatusNoContent {
		t.Fatalf("new site announcement: %d %s", response.Code, response.Body)
	}
	if response := get("/"); response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "/announcements/runtime.js") {
		t.Fatalf("enabled homepage loader: %d", response.Code)
	}
	turnOnModules(t, store, builtinmodules.Analytics)
	if response := get("/_pressprout/announcements/event"); response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected POST-only announcement endpoint: %d", response.Code)
	}
	settings, err := store.GetConsentSetting(ctx, receipt.SiteID)
	must(err)
	settings.Services = []consent.Service{{
		ID: storage.AnnouncementAnalytics, Kind: "custom", Category: "analytics", Name: "Announcement analytics",
		Description: "Counts announcement actions.", Provider: "Pressprout", PolicyURL: "/", Processing: &consent.Processing{},
		Storage: []consent.Storage{{Name: "pressprout-announcements", Type: "localStorage"}},
	}}
	_, err = store.SetConsentSetting(ctx, receipt.SiteID, settings.Version, settings)
	must(err)
	checkConsent := func(want bool) {
		t.Helper()
		req := httptest.NewRequest("GET", "https://public.example/_pressprout/consent/config?lang=en&path=%2F", nil)
		req.Header.Set("User-Agent", "Mozilla/5.0 Firefox/130")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		var config consent.Config
		must(json.Unmarshal(response.Body.Bytes(), &config))
		if slices.Contains(config.AllowedServices, storage.AnnouncementAnalytics) != want {
			t.Fatalf("homepage announcement service eligibility: %v, expected %v", config.AllowedServices, want)
		}
	}
	checkConsent(true)
	turnOffModules(t, store, builtinmodules.Announcements)
	checkConsent(false)
	if response := get("/"); strings.Contains(response.Body.String(), "/announcements/runtime.js") {
		t.Fatal("homepage kept the loader after disabling announcements")
	}
	// WordPress comment feed addresses follow the import module.
	if response := get("/comments/feed/"); response.Code != http.StatusPermanentRedirect {
		t.Fatalf("comment feed alias with import on: %d", response.Code)
	}
	turnOffModules(t, store, builtinmodules.Import)
	if response := get("/comments/feed/"); response.Code == http.StatusPermanentRedirect {
		t.Fatal("comment feed alias with import off")
	}
}
