package httpapi

import (
	"encoding/json"
	"net/url"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestConsentHTTPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	site, host := uuid.New(), uuid.New()
	identity := access.New(store)
	login := func(name string, role access.Role) string {
		password := uuid.NewString()
		if _, err := identity.CreateUser(ctx, site, name, password, role, "", role == access.Admin); err != nil {
			t.Fatal(err)
		}
		session, err := identity.SignIn(ctx, site, name, password)
		if err != nil {
			t.Fatal(err)
		}
		return session.Token
	}
	operator, editor := login("consent-operator", access.Admin), login("consent-editor", access.Editor)
	origin, _ := url.Parse("https://desk.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: origin})
	if err != nil {
		t.Fatal(err)
	}
	request := editorialAIRequest(t, &api, origin)
	const path = "/api/v1/consent/settings"
	request("GET", path, "", "", nil, 401)
	request("GET", path, editor, "", nil, 403)
	initial := request("GET", path, operator, "", nil, 200)
	var setting storage.ConsentSetting
	if err = json.Unmarshal(initial.Body.Bytes(), &setting); err != nil {
		t.Fatal(err)
	}
	if initial.Header().Get("ETag") != versionTag(0) || len(setting.Notices) != 2 {
		t.Fatal("initial localized settings")
	}
	body := map[string]any{"notices": setting.Notices, "choice_ttl_days": setting.ChoiceTTLDays, "receipt_retention_days": setting.ReceiptRetentionDays, "services": setting.Services}
	request("PUT", path, editor, versionTag(0), body, 403)
	request("PUT", path, operator, "", body, 428)
	saved := request("PUT", path, operator, versionTag(0), body, 200)
	if saved.Header().Get("ETag") != versionTag(1) {
		t.Fatal("save version")
	}
	request("PUT", path, operator, versionTag(0), body, 409)
	body["regional"] = map[string]any{"rules_version": "2026-12-03", "applicable_profiles": []string{"br"}, "rights": map[string]any{"en": map[string]any{"request_url": "/privacy/requests"}}}
	regionalSaved := request("PUT", path, operator, versionTag(1), body, 200)
	if regionalSaved.Header().Get("ETag") != versionTag(2) {
		t.Fatal("regional update revision")
	}
	var updated storage.ConsentSetting
	if err = json.Unmarshal(regionalSaved.Body.Bytes(), &updated); err != nil || updated.Regional == nil || len(updated.Regional.ApplicableProfiles) != 1 {
		t.Fatal("regional configuration not retained", err)
	}
	body["services"] = []map[string]any{{"id": "ga4"}}
	request("PUT", path, operator, versionTag(2), body, 422)
	for _, history := range []string{"policies", "receipts"} {
		route := "/api/v1/consent/" + history
		request("GET", route, editor, "", nil, 403)
		response := request("GET", route, operator, "", nil, 200)
		if response.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal("history cacheable")
		}
	}
}
