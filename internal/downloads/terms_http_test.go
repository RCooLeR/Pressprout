package downloads

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestPublicDownloadTerms(t *testing.T) {
	const origin = "https://public.example"
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	file, err := stageBlob(t.Context(), root, "", strings.NewReader("test bytes"))
	if err != nil {
		t.Fatal(err)
	}
	file.Name = "fixture.txt"
	site, packageID, id := uuid.New(), uuid.New(), uuid.New()
	token, _, digest, err := GrantCredentials(bytes.Repeat([]byte{2}, 32), site, packageID, "test")
	if err != nil {
		t.Fatal(err)
	}
	expiry := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	const description = "First line\n<fixture> & last"
	access := &testEntitlements{site: site, grant: id, digest: digest, asset: storage.DownloadAsset{PrivateFileVersion: file},
		terms: storage.DownloadGrantTerms{Version: 2, Text: description, Notes: "New maps\r\n<b>fixed</b>", ExpiresAt: expiry}}
	handler, err := newHandler(site, origin, access, dir)
	if err != nil {
		t.Fatal(err)
	}
	path := PathPrefix + id.String()
	termsPath := path + "/terms"
	auth := "Bearer " + token
	serve := func(method, target, body string, expected int, headers ...string) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(method, target, strings.NewReader(body))
		request.Host = "public.example"
		for i := 0; i < len(headers); i += 2 {
			request.Header.Add(headers[i], headers[i+1])
		}
		result := httptest.NewRecorder()
		handler.ServeHTTP(result, request)
		if result.Code != expected || result.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("%s %s got HTTP %d, want %d", method, request.URL.Path, result.Code, expected)
		}
		if strings.Contains(result.Body.String(), token) || strings.Contains(result.Header().Get("Location"), token) {
			t.Fatal("response body or location contained the grant")
		}
		return result
	}
	anonymous := serve(http.MethodGet, termsPath, "", 200, "Accept-Language", "uk")
	if !strings.Contains(anonymous.Body.String(), "Токен завантаження") || strings.Contains(anonymous.Body.String(), "First line") ||
		!strings.Contains(anonymous.Header().Get("Content-Security-Policy"), "form-action 'self'") ||
		anonymous.Header().Get("Referrer-Policy") != "same-origin" {
		t.Fatal("anonymous terms did not show only the localized token form")
	}
	serve(http.MethodGet, termsPath+"?token="+token, "", 404)
	serve(http.MethodGet, path, "", 404)
	pending := serve(http.MethodHead, path, "", 428, "Authorization", auth)
	if pending.Body.Len() != 0 || pending.Header().Get("Link") != "<"+termsPath+`>; rel="terms-of-service"` {
		t.Fatal("pending HEAD did not advertise the terms endpoint")
	}
	apiTerms := serve(http.MethodGet, termsPath, "", 200, "Authorization", auth, "Accept", "application/json")
	var policy storage.DownloadGrantTerms
	if err := json.Unmarshal(apiTerms.Body.Bytes(), &policy); err != nil || policy.Accepted || policy.Version != 2 ||
		policy.Text != description || !policy.ExpiresAt.IsZero() {
		t.Fatal("incorrect API policy representation")
	}
	serve(http.MethodPost, termsPath, `{"version":2,"accepted":true,"accepted":true}`, 400, "Content-Type", "application/json", "Authorization", auth)
	stale := serve(http.MethodPost, termsPath, `{"version":1,"accepted":true}`, 412, "Content-Type", "application/json", "Authorization", auth)
	if strings.Contains(stale.Body.String(), "First line") {
		t.Fatal("stale response disclosed terms")
	}
	form := url.Values{"token": {token}}.Encode()
	serve(http.MethodPost, termsPath, form, 403, "Content-Type", "application/x-www-form-urlencoded", "Origin", "https://other.example")
	serve(http.MethodPost, termsPath, form, 403, "Content-Type", "application/x-www-form-urlencoded", "Origin", origin, "Origin", origin)
	cookieResponse := serve(http.MethodPost, termsPath, form, 303, "Content-Type", "application/x-www-form-urlencoded", "Origin", origin)
	cookies := cookieResponse.Result().Cookies()
	if len(cookies) != 1 || cookieResponse.Header().Get("Location") != termsPath {
		t.Fatal("token entry did not return to the terms endpoint")
	}
	cookie := cookies[0]
	if cookie.Path != path || cookie.Domain != "" || !cookie.Secure || !cookie.HttpOnly ||
		cookie.SameSite != http.SameSiteStrictMode || !cookie.Expires.Equal(expiry) {
		t.Fatal("cookie did not use grant path and strict secure attributes")
	}
	cookieHeader := cookie.Name + "=" + cookie.Value
	htmlTerms := serve(http.MethodGet, termsPath, "", 200, "Cookie", cookieHeader)
	if !strings.Contains(htmlTerms.Body.String(), "First line<br>&lt;fixture&gt; &amp; last") ||
		!strings.Contains(htmlTerms.Body.String(), "<h2>What is new in this version</h2><p>New maps<br>&lt;b&gt;fixed&lt;/b&gt;</p>") ||
		!strings.Contains(htmlTerms.Body.String(), `name="version" value="2"`) ||
		strings.Contains(htmlTerms.Body.String(), " checked") {
		t.Fatal("terms text or unchecked acceptance was incorrect")
	}
	serve(http.MethodGet, path, "", 428, "Cookie", cookieHeader)
	serve(http.MethodGet, termsPath, "", 404, "Cookie", cookieHeader+"; "+cookie.Name+`="invalid"`)
	serve(http.MethodGet, termsPath, "", 404, "Cookie", cookieHeader, "Authorization", auth)
	serve(http.MethodGet, PathPrefix+uuid.NewString()+"/terms", "", 200, "Cookie", cookieHeader)
	serve(http.MethodPost, termsPath, "version=2", 400, "Content-Type", "application/x-www-form-urlencoded", "Origin", origin, "Cookie", cookieHeader)
	if access.audits.Load() != 0 {
		t.Fatal("policy and pending transfer requests changed statistics")
	}
	serve(http.MethodPost, termsPath, "version=2&accepted=true", 303, "Content-Type", "application/x-www-form-urlencoded", "Origin", origin, "Cookie", cookieHeader)
	accepted := serve(http.MethodGet, termsPath, "", 200, "Cookie", cookieHeader)
	if !strings.Contains(accepted.Body.String(), `href="`+path+`"`) {
		t.Fatal("accepted terms page did not link to the original byte route")
	}
	if result := serve(http.MethodGet, path, "", 206, "Cookie", cookieHeader, "Range", "bytes=0-3"); result.Body.String() != "test" {
		t.Fatal("accepted download did not preserve range semantics")
	}
	access.terms.Accepted = false
	serve(http.MethodPost, termsPath, `{"version":2,"accepted":true}`, 200, "Content-Type", "application/json", "Authorization", auth)
	serve(http.MethodGet, path, "", 200, "Authorization", auth)
	if access.audits.Load() != 2 {
		t.Fatal("ordinary and ranged downloads did not retain statistics")
	}
	access.revoked.Store(true)
	for _, target := range []string{path, termsPath} {
		result := serve(http.MethodGet, target, "", 404, "Cookie", cookieHeader)
		if strings.Contains(result.Body.String(), "First line") || result.Header().Get("Link") != "" {
			t.Fatal("revoked grant disclosed terms or was still discoverable")
		}
	}
}
