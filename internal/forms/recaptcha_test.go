package forms

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/formservice"
	"github.com/RCooLeR/Pressprout/internal/recaptcha"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

const protectedSiteKey = "6Lc_site-key_for-tests_0123456789abcdefg"

type recaptchaFixture struct {
	settings storage.RecaptchaSettings
	err      error
}

func (f *recaptchaFixture) ReadRecaptchaSettings(_ context.Context, _ uuid.UUID) (storage.RecaptchaSettings, error) {
	return f.settings, f.err
}

// googleFixture answers siteverify like Google: a token is good once, on the given host.
type googleFixture struct {
	calls    atomic.Int32
	hostname string
	used     map[string]bool
	down     bool
}

func (g *googleFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.calls.Add(1)
	if g.down {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	_ = r.ParseForm()
	token := r.PostForm.Get("response")
	ok := strings.HasPrefix(token, "good") && !g.used[token]
	g.used[token] = true
	answer := map[string]any{"success": ok, "hostname": g.hostname}
	if !ok {
		answer["error-codes"] = []string{"timeout-or-duplicate"}
	}
	_ = json.NewEncoder(w).Encode(answer)
}

func protectedFixture(t *testing.T, withVerifier bool) (http.Handler, *fixtureStore, *recaptchaFixture, *googleFixture) {
	t.Helper()
	_, store := fixture(t)
	settings := &recaptchaFixture{settings: storage.RecaptchaSettings{Enabled: true, SiteKey: protectedSiteKey, Version: 1}}
	google := &googleFixture{hostname: "library.example", used: map[string]bool{}}
	server := httptest.NewServer(google)
	t.Cleanup(server.Close)
	protection := Recaptcha{Settings: settings}
	if withVerifier {
		protection.Verifier = recaptcha.NewWithClient("test-secret-0123456789abcdef", server.URL, server.Client())
	}
	h, err := NewProtectedHandler(store.site, testOrigin, store, protection)
	if err != nil {
		t.Fatal(err)
	}
	return h, store, settings, google
}

func protectedPayload(store *fixtureStore, id uuid.UUID, token string) url.Values {
	values := url.Values{"submission_id": {id.String()}, "version": {"5"}, store.definition.Fields[0].ID.String(): {"1999"}}
	if token != "" {
		values.Set(formservice.RecaptchaField, token)
	}
	return values
}

func jsonPost(h http.Handler, body string) (*httptest.ResponseRecorder, map[string]any) {
	req := httptest.NewRequest(http.MethodPost, testOrigin+testPath, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", resultMediaType)
	req.Header.Set("Origin", testOrigin)
	response := httptest.NewRecorder()
	h.ServeHTTP(response, req)
	result := map[string]any{}
	_ = json.Unmarshal(response.Body.Bytes(), &result)
	return response, result
}

func TestProtectedFormOffersTheCheckOnlyOnRequest(t *testing.T) {
	h, _, settings, google := protectedFixture(t, true)
	get := request(h, http.MethodGet, testOrigin+testPath, "")
	markup := get.Body.String()
	policy := get.Header().Get("Content-Security-Policy")
	if get.Code != 200 || !strings.Contains(markup, `data-sitekey="`+protectedSiteKey+`"`) || !strings.Contains(markup, "data-recaptcha-start") ||
		strings.Contains(markup, "recaptcha/api.js") || !strings.Contains(policy, "script-src 'self' https://www.google.com/recaptcha/ https://www.gstatic.com/recaptcha/") ||
		!strings.Contains(policy, "frame-src https://www.google.com/recaptcha/ https://recaptcha.google.com/recaptcha/") || google.calls.Load() != 0 {
		t.Fatalf("protected form page: %d %q", get.Code, policy)
	}
	// The page never loads Google's script itself; submit.js adds it after the visitor's click.
	if !strings.Contains(string(submitScript), "https://www.google.com/recaptcha/api.js?onload=pressproutRecaptchaReady&render=explicit") {
		t.Fatal("submit.js lost the click-to-load script address")
	}
	settings.settings.Enabled = false
	plain := request(h, http.MethodGet, testOrigin+testPath, "")
	if strings.Contains(plain.Body.String(), "data-recaptcha-start") || plain.Header().Get("Content-Security-Policy") != basePolicy {
		t.Fatal("disabled protection still changed the page")
	}
	settings.err = errors.New("database down")
	if failed := request(h, http.MethodGet, testOrigin+testPath, ""); failed.Code != http.StatusServiceUnavailable {
		t.Fatalf("unreadable settings = %d, want 503", failed.Code)
	}
}

func TestProtectedFormVerifiesBeforeStorage(t *testing.T) {
	h, store, _, google := protectedFixture(t, true)
	id := uuid.New()

	missing, result := jsonPost(h, protectedPayload(store, id, "").Encode())
	if missing.Code != http.StatusForbidden || result["recaptcha"] != true || !strings.Contains(result["problem"].(string), "reCAPTCHA") ||
		store.writes != 0 || google.calls.Load() != 0 {
		t.Fatalf("missing token: %d %v writes=%d calls=%d", missing.Code, result, store.writes, google.calls.Load())
	}
	rejected, result := jsonPost(h, protectedPayload(store, id, "bad-token").Encode())
	if rejected.Code != http.StatusForbidden || result["recaptcha"] != true || store.writes != 0 {
		t.Fatalf("rejected token: %d %v", rejected.Code, result)
	}
	accepted, result := jsonPost(h, protectedPayload(store, id, "good-1").Encode())
	if accepted.Code != 200 || result["receipt"] != id.String() || store.writes != 1 || len(store.last.fields) != 1 {
		t.Fatalf("accepted token: %d %v writes=%d", accepted.Code, result, store.writes)
	}
	for field := range store.last.fields {
		if field.String() == formservice.RecaptchaField {
			t.Fatal("the token reached storage")
		}
	}
	// A token is spent after one verification; an exact replay needs a new check and then
	// returns the stored receipt.
	replayed, result := jsonPost(h, protectedPayload(store, id, "good-1").Encode())
	if replayed.Code != http.StatusForbidden || store.writes != 1 {
		t.Fatalf("reused token: %d %v", replayed.Code, result)
	}
	retried, result := jsonPost(h, protectedPayload(store, id, "good-2").Encode())
	if retried.Code != 200 || result["receipt"] != id.String() {
		t.Fatalf("retry with a new token: %d %v", retried.Code, result)
	}

	google.hostname = "elsewhere.example"
	elsewhere, _ := jsonPost(h, protectedPayload(store, uuid.New(), "good-3").Encode())
	if elsewhere.Code != http.StatusForbidden {
		t.Fatalf("token solved on another host: %d", elsewhere.Code)
	}

	two := protectedPayload(store, uuid.New(), "good-4")
	two.Add(formservice.RecaptchaField, "good-5")
	if doubled, _ := jsonPost(h, two.Encode()); doubled.Code != http.StatusBadRequest {
		t.Fatalf("two tokens: %d", doubled.Code)
	}
}

func TestProtectedFormFailsClosed(t *testing.T) {
	h, store, _, google := protectedFixture(t, true)
	google.down = true
	down, result := jsonPost(h, protectedPayload(store, uuid.New(), "good-1").Encode())
	if down.Code != http.StatusServiceUnavailable || result["recaptcha"] != true || !strings.Contains(result["problem"].(string), "Nothing was sent") || store.writes != 0 {
		t.Fatalf("Google unavailable: %d %v writes=%d", down.Code, result, store.writes)
	}

	noSecret, store, _, _ := protectedFixture(t, false)
	refused, result := jsonPost(noSecret, protectedPayload(store, uuid.New(), "good-1").Encode())
	if refused.Code != http.StatusServiceUnavailable || store.writes != 0 {
		t.Fatalf("no secret configured: %d %v", refused.Code, result)
	}
	// The native page keeps the visitor's answers and asks for a new check.
	native := request(noSecret, http.MethodPost, testOrigin+testPath, protectedPayload(store, uuid.New(), "good-1").Encode(), testOrigin)
	if native.Code != http.StatusServiceUnavailable || !strings.Contains(native.Body.String(), `value="1999"`) || !strings.Contains(native.Body.String(), "data-recaptcha-start") {
		t.Fatalf("native refusal: %d", native.Code)
	}
}

func TestUnprotectedFormIgnoresAToken(t *testing.T) {
	h, store := fixture(t)
	id := uuid.New()
	response, result := jsonPost(h, protectedPayload(store, id, "good-1").Encode())
	if response.Code != 200 || result["receipt"] != id.String() || result["recaptcha"] != nil || len(store.last.fields) != 1 {
		t.Fatalf("unprotected submission with a token: %d %v", response.Code, result)
	}
}
