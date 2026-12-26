package preview

import (
	"bytes"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestInjectUnpublishedLinkNotice(t *testing.T) {
	body := bytes.NewBufferString(`<!doctype html><html><body><main>Hello</main></body></html>`)
	injectUnpublishedLinkNotice(body, []storage.PreviewUnpublishedLink{
		{ContentID: uuid.New(), Locale: "en", Title: `Draft <script>alert(1)</script>`},
		{ContentID: uuid.New(), Locale: "", Title: ""},
	})
	got := body.String()
	if !strings.Contains(got, `data-pressprout-preview-notice="unpublished-links"`) {
		t.Fatalf("missing notice marker: %s", got)
	}
	if !strings.Contains(got, "2 links lead to unpublished pages and were omitted:") {
		t.Fatalf("missing plural count: %s", got)
	}
	if strings.Contains(got, "<script>alert(1)</script>") {
		t.Fatalf("title was not HTML-escaped: %s", got)
	}
	if !strings.Contains(got, "Unpublished article") {
		t.Fatalf("missing fallback label for redacted title: %s", got)
	}
	if strings.Index(got, `data-pressprout-preview-notice`) > strings.Index(got, "<main>") {
		t.Fatalf("notice should appear right after <body>: %s", got)
	}
}

func TestPreviewScriptsCSP(t *testing.T) {
	origin, err := url.Parse("https://preview.example.test")
	if err != nil {
		t.Fatal(err)
	}
	csp := previewScriptsCSP(*origin)
	if !strings.Contains(csp, "script-src https://preview.example.test/theme-assets/;") {
		t.Fatalf("unexpected script-src in %q", csp)
	}
	if !strings.Contains(csp, "sandbox allow-same-origin allow-scripts") {
		t.Fatalf("unexpected sandbox in %q", csp)
	}
	if strings.Contains(csp, "unsafe-eval") || strings.Contains(csp, "allow-forms") || strings.Contains(csp, "allow-top-navigation") {
		t.Fatalf("over-permissive CSP: %q", csp)
	}
	if !strings.Contains(contentSecurityPolicy, "script-src 'none'") {
		t.Fatalf("default preview CSP must still block scripts: %q", contentSecurityPolicy)
	}
}
