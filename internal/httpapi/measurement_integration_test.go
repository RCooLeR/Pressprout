package httpapi

import (
	"net/url"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/access"
)

func TestMeasurementHTTPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	site, host := uuid.New(), uuid.New()
	identity := access.New(store)
	login := func(name string, role access.Role) string {
		t.Helper()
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
	operator, editor := login("measure-operator", access.Admin), login("measure-editor", access.Editor)
	origin, _ := url.Parse("https://desk.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: origin})
	if err != nil {
		t.Fatal(err)
	}
	request := editorialAIRequest(t, &api, origin)
	const path = "/api/v1/measurement/settings"
	request("GET", path, "", "", nil, 401)
	request("GET", path, editor, "", nil, 403)
	initial := request("GET", path, operator, "", nil, 200)
	if initial.Header().Get("ETag") != versionTag(0) {
		t.Fatal("initial version")
	}
	body := map[string]any{"enabled": true, "measurement_id": "G-TEST123"}
	request("PUT", path, editor, versionTag(0), body, 403)
	request("PUT", path, operator, "", body, 428)
	request("PUT", path, operator, versionTag(0), map[string]any{"enabled": true, "measurement_id": "G-invalid"}, 422)
	saved := request("PUT", path, operator, versionTag(0), body, 200)
	if saved.Header().Get("ETag") != versionTag(1) {
		t.Fatal("saved version")
	}
	stale := request("PUT", path, operator, versionTag(0), body, 409)
	if stale.Header().Get("ETag") != versionTag(1) {
		t.Fatal("stale version")
	}
}
