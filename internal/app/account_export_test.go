package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/downloads"
	"pressprout/internal/storage"
)

func TestSelfAccountExportHTTPContract(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if engine == "" || dsn == "" || os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" {
		t.Skip("account export requires a disposable database")
	}
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	check(err)
	t.Cleanup(func() { store.Close() })
	identity := access.New(store)
	site, otherSite, article := uuid.New(), uuid.New(), uuid.New()
	password := uuid.NewString()
	_, err = identity.CreateUser(ctx, site, "operator", password, access.Admin, "", uuid.Nil, true)
	check(err)
	_, err = store.SetSiteRole(ctx, site, "custom:reviewer", "Reviewer", []string{"content.read_draft", "content.preview"}, 0)
	check(err)
	const username = "field-reviewer"
	user, err := identity.CreateUser(ctx, site, username, password, "custom:reviewer", "uk", article, false)
	check(err)
	_, err = identity.CreateUser(ctx, otherSite, username, password, access.Admin, "", uuid.Nil, true)
	check(err)
	signIn := func(siteID uuid.UUID, name string) access.Session {
		t.Helper()
		session, err := identity.SignIn(ctx, siteID, name, password)
		check(err)
		return session
	}
	first, second := signIn(site, username), signIn(site, username)
	other := signIn(otherSite, username)
	operator := signIn(site, "operator")
	const origin = "https://desk.example"
	handler, err := siteHandler(ctx, site, uuid.New(), store, siteConfig{
		admin: origin, public: "https://public.example", preview: "https://preview.example", themesDir: t.TempDir(),
	})
	check(err)
	const path = "/api/v1/session/export"
	call := func(method, target, token string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, origin+target, nil)
		if token != "" {
			req.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: token})
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != status || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("export status = %d, want %d with no-store", w.Code, status)
		}
		if status != http.StatusOK && w.Header().Get("Content-Disposition") != "" {
			t.Fatal("an error was returned as a downloadable account file")
		}
		return w
	}
	for _, token := range []string{"", other.Token} {
		call(http.MethodGet, path, token, http.StatusUnauthorized)
	}
	call(http.MethodGet, path+"?user_id="+user.String(), operator.Token, http.StatusBadRequest)
	call(http.MethodGet, path+"?site_id="+otherSite.String(), first.Token, http.StatusBadRequest)
	head := call(http.MethodHead, path, first.Token, http.StatusOK)
	if head.Body.Len() != 0 || head.Header().Get("Content-Disposition") != `attachment; filename="pressprout-account.json"` {
		t.Fatal("HEAD did not describe the authenticated account attachment")
	}
	get := func(token string) storage.AccountExport {
		t.Helper()
		w := call(http.MethodGet, path, token, http.StatusOK)
		if w.Header().Get("Content-Type") != "application/json" || w.Header().Get("Content-Disposition") != head.Header().Get("Content-Disposition") {
			t.Fatal("account download lost its format or filename")
		}
		// Validate the wire contract independently of Go's storage type.
		var wire map[string]json.RawMessage
		check(json.Unmarshal(w.Body.Bytes(), &wire))
		for key := range wire {
			if !slices.Contains([]string{"format_version", "exported_at", "user_id", "site_id", "username", "role", "locale", "content_id", "capabilities", "active_sessions"}, key) {
				t.Fatalf("unexpected field in private export: %q", key)
			}
		}
		var sessions map[string]json.RawMessage
		check(json.Unmarshal(wire["active_sessions"], &sessions))
		if len(sessions) != 3 || sessions["count"] == nil || sessions["first_expires_at"] == nil || sessions["last_expires_at"] == nil {
			t.Fatal("unexpected session metadata in private export")
		}
		var export storage.AccountExport
		check(json.Unmarshal(w.Body.Bytes(), &export))
		return export
	}
	got := get(first.Token)
	if got.FormatVersion != 1 || got.ExportedAt.IsZero() || got.SiteID != site || got.UserID != user ||
		got.Username != username || got.Role != "custom:reviewer" || got.Locale != "uk" || got.ContentID != article ||
		!slices.Equal(got.Capabilities, []string{"content.read_draft", "content.preview"}) ||
		got.ActiveSessions.Count != 2 || !got.ActiveSessions.FirstExpiresAt.Equal(first.ExpiresAt) || !got.ActiveSessions.LastExpiresAt.Equal(second.ExpiresAt) {
		t.Fatal("export did not match the signed-in user's scoped role and live sessions")
	}
	own := get(operator.Token)
	if own.Username != "operator" || own.ActiveSessions.Count != 1 || !slices.Contains(own.Capabilities, "site.operate") {
		t.Fatal("the site operator received another account's session data")
	}
	check(identity.Revoke(ctx, site, first.Token))
	call(http.MethodGet, path, first.Token, http.StatusUnauthorized)
	if remaining := get(second.Token); remaining.ActiveSessions.Count != 1 || !remaining.ActiveSessions.FirstExpiresAt.Equal(second.ExpiresAt) {
		t.Fatal("revoking another session did not update the export")
	}
	// Cross the response buffer boundary with real account grants. The caller
	// still receives one complete attachment in deterministic package order.
	file, err := downloads.Import(ctx, t.TempDir(), store, site, uuid.Nil, "example.txt", "", strings.NewReader("example"))
	check(err)
	var want []storage.AccountDownloadQuotaExport
	for i := range 72 {
		limit := int64(i + 1)
		pack, err := store.CreateDownloadPackage(ctx, storage.DownloadPackageInput{SiteID: site, Label: "Package " + strconv.Itoa(i),
			Versions: []uuid.UUID{file.ID}, AccountDownloadLimit: limit})
		check(err)
		_, request, digest, err := downloads.GrantCredentials(bytes.Repeat([]byte("k"), 32), site, pack, "account-export")
		check(err)
		_, err = store.IssueAccountDownloadGrant(ctx, site, pack, file.ID, user, request, digest, time.Hour)
		check(err)
		want = append(want, storage.AccountDownloadQuotaExport{PackageID: pack, Limit: limit})
	}
	slices.SortFunc(want, func(a, b storage.AccountDownloadQuotaExport) int {
		return bytes.Compare(a.PackageID[:], b.PackageID[:])
	})
	w := call(http.MethodGet, path, second.Token, http.StatusOK)
	var snapshot storage.AccountExport
	check(json.Unmarshal(w.Body.Bytes(), &snapshot))
	if !slices.Equal(snapshot.DownloadQuotas, want) || snapshot.UserID != user || w.Body.Len() <= 4096 {
		t.Fatal("streamed export lost a package, changed its order or belonged to another account")
	}
	if len(get(operator.Token).DownloadQuotas) != 0 {
		t.Fatal("an unrelated account exported another member's quotas")
	}
	check(identity.ChangeGrant(ctx, site, username, access.Editor, "", uuid.Nil))
	call(http.MethodGet, path, second.Token, http.StatusUnauthorized)
}
