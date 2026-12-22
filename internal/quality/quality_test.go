package quality

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"testing"
)

func TestEditorialChecks(t *testing.T) {
	const img = "019ab080-0000-7000-8000-000000000001"
	const rich = "019ab080-0000-7000-8000-000000000002"
	const decorative = "019ab080-0000-7000-8000-000000000003"
	const file = "019ab080-0000-7000-8000-000000000004"
	doc := func(hrefs ...string) json.RawMessage {
		var runs []any
		for _, href := range hrefs {
			runs = append(runs, map[string]any{"type": "text", "text": "Visit", "marks": []any{
				map[string]any{"type": "link", "attrs": map[string]string{"href": href}},
			}})
		}
		blocks := []any{
			map[string]any{"type": "core.image", "version": 1, "id": img, "attrs": map[string]any{"version_id": file, "alt": " ", "caption": ""}},
			map[string]any{"type": "core.image", "version": 1, "id": decorative, "attrs": map[string]any{"version_id": file, "alt": "", "caption": "", "decorative": true}},
			map[string]any{"type": "core.rich-text", "version": 1, "id": rich, "attrs": map[string]any{
				"document": map[string]any{"type": "doc", "content": []any{map[string]any{"type": "paragraph", "content": runs}}},
			}},
		}
		data, err := json.Marshal(map[string]any{"format": "pressprout.blocks", "version": 1, "blocks": blocks})
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	page, _ := url.Parse("https://public.example/uk/guide")
	const term = "/_pressprout/terms/uk/category/guides"
	body := doc("missing", "missing#section", "/live", term, "/_pressprout/forms/contact", "https://elsewhere.example/", "/download/private", "/search?q=private")
	seen := map[string]int{}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !IsLinkProbe(r.Context()) || r.Method != http.MethodHead || r.Host != page.Host || r.URL.Fragment != "" || r.Header.Get("Authorization") != "" {
			t.Fatal("expected an anonymous local quality check")
		}
		seen[r.URL.Path]++
		switch r.URL.Path {
		case "/uk/missing":
			w.WriteHeader(http.StatusGone)
		case "/live":
			w.Header().Set("Location", "/uk/current")
			w.WriteHeader(http.StatusTemporaryRedirect)
		case "/uk/current", term:
			w.WriteHeader(http.StatusOK)
		default:
			t.Fatal("attempted a private or unrelated route")
		}
	})
	report, err := Analyze(t.Context(), Document{Body: body}, page, HandlerChecker(handler, page))
	if err != nil || !slices.Equal(report.CompleteRules, []string{MissingAlt, BrokenLocalLink}) || report.UncheckedLinks != 0 ||
		len(report.Findings) != 2 || report.Findings[0] != (Finding{Rule: MissingAlt, Occurrence: img}) ||
		report.Findings[1].Rule != BrokenLocalLink || report.Findings[1].Path != "/uk/missing" {
		t.Fatalf("unexpected editorial report: %+v, %v", report, err)
	}
	if seen["/uk/missing"] != 1 || seen["/live"] != 1 || seen["/uk/current"] != 1 || seen[term] != 1 {
		t.Fatalf("expected one HEAD per distinct path: %v", seen)
	}
	partial, err := AnalyzeAll(t.Context(), Document{Body: doc("missing", "/offline")}, page, func(_ context.Context, u *url.URL) (int, error) {
		if u.Path == "/offline" {
			return 503, nil
		}
		return 200, nil
	})
	if err != nil || partial.UncheckedLinks != 1 || len(partial.UncheckedOccurrences) != 1 || partial.UncheckedOccurrences[report.Findings[1].Occurrence] || !slices.Equal(partial.ClearedLinks, []string{report.Findings[1].Occurrence}) {
		t.Fatalf("partial check lost a repaired occurrence: %+v, %v", partial, err)
	}
	origin, _ := url.Parse("https://public.example")
	unpublished, err := Analyze(t.Context(), Document{Body: doc("relative")}, origin, nil)
	if err != nil || unpublished.UncheckedLinks != 1 || unpublished.UncheckedOccurrences != nil || slices.Contains(unpublished.CompleteRules, BrokenLocalLink) {
		t.Fatal("a draft without a canonical path cleared old link findings")
	}
	transient, err := Analyze(t.Context(), Document{Body: doc("/a")}, page, func(context.Context, *url.URL) (int, error) { return 503, nil })
	if err != nil || transient.UncheckedLinks != 1 || slices.Contains(transient.CompleteRules, BrokenLocalLink) {
		t.Fatal("a transient server failure changed the definitive link findings")
	}
	// Definite results count, but an unread section keeps every rule open.
	unread, err := Analyze(t.Context(), Document{Body: doc("missing", "/live"), UncheckedSections: 1}, page, HandlerChecker(handler, page))
	if err != nil || unread.UncheckedSections != 1 || unread.UncheckedLinks != 0 || len(unread.CompleteRules) != 0 ||
		unread.UncheckedOccurrences != nil || len(unread.ClearedLinks) != 1 || !slices.Equal(unread.Findings, report.Findings) {
		t.Fatalf("an unread section completed the check: %+v, %v", unread, err)
	}
}
