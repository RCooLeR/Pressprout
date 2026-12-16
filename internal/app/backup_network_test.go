package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/httpapi"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type restoredNetworkCheck func(*storage.Store, *sql.DB)

func prepareNetworkBackup(t *testing.T, ctx context.Context, source *storage.Store, installed storage.InstalledSite, password string) (restoredNetworkCheck, func(*storage.Store) restoredNetworkCheck) {
	t.Helper()
	const (
		username = "install-owner"
		desk     = "https://desk.network-backup.example"
		public   = "https://network-backup.example"
		route    = "/api/v1/network/sites"
		issuer   = "https://backup-identity.example/Network"
		subject  = "network-operator-subject"
	)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	deskOrigin, err := url.Parse(desk)
	check(err)
	publicOrigin, err := url.Parse(public)
	check(err)
	handler := func(db *storage.Store) http.Handler {
		t.Helper()
		api, err := httpapi.New(httpapi.Config{SiteID: installed.SiteID, HostID: installed.HostID,
			Store: db, AdminOrigin: deskOrigin, PublicOrigin: publicOrigin})
		check(err)
		return api
	}
	signIn := func(db *storage.Store) string {
		t.Helper()
		session, err := access.New(db).SignIn(ctx, installed.SiteID, username, password)
		check(err)
		return session.Token
	}
	request := func(api http.Handler, method, path, token, etag string, input any, status int) *httptest.ResponseRecorder {
		t.Helper()
		var body []byte
		if input != nil {
			var err error
			body, err = json.Marshal(input)
			check(err)
		}
		req := httptest.NewRequestWithContext(ctx, method, desk+path, bytes.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: token})
		req.Header.Set("Origin", desk)
		if input != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if etag != "" {
			req.Header.Set("If-Match", etag)
		}
		response := httptest.NewRecorder()
		api.ServeHTTP(response, req)
		if response.Code != status {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, response.Code, status, response.Body.String())
		}
		return response
	}
	entry := func(site storage.NetworkSite, create bool) map[string]any {
		out := map[string]any{"host_id": site.HostID, "display_name": site.DisplayName,
			"public_origin": site.PublicOrigin, "desk_origin": site.DeskOrigin}
		if create {
			out["site_id"] = site.SiteID
		}
		return out
	}
	receipt := func(response *httptest.ResponseRecorder, expected storage.NetworkSite, tag string) {
		t.Helper()
		var actual storage.NetworkSite
		check(json.Unmarshal(response.Body.Bytes(), &actual))
		if actual != expected || response.Header().Get("ETag") != tag {
			t.Fatalf("incorrect network site receipt %+v, ETag %q", actual, response.Header().Get("ETag"))
		}
	}

	oldToken := signIn(source)
	account, err := source.SiteUserCredential(ctx, installed.SiteID, username)
	check(err)
	check(source.EnableNetworkDirectory(ctx, installed.SiteID, account.UserID))
	check(source.LinkFederatedIdentity(ctx, installed.SiteID, account.UserID, issuer, subject))
	sourceAPI := handler(source)
	first := storage.NetworkSite{SiteID: uuid.MustParse("10000000-0000-4000-8000-000000000001"), HostID: uuid.New(),
		DisplayName: "Carnet de réseau", PublicOrigin: "https://first.example", DeskOrigin: "https://desk.first.example", Version: 1}
	second := storage.NetworkSite{SiteID: uuid.MustParse("10000000-0000-4000-8000-000000000002"), HostID: uuid.New(),
		DisplayName: "Second publication", PublicOrigin: "https://second.example", DeskOrigin: "https://desk.second.example", Version: 1}
	input := entry(first, true)
	input["public_origin"] = "https://First.Example.:443"
	receipt(request(sourceAPI, http.MethodPost, route, oldToken, "", input, http.StatusOK), first, `"1"`)
	receipt(request(sourceAPI, http.MethodPost, route, oldToken, "", entry(second, true), http.StatusOK), second, `"1"`)
	updateRoute := route + "/" + first.SiteID.String()
	first.DisplayName, first.Version = "Carnet du réseau", 2
	receipt(request(sourceAPI, http.MethodPut, updateRoute, oldToken, `"1"`, entry(first, false), http.StatusOK), first, `"2"`)

	reserve := func(key, name string) storage.NetworkSite {
		t.Helper()
		reply := request(sourceAPI, http.MethodPost, "/api/v1/network/provisions", oldToken, "", map[string]string{
			"key": key, "display_name": name, "public_origin": "https://" + key + ".example",
			"desk_origin": "https://desk." + key + ".example",
		}, http.StatusOK)
		var row storage.NetworkSite
		check(json.Unmarshal(reply.Body.Bytes(), &row))
		if row.ProvisionKey != key || row.ProvisionState != "pending" || row.Version != 1 || row.SiteID == uuid.Nil || row.HostID == uuid.Nil {
			t.Fatalf("invalid original reservation: %+v", row)
		}
		return row
	}
	ready := reserve("ready-backup", "Provisioned publication")
	pending := reserve("pending-backup", "Reserved publication")
	readyDestination := sha256.Sum256([]byte("original ready destination"))
	pendingDestination := sha256.Sum256([]byte("original pending destination"))
	wrongDestination := sha256.Sum256([]byte("different destination"))
	for _, fixture := range []struct {
		site        storage.NetworkSite
		destination [sha256.Size]byte
	}{{ready, readyDestination}, {pending, pendingDestination}} {
		_, err := source.BindNetworkProvision(ctx, installed.SiteID, fixture.site.ProvisionKey, fixture.site.SiteID, fixture.destination)
		check(err)
	}
	ready, err = source.CompleteNetworkProvision(ctx, installed.SiteID, ready.ProvisionKey, ready.SiteID, ready.HostID, readyDestination)
	check(err)
	pending, err = source.NetworkProvision(ctx, installed.SiteID, pending.ProvisionKey)
	check(err)
	if ready.Version != 2 || ready.ProvisionState != "installed" {
		t.Fatal("original completed provision is not ready")
	}
	expected := []storage.NetworkSite{first, second, ready, pending}
	slices.SortFunc(expected, func(a, b storage.NetworkSite) int { return bytes.Compare(a.SiteID[:], b.SiteID[:]) })

	capture := func(snapshot *storage.Store, passwordToken string) restoredNetworkCheck {
		t.Helper()
		federatedSession, err := access.New(snapshot).SignInFederated(ctx, installed.SiteID, issuer, subject)
		check(err)
		attempt := sha256.Sum256([]byte(uuid.NewString()))
		check(snapshot.BeginFederatedAttempt(ctx, installed.SiteID, attempt))

		return func(restored *storage.Store, raw *sql.DB) {
			t.Helper()
			api := handler(restored)
			for _, token := range []string{passwordToken, federatedSession.Token} {
				request(api, http.MethodGet, route, token, "", nil, http.StatusUnauthorized)
			}
			var attempts int
			check(raw.QueryRowContext(ctx, "SELECT COUNT(*) FROM federated_attempts").Scan(&attempts))
			if attempts != 0 {
				t.Fatalf("native restore retained %d federated browser attempts", attempts)
			}
			consumed, err := restored.ConsumeFederatedAttempt(ctx, installed.SiteID, attempt)
			check(err)
			if consumed {
				t.Fatal("native restore retained an in-flight federated callback")
			}
			identity := access.New(restored)
			fresh, err := identity.SignInFederated(ctx, installed.SiteID, issuer, subject)
			check(err)
			principal, err := identity.Authenticate(ctx, installed.SiteID, fresh.Token)
			check(err)
			if fresh.Token == federatedSession.Token || principal.UserID != account.UserID || principal.Role != access.Admin {
				t.Fatal("restored identity did not issue a fresh session for the linked local account")
			}
			response := request(api, http.MethodGet, route, fresh.Token, "", nil, http.StatusOK)
			var page struct {
				Items []storage.NetworkSite `json:"items"`
			}
			check(json.Unmarshal(response.Body.Bytes(), &page))
			if !slices.Equal(page.Items, expected) {
				t.Fatalf("restored network directory changed its entries: %+v", page.Items)
			}
			for _, fixture := range []struct {
				site        storage.NetworkSite
				destination [sha256.Size]byte
			}{{ready, readyDestination}, {pending, pendingDestination}} {
				row, err := restored.NetworkProvision(ctx, installed.SiteID, fixture.site.ProvisionKey)
				check(err)
				if row != fixture.site {
					t.Fatalf("restored provision changed: %+v", row)
				}
				if _, err := restored.BindNetworkProvision(ctx, installed.SiteID, row.ProvisionKey, row.SiteID, wrongDestination); !errors.Is(err, storage.ErrConflict) {
					t.Fatalf("restored provision accepted a new destination: %v", err)
				}
				row, err = restored.BindNetworkProvision(ctx, installed.SiteID, row.ProvisionKey, row.SiteID, fixture.destination)
				check(err)
				if row != fixture.site {
					t.Fatalf("replaying the original destination changed the provision: %+v", row)
				}
			}
			if _, err := restored.CompleteNetworkProvision(ctx, installed.SiteID, ready.ProvisionKey, ready.SiteID, ready.HostID, wrongDestination); !errors.Is(err, storage.ErrConflict) {
				t.Fatalf("restored ready provision accepted an unrelated completion: %v", err)
			}
			row, err := restored.CompleteNetworkProvision(ctx, installed.SiteID, ready.ProvisionKey, ready.SiteID, ready.HostID, readyDestination)
			check(err)
			if row != ready {
				t.Fatalf("restored ready provision changed on identical completion retry: %+v", row)
			}
			request(api, http.MethodPut, updateRoute, fresh.Token, `"1"`, entry(first, false), http.StatusConflict)
			crossed := entry(first, false)
			crossed["desk_origin"] = "https://SECOND.EXAMPLE:443"
			request(api, http.MethodPut, updateRoute, fresh.Token, `"2"`, crossed, http.StatusConflict)
			receipt(request(api, http.MethodPut, updateRoute, fresh.Token, `"2"`, entry(first, false), http.StatusOK), first, `"2"`)
			t.Log("native restore preserved ready and pending provision destinations and local OIDC links, cleared snapshot sessions and browser attempts, and admitted a fresh linked sign-in")
		}
	}
	return capture(source, oldToken), func(snapshot *storage.Store) restoredNetworkCheck {
		return capture(snapshot, signIn(snapshot))
	}
}
