package forms

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestPublicFormOriginConfiguration(t *testing.T) {
	for _, origins := range [][]string{{"*"}, {"null"}, {"https://reader.example/"}, {"https://reader.example/path"}, {"https://user@reader.example"}, {"http://reader.example"}, {"https://reader.example?"}, {"https://reader.example#"}, {strings.Repeat("x", 513)}, make([]string, 33)} {
		if ValidateOrigins(origins) == nil {
			t.Fatalf("accepted invalid form origins %q", origins)
		}
	}
	if ValidateOrigins([]string{"https://READER.example:443", "http://127.0.0.1:3000", "http://[::1]:3000"}) != nil {
		t.Fatal("valid exact origins rejected")
	}
}

func TestPublicFormExternalCommandBoundary(t *testing.T) {
	_, store := fixture(t)
	const reader = "https://reader.example"
	h, err := NewHandler(store.site, testOrigin, store, reader)
	if err != nil {
		t.Fatal(err)
	}
	payload := url.Values{"version": {"5"}, "submission_id": {uuid.NewString()}, store.definition.Fields[0].ID.String(): {"2026"}}.Encode()
	request := func(method, address string, headers http.Header) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, address, strings.NewReader(payload))
		r.Header = headers.Clone()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	base := http.Header{"Origin": {reader}, "Accept": {resultMediaType}, "Content-Type": {"application/x-www-form-urlencoded"}}
	for _, test := range []struct{ name, header, value string }{
		{"missing origin", "Origin", ""}, {"wrong origin", "Origin", "https://evil.example"},
		{"noncanonical origin", "Origin", "https://READER.example"}, {"opaque origin", "Origin", "null"},
		{"no vendor accept", "Accept", "text/html"}, {"cookie", "Cookie", "session=ignored"}, {"authorization", "Authorization", "Bearer ignored"},
	} {
		t.Run(test.name, func(t *testing.T) {
			headers := base.Clone()
			headers.Set(test.header, test.value)
			if w := request("POST", testOrigin+testPath, headers); w.Code != 403 || store.reads != 0 || store.writes != 0 || w.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Fatalf("rejected command reached store or enabled CORS: %d", w.Code)
			}
		})
	}
	for _, header := range []string{"Origin", "Accept"} {
		headers := base.Clone()
		headers.Add(header, headers.Get(header))
		if w := request("POST", testOrigin+testPath, headers); w.Code != 403 || store.reads != 0 {
			t.Fatal("duplicate policy header admitted")
		}
	}
	preflight := http.Header{"Origin": {reader}, "Access-Control-Request-Method": {"POST"}, "Access-Control-Request-Headers": {"content-type, accept"}}
	w := request("OPTIONS", testOrigin+testPath, preflight)
	if w.Code != 204 || w.Body.Len() != 0 || store.reads != 0 || store.writes != 0 || w.Header().Get("Access-Control-Allow-Origin") != reader || w.Header().Get("Access-Control-Allow-Methods") != "POST" || w.Header().Get("Access-Control-Allow-Credentials") != "" {
		t.Fatal("preflight changed state or expanded policy")
	}
	preflight.Set("Access-Control-Request-Headers", "Authorization")
	if w := request("OPTIONS", testOrigin+testPath, preflight); w.Code != 403 || w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("credential preflight admitted")
	}
	preflight.Set("Access-Control-Request-Headers", "Content-Type")
	preflight.Set("Access-Control-Request-Method", "GET")
	if w := request("OPTIONS", testOrigin+testPath, preflight); w.Code != 403 {
		t.Fatal("command CORS enabled reads")
	}
	if w := request("POST", testOrigin+testPath+"?", base); w.Code != 404 || store.reads != 0 {
		t.Fatal("query command reached store")
	}
	w = request("POST", testOrigin+testPath, base)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"receipt":`) || w.Header().Get("Access-Control-Allow-Origin") != reader || w.Header().Get("Access-Control-Allow-Credentials") != "" || store.writes != 1 {
		t.Fatal("allowed credential-free command failed")
	}
	w = request("GET", testOrigin+testPath, base)
	if w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("command policy granted hosted page browser reads")
	}
	// Native cookie-bearing form navigation retains the original default.
	native := base.Clone()
	native.Set("Origin", testOrigin)
	native.Set("Accept", "text/html")
	native.Set("Cookie", "session=ignored")
	if w := request("POST", testOrigin+testPath, native); w.Code != 200 || !strings.Contains(w.Body.String(), "<!doctype html>") {
		t.Fatal("native form response changed")
	}
}
