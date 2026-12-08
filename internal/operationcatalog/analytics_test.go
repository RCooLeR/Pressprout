package operationcatalog_test

import (
	"github.com/RCooLeR/Pressprout/internal/operationcatalog"
	"testing"
)

func analyticsFixture() map[string]any {
	d := fixture()
	schemes(d)["personalIntegrationBearer"] = map[string]any{"type": "http", "scheme": "bearer"}
	m := classification("read")
	m["domain"] = "analytics"
	m["scope"] = "site"
	m["credential"] = "cookie_or_personal_key"
	m["machine_http"] = "personal_key"
	m["admin_mcp"] = "remote_oauth"
	m["admin_mcp_relation"] = map[string]any{"transport": "remote_admin", "tool": "getAnalyticsSummary", "relation": "shared_authority"}
	d["paths"].(map[string]any)["/analytics/summary"] = map[string]any{"get": map[string]any{"operationId": "getAnalyticsSummary", "security": []any{map[string]any{"session": []string{}}, map[string]any{"loopbackSession": []string{}}, map[string]any{"personalIntegrationBearer": []string{}}}, operationcatalog.Extension: m}}
	return d
}
func TestAnalyticsCatalogBindsExactAdminAdapter(t *testing.T) {
	if _, err := operationcatalog.Parse(raw(t, analyticsFixture())); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(map[string]any){
		"different tool": func(d map[string]any) {
			operation(d, "/analytics/summary", "get")[operationcatalog.Extension].(map[string]any)["admin_mcp_relation"].(map[string]any)["tool"] = "getAnalyticsSettings"
		},
		"different ID": func(d map[string]any) {
			operation(d, "/analytics/summary", "get")["operationId"] = "getAnalyticsSettings"
		},
		"different path": func(d map[string]any) {
			paths := d["paths"].(map[string]any)
			paths["/analytics/other"] = paths["/analytics/summary"]
			delete(paths, "/analytics/summary")
		},
		"no readiness": func(d map[string]any) {
			operation(d, "/analytics/summary", "get")[operationcatalog.Extension].(map[string]any)["admin_mcp"] = "unsupported"
		},
		"selected article transport": func(d map[string]any) {
			operation(d, "/analytics/summary", "get")[operationcatalog.Extension].(map[string]any)["admin_mcp_relation"].(map[string]any)["transport"] = "remote_editorial"
		},
		"OAuth REST credential": func(d map[string]any) {
			operation(d, "/analytics/summary", "get")["security"] = []any{map[string]any{"externalEditorialBearer": []string{}}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := analyticsFixture()
			mutate(d)
			if _, err := operationcatalog.Parse(raw(t, d)); err == nil {
				t.Fatal("unreviewed generic authority claim accepted")
			}
		})
	}
}

func TestGeneralSettingsCatalogBindsExactAdminAdapter(t *testing.T) {
	makeFixture := func() map[string]any {
		d := analyticsFixture()
		paths := d["paths"].(map[string]any)
		paths["/site/general"] = paths["/analytics/summary"]
		delete(paths, "/analytics/summary")
		op := operation(d, "/site/general", "get")
		op["operationId"] = "getGeneralSettings"
		m := op[operationcatalog.Extension].(map[string]any)
		m["domain"] = "settings"
		m["admin_mcp_relation"].(map[string]any)["tool"] = "getGeneralSettings"
		return d
	}
	if _, err := operationcatalog.Parse(raw(t, makeFixture())); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(map[string]any){
		func(d map[string]any) { operation(d, "/site/general", "get")["operationId"] = "getSiteSEOSettings" },
		func(d map[string]any) {
			paths := d["paths"].(map[string]any)
			paths["/site/mail"] = paths["/site/general"]
			delete(paths, "/site/general")
		},
		func(d map[string]any) {
			operation(d, "/site/general", "get")[operationcatalog.Extension].(map[string]any)["admin_mcp_relation"].(map[string]any)["tool"] = "setGeneralSettings"
		},
	} {
		d := makeFixture()
		change(d)
		if _, err := operationcatalog.Parse(raw(t, d)); err == nil {
			t.Fatal("unreviewed settings adapter accepted")
		}
	}
}
