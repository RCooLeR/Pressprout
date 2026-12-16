package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestNetworkDirectoryHTTPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	primaryPassword, otherPassword := uuid.NewString(), uuid.NewString()
	verifier, err := access.NewPasswordVerifier(primaryPassword)
	must(err)
	primary, err := store.InstallSite(ctx, "network-owner", verifier, builtinmodules.Everything())
	must(err)
	identity := access.New(store)
	otherID, err := identity.CreateUser(ctx, primary.SiteID, "site-admin", otherPassword, access.Admin, "", false)
	must(err)
	desk, err := url.Parse("https://desk.primary.example")
	must(err)
	public, err := url.Parse("https://primary.example")
	must(err)
	api, err := New(Config{SiteID: primary.SiteID, HostID: primary.HostID, Store: store, AdminOrigin: desk, PublicOrigin: public})
	must(err)
	request := editorialAIRequest(t, &api, desk)
	const sessionPath = "/api/v1/session"
	const sitesPath = "/api/v1/network/sites"

	type sessionInfo struct {
		SiteID           uuid.UUID `json:"site_id"`
		UserID           uuid.UUID `json:"user_id"`
		Role             string    `json:"role"`
		PublicOrigin     string    `json:"public_origin"`
		CanManageNetwork *bool     `json:"can_manage_network"`
	}
	checkSession := func(reply *httptest.ResponseRecorder, canManage bool) sessionInfo {
		t.Helper()
		var info sessionInfo
		must(json.Unmarshal(reply.Body.Bytes(), &info))
		if info.SiteID != primary.SiteID || info.UserID == uuid.Nil || info.Role != "admin" ||
			info.PublicOrigin != public.String() || (canManage && (info.CanManageNetwork == nil || !*info.CanManageNetwork)) ||
			(!canManage && info.CanManageNetwork != nil) {
			t.Fatalf("session returned unexpected identity or network capability: %+v", info)
		}
		return info
	}
	login := func(username, password string, canManage bool) (string, uuid.UUID) {
		t.Helper()
		reply := request(http.MethodPost, sessionPath, "", "", map[string]string{"username": username, "password": password}, http.StatusOK)
		info := checkSession(reply, canManage)
		for _, cookie := range reply.Result().Cookies() {
			if cookie.Name == api.cookie && cookie.Value != "" {
				return cookie.Value, info.UserID
			}
		}
		t.Fatal("sign-in returned no session cookie")
		return "", uuid.Nil
	}
	owner, ownerID := login("network-owner", primaryPassword, false)
	other, signedInOtherID := login("site-admin", otherPassword, false)
	if otherID != signedInOtherID {
		t.Fatal("sign-in returned the wrong user ID")
	}
	request(http.MethodGet, sitesPath, "", "", nil, http.StatusUnauthorized)
	request(http.MethodGet, sitesPath, owner, "", nil, http.StatusForbidden)
	must(store.EnableNetworkDirectory(ctx, primary.SiteID, ownerID))
	checkSession(request(http.MethodGet, sessionPath, owner, "", nil, http.StatusOK), true)
	owner, _ = login("network-owner", primaryPassword, true)
	checkSession(request(http.MethodGet, sessionPath, other, "", nil, http.StatusOK), false)
	request(http.MethodGet, sitesPath, other, "", nil, http.StatusForbidden)

	type page struct {
		Items []storage.NetworkSite `json:"items"`
		Next  string                `json:"next"`
	}
	list := func(token, query string) page {
		t.Helper()
		var result page
		reply := request(http.MethodGet, sitesPath+query, token, "", nil, http.StatusOK)
		must(json.Unmarshal(reply.Body.Bytes(), &result))
		return result
	}
	if empty := list(owner, ""); empty.Items == nil || len(empty.Items) != 0 || empty.Next != "" {
		t.Fatalf("empty directory returned %+v", empty)
	}
	for _, query := range []string{"?limit=0", "?limit=101", "?limit=1&limit=2", "?after=invalid", "?unknown=yes"} {
		request(http.MethodGet, sitesPath+query, owner, "", nil, http.StatusBadRequest)
	}

	a := storage.NetworkSite{SiteID: uuid.MustParse("10000000-0000-4000-8000-000000000001"), HostID: uuid.New(),
		DisplayName: "First publication", PublicOrigin: "https://first.example", DeskOrigin: "https://desk.first.example", Version: 1}
	b := storage.NetworkSite{SiteID: uuid.MustParse("10000000-0000-4000-8000-000000000002"), HostID: uuid.New(),
		DisplayName: "Second publication", PublicOrigin: "https://second.example", DeskOrigin: "https://desk.second.example", Version: 1}
	details := func(site storage.NetworkSite) networkSiteDetails {
		return networkSiteDetails{HostID: site.HostID, DisplayName: site.DisplayName, PublicOrigin: site.PublicOrigin, DeskOrigin: site.DeskOrigin}
	}
	creation := func(site storage.NetworkSite) any {
		return struct {
			SiteID uuid.UUID `json:"site_id"`
			networkSiteDetails
		}{site.SiteID, details(site)}
	}
	assertReceipt := func(reply *httptest.ResponseRecorder, want storage.NetworkSite) {
		t.Helper()
		var got storage.NetworkSite
		must(json.Unmarshal(reply.Body.Bytes(), &got))
		if got != want || reply.Header().Get("ETag") != versionTag(want.Version) {
			t.Fatalf("site receipt differs from %+v: %+v, ETag %s", want, got, reply.Header().Get("ETag"))
		}
	}
	body, err := json.Marshal(creation(a))
	must(err)
	for _, origins := range [][]string{nil, {public.String()}, {desk.String(), desk.String()}} {
		req := httptest.NewRequest(http.MethodPost, desk.String()+sitesPath, bytes.NewReader(body))
		req.AddCookie(&http.Cookie{Name: api.cookie, Value: owner})
		req.Header.Set("Content-Type", "application/json")
		req.Header["Origin"] = origins
		reply := httptest.NewRecorder()
		api.ServeHTTP(reply, req)
		if reply.Code != http.StatusForbidden {
			t.Fatalf("registration with origins %q returned %d: %s", origins, reply.Code, reply.Body)
		}
	}
	request(http.MethodPost, sitesPath, other, "", creation(a), http.StatusForbidden)
	if got := list(owner, ""); len(got.Items) != 0 {
		t.Fatalf("unauthorized requests created a registration: %+v", got)
	}

	assertReceipt(request(http.MethodPost, sitesPath, owner, "", creation(b), http.StatusOK), b)
	collision := a
	collision.PublicOrigin = b.DeskOrigin
	request(http.MethodPost, sitesPath, owner, "", creation(collision), http.StatusConflict)
	assertReceipt(request(http.MethodPost, sitesPath, owner, "", creation(a), http.StatusOK), a)
	assertReceipt(request(http.MethodPost, sitesPath, owner, "", creation(a), http.StatusOK), a)
	first := list(owner, "?limit=1")
	if first.Next != a.SiteID.String() || !reflect.DeepEqual(first.Items, []storage.NetworkSite{a}) {
		t.Fatalf("unexpected first site page: %+v", first)
	}
	second := list(owner, "?limit=1&after="+first.Next)
	if second.Next != "" || !reflect.DeepEqual(second.Items, []storage.NetworkSite{b}) {
		t.Fatalf("unexpected second site page: %+v", second)
	}
	if tail := list(owner, "?after="+b.SiteID.String()); len(tail.Items) != 0 || tail.Next != "" {
		t.Fatalf("unexpected site page tail: %+v", tail)
	}

	updated := a
	updated.DisplayName = "First publication, renamed"
	updated.PublicOrigin = "https://archive.first.example"
	updated.Version++
	updatePath := sitesPath + "/" + a.SiteID.String()
	request(http.MethodPut, updatePath, owner, "", details(updated), http.StatusPreconditionRequired)
	newHost := updated
	newHost.HostID = uuid.New()
	request(http.MethodPut, updatePath, owner, versionTag(a.Version), details(newHost), http.StatusConflict)
	assertReceipt(request(http.MethodPut, updatePath, owner, versionTag(a.Version), details(updated), http.StatusOK), updated)
	request(http.MethodPut, updatePath, owner, versionTag(a.Version), details(a), http.StatusConflict)
	changedDesk := updated
	changedDesk.DeskOrigin = b.PublicOrigin
	request(http.MethodPut, updatePath, owner, versionTag(updated.Version), details(changedDesk), http.StatusConflict)
	if got := list(owner, ""); !reflect.DeepEqual(got.Items, []storage.NetworkSite{updated, b}) {
		t.Fatalf("rejected edits changed the saved directory: %+v", got)
	}

	must(store.DisableNetworkDirectory(ctx, primary.SiteID))
	checkSession(request(http.MethodGet, sessionPath, owner, "", nil, http.StatusOK), false)
	request(http.MethodGet, sitesPath, owner, "", nil, http.StatusForbidden)
	request(http.MethodPut, updatePath, owner, versionTag(updated.Version), details(a), http.StatusForbidden)
	must(store.EnableNetworkDirectory(ctx, primary.SiteID, otherID))
	checkSession(request(http.MethodGet, sessionPath, other, "", nil, http.StatusOK), true)
	other, _ = login("site-admin", otherPassword, true)
	request(http.MethodGet, sitesPath, owner, "", nil, http.StatusForbidden)
	checkSession(request(http.MethodGet, sessionPath, owner, "", nil, http.StatusOK), false)
	if got := list(other, ""); !reflect.DeepEqual(got.Items, []storage.NetworkSite{updated, b}) {
		t.Fatalf("bindings changed the saved directory: %+v", got)
	}
	assertReceipt(request(http.MethodPost, sitesPath, other, "", creation(updated), http.StatusOK), updated)

	const provisions = "/api/v1/network/provisions"
	input := map[string]string{"key": "journal", "display_name": "Journal", "public_origin": "https://journal.example", "desk_origin": "https://desk.journal.example"}
	request(http.MethodPost, provisions, owner, "", input, http.StatusForbidden)
	input["key"] = "invalid/key"
	request(http.MethodPost, provisions, other, "", input, http.StatusUnprocessableEntity)
	input["key"] = "journal"
	input["target_dsn"] = "unknown-property"
	request(http.MethodPost, provisions, other, "", input, http.StatusBadRequest)
	delete(input, "target_dsn")
	var reserved storage.NetworkSite
	firstReservation := request(http.MethodPost, provisions, other, "", input, http.StatusOK)
	must(json.Unmarshal(firstReservation.Body.Bytes(), &reserved))
	if reserved.ProvisionKey != "journal" || reserved.ProvisionState != "pending" || reserved.SiteID == uuid.Nil ||
		reserved.HostID == uuid.Nil || reserved.HostID == reserved.SiteID || reserved.Version != 1 {
		t.Fatalf("unexpected reservation: %+v", reserved)
	}
	assertReceipt(request(http.MethodPost, provisions, other, "", input, http.StatusOK), reserved)
	input["key"] = "different"
	request(http.MethodPost, provisions, other, "", input, http.StatusConflict)
	request(http.MethodPut, sitesPath+"/"+reserved.SiteID.String(), other, versionTag(1), details(reserved), http.StatusConflict)
	remove := map[string]uuid.UUID{"host_id": updated.HostID}
	request(http.MethodDelete, updatePath, owner, versionTag(updated.Version), remove, http.StatusForbidden)
	request(http.MethodDelete, updatePath, other, "", remove, http.StatusPreconditionRequired)
	request(http.MethodDelete, updatePath, other, versionTag(1), remove, http.StatusConflict)
	request(http.MethodDelete, updatePath, other, versionTag(updated.Version), map[string]uuid.UUID{"host_id": b.HostID}, http.StatusConflict)
	request(http.MethodDelete, sitesPath+"/"+reserved.SiteID.String(), other, versionTag(1), map[string]uuid.UUID{"host_id": reserved.HostID}, http.StatusNoContent)
	request(http.MethodDelete, updatePath, other, versionTag(updated.Version), remove, http.StatusNoContent)
	if page := list(other, ""); len(page.Items) != 1 || page.Items[0] != b {
		t.Fatalf("unexpected survivors: %+v", page)
	}
}
