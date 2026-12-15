package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestDownloadEditHTTPContract covers editing downloads from the desk: rename and
// limits under the package revision, the impact count before shrinking limits,
// changelog notes, unbinding a version only without grants, and issuing grants
// with the server's grant key (token shown once, recoverable by idempotency key).
func TestDownloadEditHTTPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host := uuid.New(), uuid.New()
	identity := access.New(store)
	login := func(name string, role access.Role) string {
		t.Helper()
		password := uuid.NewString()
		_, err := identity.CreateUser(ctx, site, name, password, role, "", role == access.Admin)
		must(err)
		session, err := identity.SignIn(ctx, site, name, password)
		must(err)
		return session.Token
	}
	operator, editor := login("edit-admin", access.Admin), login("edit-editor", access.Editor)
	origin, _ := url.Parse("https://desk.example")
	public, _ := url.Parse("https://files.example")
	key := []byte(strings.Repeat("k", 32))
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: public, DownloadGrantKey: key})
	must(err)
	request := editorialAIRequest(t, &api, origin)
	digest := func(value string) string {
		sum := sha256.Sum256([]byte(value))
		return hex.EncodeToString(sum[:])
	}
	register := func(name string) storage.PrivateFileVersion {
		t.Helper()
		version, err := store.RegisterPrivateFileVersion(ctx, site, storage.PrivateFileVersion{Checksum: digest(name), Size: 4096, ContentType: "application/pdf", Name: name})
		must(err)
		return version
	}
	first, second, third := register("handbook-1.pdf"), register("handbook-2.pdf"), register("handbook-3.pdf")
	pack, err := store.CreateDownloadPackage(ctx, storage.DownloadPackageInput{SiteID: site, Label: "Handbook",
		Versions: []uuid.UUID{first.ID, second.ID, third.ID}, Quota: 10, DownloadLimit: 3})
	must(err)
	base := "/api/v1/downloads/packages/" + pack.String()
	detail := func(reply *httptest.ResponseRecorder) storage.DownloadPackageDetail {
		t.Helper()
		var value storage.DownloadPackageDetail
		must(json.Unmarshal(reply.Body.Bytes(), &value))
		return value
	}

	t.Run("access", func(t *testing.T) {
		request("PUT", base+"/label", editor, versionTag(1), map[string]string{"label": "Other"}, 403)
		request("POST", base+"/grants", editor, "", map[string]any{"version_id": first.ID, "idempotency_key": uuid.NewString()}, 403)
		request("POST", base+"/limits/impact", editor, "", map[string]any{"quota": 1}, 403)
		request("DELETE", base+"/files/"+third.ID.String(), editor, "", nil, 403)
	})

	t.Run("persistent link on the public origin without a grant key", func(t *testing.T) {
		dir := t.TempDir()
		noKey, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: public, PrivateFilesDir: dir})
		must(err)
		call := editorialAIRequest(t, &noKey, origin)
		file, err := downloads.Import(ctx, dir, store, site, uuid.Nil, "release.txt", "", strings.NewReader("version one"))
		must(err)
		next, err := downloads.Import(ctx, dir, store, site, uuid.Nil, "replacement.txt", "", strings.NewReader("version two"))
		must(err)
		pkg, err := store.CreateDownloadPackage(ctx, storage.DownloadPackageInput{SiteID: site, Label: "Release", Versions: []uuid.UUID{file.ID, next.ID}})
		must(err)
		path := "/api/v1/downloads/packages/" + pkg.String()
		endpoint := path + "/public"
		link := "https://files.example/download/public/" + pkg.String()
		handler, err := downloads.NewHandler(site, public.String(), store, dir)
		must(err)
		read := func(method, address, byteRange string, status int, body string) {
			t.Helper()
			req := httptest.NewRequest(method, address, nil)
			if byteRange != "" {
				req.Header.Set("Range", byteRange)
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			if w.Code != status || (status < 400 && w.Body.String() != body) || (status >= 400 && w.Header().Get("ETag") != "") {
				t.Fatalf("%s %s: %d %q", method, address, w.Code, w.Body.String())
			}
		}
		read("GET", link, "", 404, "")
		input := map[string]any{"version_id": file.ID}
		call("PUT", endpoint, editor, versionTag(1), input, 403)
		call("PUT", endpoint, operator, "", input, 428)
		call("PUT", endpoint, operator, versionTag(1), map[string]any{}, 422)
		call("PUT", endpoint, operator, versionTag(1), map[string]any{"version_id": first.ID}, 404)
		call("PUT", base+"/public", operator, versionTag(1), map[string]any{"version_id": first.ID}, 409)
		reply := call("PUT", endpoint, operator, versionTag(1), input, 200)
		var result downloadDetailResponse
		must(json.Unmarshal(reply.Body.Bytes(), &result))
		if result.PublicURL != link || result.GrantsIssued != 0 || result.Revision != 2 || result.PublicVersionID == nil || *result.PublicVersionID != file.ID {
			t.Fatalf("public download response %+v", result)
		}
		read("GET", link, "", 200, "version one")
		read("HEAD", link, "", 200, "")
		read("GET", link, "bytes=8-10", 206, "one")
		read("GET", link+"/terms", "", 404, "")
		read("GET", link+"?x=1", "", 404, "")
		read("GET", strings.Replace(link, "files.example", "desk.example", 1), "", 404, "")
		read("POST", link, "", 405, "")
		call("DELETE", path+"/files/"+file.ID.String(), operator, "", nil, 409)
		call("PUT", endpoint, operator, versionTag(1), map[string]bool{"withdraw": true}, 412)
		replaced := detail(call("PUT", endpoint, operator, versionTag(2), map[string]any{"version_id": next.ID}, 200))
		if replaced.Transfers != 2 || replaced.GrantsIssued != 0 {
			t.Fatalf("public download counts %+v", replaced)
		}
		read("GET", link, "", 200, "version two")
		call("PUT", endpoint, operator, versionTag(3), map[string]bool{"withdraw": true}, 200)
		read("HEAD", link, "", 404, "")
		read("GET", link, "bytes=0-1", 404, "")
	})

	t.Run("label", func(t *testing.T) {
		current := detail(request("GET", base, operator, "", nil, 200))
		if current.Revision != 1 {
			t.Fatalf("new package revision %d", current.Revision)
		}
		request("PUT", base+"/label", operator, "", map[string]string{"label": "Handbook 2027"}, 428)
		request("PUT", base+"/label", operator, versionTag(1), map[string]string{"label": ""}, 422)
		renamed := request("PUT", base+"/label", operator, versionTag(1), map[string]string{"label": "Handbook 2027"}, 200)
		if got := detail(renamed); got.Label != "Handbook 2027" || got.Revision != 2 || renamed.Header().Get("ETag") != versionTag(2) {
			t.Fatalf("renamed %+v", got)
		}
		if stale := detail(request("PUT", base+"/label", operator, versionTag(1), map[string]string{"label": "Lost"}, 412)); stale.Label != "Handbook 2027" {
			t.Fatalf("stale rename returned %+v", stale)
		}
	})

	var token, grantID string
	idempotency := uuid.NewString()
	t.Run("issue grant", func(t *testing.T) {
		var page struct {
			CanIssue bool `json:"can_issue"`
		}
		must(json.Unmarshal(request("GET", base+"/grants", operator, "", nil, 200).Body.Bytes(), &page))
		if !page.CanIssue {
			t.Fatal("a server with a grant key cannot issue grants")
		}
		body := map[string]any{"version_id": first.ID, "idempotency_key": idempotency, "ttl_seconds": 3600}
		request("POST", base+"/grants", operator, "", map[string]any{"version_id": first.ID, "idempotency_key": "short"}, 422)
		request("POST", base+"/grants", operator, "", map[string]any{"version_id": first.ID, "idempotency_key": idempotency, "ttl_seconds": 90000}, 422)
		request("POST", base+"/grants", operator, "", map[string]any{"version_id": uuid.New(), "idempotency_key": uuid.NewString()}, 404)
		var issued DownloadGrantIssue
		reply := request("POST", base+"/grants", operator, "", body, 201)
		must(json.Unmarshal(reply.Body.Bytes(), &issued))
		expected, _, tokenDigest, err := downloads.GrantCredentials(key, site, pack, idempotency)
		must(err)
		if issued.Token != expected || issued.VersionID != first.ID || issued.DownloadLimit != 3 ||
			issued.DownloadURL != "https://files.example/download/"+issued.ID.String() || !strings.HasSuffix(issued.TermsURL, "/terms") ||
			time.Until(issued.ExpiresAt) < 59*time.Minute {
			t.Fatalf("issued %+v", issued)
		}
		token, grantID = issued.Token, issued.ID.String()
		// A lost response is recovered with the same key, without spending quota again.
		var again DownloadGrantIssue
		must(json.Unmarshal(request("POST", base+"/grants", operator, "", body, 201).Body.Bytes(), &again))
		if again.ID != issued.ID || again.Token != issued.Token || detail(request("GET", base, operator, "", nil, 200)).GrantsIssued != 1 {
			t.Fatalf("replay %+v", again)
		}
		request("POST", base+"/grants", operator, "", map[string]any{"version_id": second.ID, "idempotency_key": idempotency}, 409)
		if _, err := store.AuthorizeDownload(ctx, site, issued.ID, tokenDigest, "GET", false); err != nil {
			t.Fatalf("the issued token does not authorize the download: %v", err)
		}
		// The grants list never shows the token.
		if listed := request("GET", base+"/grants", operator, "", nil, 200); bytes.Contains(listed.Body.Bytes(), []byte(token)) {
			t.Fatal("the grants list leaked a token")
		}
		withoutKey, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: public})
		must(err)
		keyless := editorialAIRequest(t, &withoutKey, origin)
		keyless("POST", base+"/grants", operator, "", map[string]any{"version_id": first.ID, "idempotency_key": uuid.NewString()}, 503)
		must(json.Unmarshal(keyless("GET", base+"/grants", operator, "", nil, 200).Body.Bytes(), &page))
		if page.CanIssue {
			t.Fatal("a server without a grant key offers to issue grants")
		}
	})

	t.Run("notes", func(t *testing.T) {
		path := base + "/files/" + first.ID.String() + "/notes"
		request("PUT", path, operator, "", map[string]string{"notes": "x"}, 428)
		request("PUT", path, operator, versionTag(0), map[string]string{"notes": strings.Repeat("é", storage.MaxDownloadNotesBytes)}, 422)
		saved := request("PUT", path, operator, versionTag(0), map[string]string{"notes": "Fixed the planting table.\nNew maps."}, 200)
		var notes storage.DownloadVersionNotes
		must(json.Unmarshal(saved.Body.Bytes(), &notes))
		if notes.Revision != 1 || saved.Header().Get("ETag") != versionTag(1) {
			t.Fatalf("saved notes %+v", notes)
		}
		must(json.Unmarshal(request("PUT", path, operator, versionTag(0), map[string]string{"notes": "Lost"}, 412).Body.Bytes(), &notes))
		if notes.Notes != "Fixed the planting table.\nNew maps." {
			t.Fatalf("stale notes returned %+v", notes)
		}
		for _, version := range detail(request("GET", base, operator, "", nil, 200)).Versions {
			if version.VersionID == first.ID && (version.Notes != notes.Notes || version.NotesRevision != 1) {
				t.Fatalf("detail notes %+v", version)
			}
		}
		request("PUT", base+"/files/"+uuid.NewString()+"/notes", operator, versionTag(0), map[string]string{"notes": "x"}, 404)
		terms, err := store.DownloadGrantTerms(ctx, site, uuid.MustParse(grantID), hexDigestOfToken(t, token))
		must(err)
		if terms.Notes != notes.Notes {
			t.Fatalf("the grant's terms carry notes %q", terms.Notes)
		}
	})

	t.Run("unbind", func(t *testing.T) {
		request("DELETE", base+"/files/"+first.ID.String(), operator, "", nil, 409)
		if got := detail(request("DELETE", base+"/files/"+third.ID.String(), operator, "", nil, 200)); got.VersionCount != 2 {
			t.Fatalf("unbound %+v", got)
		}
		request("DELETE", base+"/files/"+third.ID.String(), operator, "", nil, 404)
	})

	t.Run("limits", func(t *testing.T) {
		grant := uuid.MustParse(grantID)
		tokenDigest := hexDigestOfToken(t, token)
		for range 2 {
			asset, err := store.AuthorizeDownload(ctx, site, grant, tokenDigest, "GET", false)
			must(err)
			must(store.AdmitDownloadTransfer(ctx, site, grant, asset.AuditID, tokenDigest, 200))
			must(store.RecordDownloadResult(ctx, site, asset.AuditID, 200, 4096))
		}
		shrink := map[string]any{"quota": 10, "download_limit": 2, "account_download_limit": 0, "expires_at": nil}
		var impact storage.DownloadLimitImpact
		must(json.Unmarshal(request("POST", base+"/limits/impact", operator, "", shrink, 200).Body.Bytes(), &impact))
		if impact != (storage.DownloadLimitImpact{ActiveGrants: 1, ExhaustedGrants: 1, AffectedGrants: 1}) {
			t.Fatalf("impact %+v", impact)
		}
		request("PUT", base+"/limits", operator, versionTag(1), shrink, 412)
		request("PUT", base+"/limits", operator, versionTag(2), map[string]any{"quota": 10, "download_limit": 2, "account_download_limit": 1}, 409)
		var saved struct {
			Package storage.DownloadPackageDetail `json:"package"`
			Impact  storage.DownloadLimitImpact   `json:"impact"`
		}
		must(json.Unmarshal(request("PUT", base+"/limits", operator, versionTag(2), shrink, 200).Body.Bytes(), &saved))
		if saved.Package.DownloadLimit != 2 || saved.Package.Revision != 3 || saved.Impact.ExhaustedGrants != 1 {
			t.Fatalf("saved limits %+v", saved)
		}
		asset, err := store.AuthorizeDownload(ctx, site, grant, tokenDigest, "GET", false)
		must(err)
		if err := store.AdmitDownloadTransfer(ctx, site, grant, asset.AuditID, tokenDigest, 200); err != storage.ErrDownloadTransferQuota {
			t.Fatalf("an exhausted grant admitted a transfer: %v", err)
		}
		must(store.VerifyDownloadTransferLimits(ctx))
		// Raising the limit again lets the grant download; an earlier expiry caps it.
		soon := time.Now().UTC().Add(10 * time.Minute).Truncate(time.Second)
		raise := map[string]any{"quota": 10, "download_limit": 5, "account_download_limit": 0, "expires_at": soon}
		must(json.Unmarshal(request("POST", base+"/limits/impact", operator, "", raise, 200).Body.Bytes(), &impact))
		if impact.ExhaustedGrants != 0 || impact.ShortenedGrants != 1 {
			t.Fatalf("raise impact %+v", impact)
		}
		must(json.Unmarshal(request("PUT", base+"/limits", operator, versionTag(3), raise, 200).Body.Bytes(), &saved))
		if saved.Package.ExpiresAt == nil || !saved.Package.ExpiresAt.Equal(soon) {
			t.Fatalf("expiry %+v", saved.Package.ExpiresAt)
		}
		asset, err = store.AuthorizeDownload(ctx, site, grant, tokenDigest, "GET", false)
		must(err)
		must(store.AdmitDownloadTransfer(ctx, site, grant, asset.AuditID, tokenDigest, 200))
		must(store.VerifyDownloadTransferLimits(ctx))
		request("PUT", base+"/limits", operator, versionTag(4), map[string]any{"quota": 10, "download_limit": 5, "expires_at": time.Now().Add(-time.Hour)}, 422)
		var log struct {
			Items []storage.DownloadLogEntry `json:"items"`
		}
		must(json.Unmarshal(request("GET", "/api/v1/downloads/log?package="+pack.String()+"&event=package_changed", operator, "", nil, 200).Body.Bytes(), &log))
		if len(log.Items) != 3 {
			t.Fatalf("package changes in the log: %+v", log.Items)
		}
	})
}

func hexDigestOfToken(t *testing.T, token string) string {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
