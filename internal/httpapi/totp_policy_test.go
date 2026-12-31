package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestTOTPEnrollmentAllowedPaths(t *testing.T) {
	allowed := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/session"},
		{http.MethodDelete, "/api/v1/session"},
		{http.MethodPost, "/api/v1/auth/sign-out"},
		{http.MethodGet, "/api/v1/session/authenticator"},
		{http.MethodPost, "/api/v1/session/authenticator/setup"},
		{http.MethodPost, "/api/v1/session/authenticator"},
		{http.MethodPost, "/api/v1/session/authenticator/recovery-codes"},
		{http.MethodPost, "/api/v1/account/totp/setup"},
	}
	for _, tc := range allowed {
		if !isTOTPEnrollmentAllowedPath(tc.method, tc.path) {
			t.Errorf("%s %s should be allowed during required TOTP enrollment", tc.method, tc.path)
		}
	}

	blocked := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/content"},
		{http.MethodPost, "/api/v1/content"},
		{http.MethodGet, "/api/v1/users"},
		{http.MethodPut, "/api/v1/session/password"},
		{http.MethodGet, "/api/v1/security/totp-policy"},
		{http.MethodPut, "/api/v1/security/totp-policy"},
		{http.MethodPut, "/api/v1/site/general"},
	}
	for _, tc := range blocked {
		if isTOTPEnrollmentAllowedPath(tc.method, tc.path) {
			t.Errorf("%s %s must be blocked when TOTP enrollment is required", tc.method, tc.path)
		}
	}
}

func TestTOTPPolicyEndpointAuthAndValidation(t *testing.T) {
	api := &API{}
	editor := access.Principal{
		UserID: uuid.New(),
		SiteID: uuid.New(),
		Role:   access.Editor,
		Access: storage.UserGrant{Role: "editor"}.Access(),
	}
	admin := access.Principal{
		UserID: uuid.New(),
		SiteID: uuid.New(),
		Role:   access.Admin,
		Access: storage.UserGrant{Role: "admin"}.Access(),
	}

	// Non-settings actor gets 403 on GET and PUT.
	rec := httptest.NewRecorder()
	api.readTOTPPolicy(rec, httptest.NewRequest(http.MethodGet, "/api/v1/security/totp-policy", nil), editor)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("GET totp-policy as editor: status = %d, want 403", rec.Code)
	}

	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/security/totp-policy", bytes.NewBufferString(`{"expected_version":0,"required_roles":["admin"]}`))
	req.Header.Set("Content-Type", "application/json")
	api.saveTOTPPolicy(rec, req, editor)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("PUT totp-policy as editor: status = %d, want 403", rec.Code)
	}

	// Missing expected_version gets 422.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/security/totp-policy", bytes.NewBufferString(`{"required_roles":["admin"]}`))
	req.Header.Set("Content-Type", "application/json")
	api.saveTOTPPolicy(rec, req, admin)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("PUT totp-policy missing expected_version: status = %d, want 422", rec.Code)
	}

	// Negative expected_version gets 422.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/security/totp-policy", bytes.NewBufferString(`{"expected_version":-1,"required_roles":["admin"]}`))
	req.Header.Set("Content-Type", "application/json")
	api.saveTOTPPolicy(rec, req, admin)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("PUT totp-policy negative expected_version: status = %d, want 422", rec.Code)
	}

	// Unknown JSON member gets 400.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/security/totp-policy", bytes.NewBufferString(`{"expected_version":0,"required_roles":[],"extra":true}`))
	req.Header.Set("Content-Type", "application/json")
	api.saveTOTPPolicy(rec, req, admin)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT totp-policy unknown field: status = %d, want 400", rec.Code)
	}
}

func TestBreachedPasswordHTTPProblem(t *testing.T) {
	check := func(name string, fn func(http.ResponseWriter)) {
		t.Helper()
		rec := httptest.NewRecorder()
		fn(rec)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: status = %d, want 422", name, rec.Code)
		}
		var body struct {
			Type  string `json:"type"`
			Title string `json:"title"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s: decode problem: %v", name, err)
		}
		if body.Type != "urn:pressprout:problem:password-breached" {
			t.Fatalf("%s: type = %q", name, body.Type)
		}
		if body.Title != "Choose a password that does not appear in known data breaches." {
			t.Fatalf("%s: title = %q", name, body.Title)
		}
	}

	check("failure", func(w http.ResponseWriter) { failure(w, access.ErrPasswordBreached) })
	check("accountChangeFailure", func(w http.ResponseWriter) { accountChangeFailure(w, access.ErrPasswordBreached) })
	check("recoveryError", func(w http.ResponseWriter) { recoveryError(w, access.ErrPasswordBreached) })
	check("managedUserFailure", func(w http.ResponseWriter) { managedUserFailure(w, access.ErrPasswordBreached) })
}

func TestSessionCapabilitiesCommentSeparation(t *testing.T) {
	for _, role := range []string{"admin", "editor", "publisher", "translator", "author", "reviewer"} {
		p := access.Principal{Access: storage.UserGrant{UserID: uuid.New(), Role: role}.Access()}
		if !slices.Contains(sessionCapabilities(p), "comment") {
			t.Errorf("role %q missing comment capability in sessionCapabilities", role)
		}
	}
	viewer := access.Principal{Access: storage.UserGrant{UserID: uuid.New(), Role: "viewer"}.Access()}
	if slices.Contains(sessionCapabilities(viewer), "comment") {
		t.Fatal("viewer must not have comment capability in sessionCapabilities")
	}
	customCommenter := access.Principal{
		Access: storage.AccessFromCapabilities("en", []string{"view", "comment"}),
	}
	if !slices.Contains(sessionCapabilities(customCommenter), "comment") {
		t.Fatal("custom view+comment role missing comment capability in sessionCapabilities")
	}
}

func TestOpenAPICatalogIncludesTOTPPolicy(t *testing.T) {
	catalog, err := OperationCatalog()
	if err != nil {
		t.Fatalf("OperationCatalog failed: %v", err)
	}
	for _, pattern := range []string{
		"GET /api/v1/security/totp-policy",
		"PUT /api/v1/security/totp-policy",
	} {
		if _, ok := catalog.ByRoute(pattern); !ok {
			t.Errorf("OpenAPI catalog missing %s", pattern)
		}
	}
}
