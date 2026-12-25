package downloads

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestSignAndVerifyGrantLink(t *testing.T) {
	key := bytes.Repeat([]byte{0x42}, 32)
	otherKey := bytes.Repeat([]byte{0x43}, 32)
	site, pack, grant := uuid.New(), uuid.New(), uuid.New()
	token, _, _, err := GrantCredentials(key, site, pack, "signed-link-test-key")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	exp := now.Add(5 * time.Minute)

	ticket, err := SignGrantLink(key, site, grant, token, exp)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(ticket, token) {
		t.Fatal("raw bearer token leaked verbatim inside signed link ticket")
	}
	gotToken, gotExp, ok := VerifyGrantLink(key, site, grant, ticket, now)
	if !ok || gotToken != token || !gotExp.Equal(exp) {
		t.Fatalf("VerifyGrantLink = (%q, %v, %v), want (%q, %v, true)", gotToken, gotExp, ok, token, exp)
	}
	// Expired ticket is rejected.
	if _, _, ok := VerifyGrantLink(key, site, grant, ticket, exp); ok {
		t.Fatal("accepted expired ticket at exact expiry boundary")
	}
	// Wrong key, site, grant, or tampered bit are rejected.
	if _, _, ok := VerifyGrantLink(otherKey, site, grant, ticket, now); ok {
		t.Fatal("accepted ticket with wrong key")
	}
	if _, _, ok := VerifyGrantLink(key, uuid.New(), grant, ticket, now); ok {
		t.Fatal("accepted ticket for different site")
	}
	if _, _, ok := VerifyGrantLink(key, site, uuid.New(), ticket, now); ok {
		t.Fatal("accepted ticket for different grant")
	}
	tampered := []byte(ticket)
	if tampered[10] == 'A' {
		tampered[10] = 'B'
	} else {
		tampered[10] = 'A'
	}
	if _, _, ok := VerifyGrantLink(key, site, grant, string(tampered), now); ok {
		t.Fatal("accepted tampered ticket")
	}
}

func TestSignedLinkDownloadDelivery(t *testing.T) {
	dir := t.TempDir()
	payload := []byte("gated report pdf bytes")
	file := storeTestBlob(t, dir, "application/pdf", payload)
	file.Name = "report.pdf"

	key := bytes.Repeat([]byte{0x77}, 32)
	site, pack, grant := uuid.New(), uuid.New(), uuid.New()
	token, _, digest, err := GrantCredentials(key, site, pack, "normal-link-delivery")
	if err != nil {
		t.Fatal(err)
	}
	e := &testEntitlements{
		site:   site,
		grant:  grant,
		digest: digest,
		asset:  storage.DownloadAsset{PrivateFileVersion: file},
	}
	handler, err := newHandlerWithOptions(site, "https://files.example", e, dir, HandlerOptions{LinkKey: key})
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := SignGrantLink(key, site, grant, token, time.Now().UTC().Add(5*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	linkPath := SignedLinkPath(grant, ticket)

	// Plain GET <a href> delivers bytes with strict private headers and no Authorization header.
	req := httptest.NewRequest(http.MethodGet, "https://files.example"+linkPath, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), payload) {
		t.Fatalf("signed link GET returned %d body=%q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "private, no-store" || rec.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("missing privacy headers: %v", rec.Header())
	}
	if !strings.Contains(rec.Header().Get("Content-Disposition"), "report.pdf") {
		t.Fatalf("unexpected disposition: %q", rec.Header().Get("Content-Disposition"))
	}

	// Range request over signed link works.
	rangeReq := httptest.NewRequest(http.MethodGet, "https://files.example"+linkPath, nil)
	rangeReq.Header.Set("Range", "bytes=0-4")
	rangeRec := httptest.NewRecorder()
	handler.ServeHTTP(rangeRec, rangeReq)
	if rangeRec.Code != http.StatusPartialContent || rangeRec.Body.String() != "gated" {
		t.Fatalf("range over signed link returned %d body=%q", rangeRec.Code, rangeRec.Body.String())
	}

	// Base /download/<grant> still rejects query strings.
	badBase := httptest.NewRequest(http.MethodGet, "https://files.example"+PathPrefix+grant.String()+"?t="+ticket, nil)
	badBaseRec := httptest.NewRecorder()
	handler.ServeHTTP(badBaseRec, badBase)
	if badBaseRec.Code != http.StatusNotFound {
		t.Fatalf("base download route accepted query string: %d", badBaseRec.Code)
	}

	// Extra query parameter on /link is rejected.
	extraReq := httptest.NewRequest(http.MethodGet, "https://files.example"+linkPath+"&extra=1", nil)
	extraRec := httptest.NewRecorder()
	handler.ServeHTTP(extraRec, extraReq)
	if extraRec.Code != http.StatusNotFound {
		t.Fatalf("signed link accepted extra query param: %d", extraRec.Code)
	}

	// Expired signed link returns 404.
	expiredTicket, err := SignGrantLink(key, site, grant, token, time.Now().UTC().Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	expReq := httptest.NewRequest(http.MethodGet, "https://files.example"+SignedLinkPath(grant, expiredTicket), nil)
	expRec := httptest.NewRecorder()
	handler.ServeHTTP(expRec, expReq)
	if expRec.Code != http.StatusNotFound {
		t.Fatalf("expired signed link returned %d", expRec.Code)
	}

	// Terms-required grant sets HttpOnly grant cookie and redirects 303 to /terms.
	e.authErr = storage.ErrDownloadTermsRequired
	termsRec := httptest.NewRecorder()
	handler.ServeHTTP(termsRec, httptest.NewRequest(http.MethodGet, "https://files.example"+linkPath, nil))
	if termsRec.Code != http.StatusSeeOther || termsRec.Header().Get("Location") != PathPrefix+grant.String()+"/terms" {
		t.Fatalf("terms redirect got %d loc=%q", termsRec.Code, termsRec.Header().Get("Location"))
	}
	cookies := termsRec.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].Value != token || cookies[0].Path != PathPrefix+grant.String() {
		t.Fatalf("unexpected terms cookie: %+v", cookies)
	}

	// Password-required grant sets HttpOnly grant cookie and redirects 303 to /unlock.
	e.authErr = storage.ErrDownloadPasswordRequired
	passRec := httptest.NewRecorder()
	handler.ServeHTTP(passRec, httptest.NewRequest(http.MethodGet, "https://files.example"+linkPath, nil))
	if passRec.Code != http.StatusSeeOther || passRec.Header().Get("Location") != PathPrefix+grant.String()+"/unlock" {
		t.Fatalf("password redirect got %d loc=%q", passRec.Code, passRec.Header().Get("Location"))
	}

	// Handler without LinkKey refuses /link cleanly with 404.
	noKeyHandler, err := newHandler(site, "https://files.example", e, dir)
	if err != nil {
		t.Fatal(err)
	}
	noKeyRec := httptest.NewRecorder()
	noKeyHandler.ServeHTTP(noKeyRec, httptest.NewRequest(http.MethodGet, "https://files.example"+linkPath, nil))
	if noKeyRec.Code != http.StatusNotFound {
		t.Fatalf("handler without LinkKey accepted signed link: %d", noKeyRec.Code)
	}
}
