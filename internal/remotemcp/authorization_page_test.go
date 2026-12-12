package remotemcp

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAuthorizationPagesAreStyledButRunNoScript(t *testing.T) {
	sum := sha256.Sum256([]byte(authorizationPageStyle))
	if !strings.Contains(authorizationPolicy, "style-src 'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'") ||
		!strings.HasPrefix(authorizationPolicy, "default-src 'none';") || strings.Contains(authorizationPolicy, "script-src") {
		t.Fatalf("policy does not allow exactly the page style: %s", authorizationPolicy)
	}
	page := authorizationPage(`Connect <client>`, `<p>body</p>`)
	if !strings.Contains(page, "<style>"+authorizationPageStyle+"</style>") || !strings.Contains(page, "<h1>Connect &lt;client&gt;</h1>") ||
		strings.Contains(page, "<script") {
		t.Fatalf("page: %s", page)
	}
	res := httptest.NewRecorder()
	refuseAgent(res, `Not <allowed> "here"`, "https://agent.example/client.json")
	body := res.Body.String()
	if res.Code != http.StatusForbidden || !strings.Contains(body, "<p>Not &lt;allowed&gt; &#34;here&#34;</p>") || !strings.Contains(body, "<style>") {
		t.Fatalf("refusal %d: %s", res.Code, body)
	}
}
