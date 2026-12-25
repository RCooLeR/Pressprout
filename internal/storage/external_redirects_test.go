package storage

import (
	"errors"
	"testing"

	"github.com/google/uuid"
)

func TestExternalRedirectValidation(t *testing.T) {
	for _, tc := range []struct {
		raw      string
		want     string
		isPrefix bool
	}{
		{"/legacy-page", "/legacy-page", false},
		{"/en/docs/*", "/en/docs/*", true},
		{"/Old/Path", "/Old/Path", false},
	} {
		got, prefix, err := NormalizeExternalRedirectSource(tc.raw)
		if err != nil || got != tc.want || prefix != tc.isPrefix {
			t.Fatalf("NormalizeExternalRedirectSource(%q) = (%q, %v, %v), want (%q, %v, nil)", tc.raw, got, prefix, err, tc.want, tc.isPrefix)
		}
	}
	for _, bad := range []string{"", "/", "/*", "/admin/foo", "/foo*bar", "/foo/*/bar", "/foo?x=1", "/foo#bar"} {
		if _, _, err := NormalizeExternalRedirectSource(bad); err == nil {
			t.Fatalf("accepted invalid source %q", bad)
		}
	}

	for _, tc := range []struct {
		raw      string
		isPrefix bool
		want     string
	}{
		{"https://docs.example.com/guide", false, "https://docs.example.com/guide"},
		{"https://docs.example.com/guide#install", false, "https://docs.example.com/guide#install"},
		{"https://docs.example.com/v2/*#top", true, "https://docs.example.com/v2/*#top"},
		{"/en/guide#section-2", false, "/en/guide#section-2"},
		{"/en/docs/*", true, "/en/docs/*"},
		{"/", false, "/"},
	} {
		got, err := NormalizeExternalRedirectTarget(tc.raw, tc.isPrefix)
		if err != nil || got != tc.want {
			t.Fatalf("NormalizeExternalRedirectTarget(%q, %v) = (%q, %v), want (%q, nil)", tc.raw, tc.isPrefix, got, err, tc.want)
		}
	}
	for _, tc := range []struct {
		raw      string
		isPrefix bool
	}{
		{"", false},
		{"http://insecure.example.com/a", false},
		{"javascript:alert(1)", false},
		{"//protocol-relative.example/a", false},
		{"https://user:pass@example.com/a", false},
		{"https://example.com/v2/*", false}, // /* target requires prefix source
		{"/en/new/*", false},
		{"https://example.com/a b", false},
	} {
		if _, err := NormalizeExternalRedirectTarget(tc.raw, tc.isPrefix); err == nil {
			t.Fatalf("accepted invalid target %q (isPrefix=%v)", tc.raw, tc.isPrefix)
		}
	}
}

func testExternalRedirectsContract(t *testing.T, store *Store, site, host uuid.UUID) {
	ctx := t.Context()
	actor := uuid.New()

	// Exact external https:// redirect with fragment.
	r1, err := store.SetExternalRedirect(ctx, site, host, actor, 0, ExternalRedirect{
		Source: "/legacy-ext", Target: "https://partner.example.com/handbook#chapter-2", Status: 301,
	})
	if err != nil || r1.Version != 1 || r1.IsPrefix {
		t.Fatalf("create exact external redirect failed: %+v err=%v", r1, err)
	}

	// Prefix redirect forwarding rest of path to external https:// site with fragment.
	r2, err := store.SetExternalRedirect(ctx, site, host, actor, 0, ExternalRedirect{
		Source: "/legacy-docs/*", Target: "https://docs.example.com/v2/*#content", Status: 308,
	})
	if err != nil || r2.Version != 1 || !r2.IsPrefix {
		t.Fatalf("create prefix external redirect failed: %+v err=%v", r2, err)
	}

	// More specific prefix wins over broader prefix.
	r3, err := store.SetExternalRedirect(ctx, site, host, actor, 0, ExternalRedirect{
		Source: "/legacy-docs/api/*", Target: "/en/reference#api", Status: 302,
	})
	if err != nil || r3.Version != 1 {
		t.Fatalf("create narrow prefix redirect failed: %+v err=%v", r3, err)
	}

	// Resolution checks.
	for _, tc := range []struct {
		path   string
		target string
		status int
	}{
		{"/legacy-ext", "https://partner.example.com/handbook#chapter-2", 301},
		{"/legacy-docs/getting-started/install", "https://docs.example.com/v2/getting-started/install#content", 308},
		{"/legacy-docs/api/v1/users", "/en/reference#api", 302},
	} {
		gotTarget, gotStatus, err := store.ResolveExternalRedirect(ctx, site, host, tc.path)
		if err != nil || gotTarget != tc.target || gotStatus != tc.status {
			t.Fatalf("ResolveExternalRedirect(%q) = (%q, %d, %v), want (%q, %d, nil)", tc.path, gotTarget, gotStatus, err, tc.target, tc.status)
		}
	}

	// Update + CAS conflict + remove + audit history.
	if _, err := store.SetExternalRedirect(ctx, site, host, actor, 99, ExternalRedirect{
		Source: "/legacy-ext", Target: "https://partner.example.com/v3", Status: 308,
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict on stale version, got %v", err)
	}
	r1v2, err := store.SetExternalRedirect(ctx, site, host, actor, r1.Version, ExternalRedirect{
		Source: "/legacy-ext", Target: "https://partner.example.com/v3", Status: 308,
	})
	if err != nil || r1v2.Version != 2 {
		t.Fatalf("update failed: %+v err=%v", r1v2, err)
	}
	if err := store.RemoveExternalRedirect(ctx, site, host, actor, "/legacy-ext", r1v2.Version); err != nil {
		t.Fatalf("remove failed: %v", err)
	}
	if _, _, err := store.ResolveExternalRedirect(ctx, site, host, "/legacy-ext"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removed rule still resolved: %v", err)
	}

	history, err := store.ListExternalRedirectHistory(ctx, site, host, "/legacy-ext", 10)
	if err != nil || len(history) != 3 || history[0].Action != "remove" || history[0].Version != 3 || history[1].Version != 2 || history[2].Version != 1 {
		t.Fatalf("unexpected audit history: %+v err=%v", history, err)
	}

	// Listing returns only the two remaining active rules in sorted source order.
	active, err := store.ListExternalRedirects(ctx, site, host, "", 10)
	if err != nil || len(active) != 2 || active[0].Source != "/legacy-docs/*" || active[1].Source != "/legacy-docs/api/*" {
		t.Fatalf("unexpected active list: %+v err=%v", active, err)
	}
}
