package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

func TestVerifyURLBaseline(t *testing.T) {
	origin, _ := url.Parse("https://public.example")
	const download = "/download/11111111-1111-4111-8111-111111111111"
	const grant = "test-only-placeholder"
	const preview = "/preview/private-fixture-reference"
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead || r.Host != origin.Host {
			t.Fatal("verification left the public site's HEAD handler")
		}
		if r.URL.Path != download && r.Header.Get("Authorization") != "" {
			t.Fatal("download credential propagated to another route")
		}
		switch r.URL.Path {
		case "/a":
			w.Header().Set("Location", "/en/article")
			w.WriteHeader(301)
		case "/en/article":
			w.Header().Set("Content-Language", "en")
		case "/outside":
			w.Header().Set("Location", "https://foreign.example/?secret=private")
			w.WriteHeader(302)
		case "/loop":
			w.Header().Set("Location", "/loop")
			w.WriteHeader(308)
		case "/to-download":
			w.Header().Set("Location", download)
			w.WriteHeader(307)
		case "/to-preview":
			w.Header().Set("Location", preview)
			w.WriteHeader(302)
		case download:
			if r.Header.Get("Authorization") == "Bearer "+grant {
				w.Header().Set("Location", "/en/article")
				w.WriteHeader(307)
			} else {
				w.WriteHeader(404)
			}
		default:
			w.WriteHeader(404)
		}
	})
	for _, tc := range []struct {
		entry urlExpectation
		want  []string
	}{
		{urlExpectation{ID: "moved", Path: "/a", Status: 301, RedirectTo: "/en/article", Locale: "en", FinalStatus: 200}, nil},
		{urlExpectation{ID: "gone", Path: "/gone", Status: 404}, nil},
		{urlExpectation{ID: "changed", Path: "/a", Status: 307, RedirectTo: "/uk/article", Locale: "uk", FinalStatus: 404}, []string{"redirect_to", "status", "final_status", "locale"}},
		{urlExpectation{ID: "external", Path: "/outside", Status: 302}, []string{"unsupported_redirect"}},
		{urlExpectation{ID: "loop", Path: "/loop", Status: 308}, []string{"redirect_loop_or_limit"}},
		{urlExpectation{ID: "grant", Path: download, WithGrant: true, Status: 307, FinalStatus: 200}, nil},
		{urlExpectation{ID: "hidden", Path: "/to-download", Status: 307, RedirectTo: download, FinalStatus: 404}, nil},
		{urlExpectation{ID: "private-preview", Path: "/to-preview", Status: 302, RedirectTo: preview, FinalStatus: 404}, nil},
	} {
		if err := validateURLBaseline([]urlExpectation{tc.entry}, true); err != nil {
			t.Fatal(err)
		}
		got := observeURL(t.Context(), handler, origin, tc.entry, grant)
		if !slices.Equal(got.Mismatches, tc.want) {
			t.Fatalf("%s: got %v, want %v", tc.entry.ID, got.Mismatches, tc.want)
		}
		data, _ := json.Marshal(got)
		for _, private := range []string{grant, "foreign.example", "secret=", download, preview} {
			if strings.Contains(string(data), private) {
				t.Fatal("private target or credential appeared in verification receipt")
			}
		}
	}
	base := urlExpectation{ID: "check", Path: "/a", Status: 200}
	for _, path := range []string{"https://foreign.example/a", "//foreign.example", "/%2e%2e/private", "/%5c%5cother", "/a?secret=value", "/a#fragment"} {
		entry := base
		entry.Path = path
		if err := validateURLBaseline([]urlExpectation{entry}, false); err == nil {
			t.Errorf("accepted unexpected baseline path %q", path)
		}
	}
	if validateURLBaseline([]urlExpectation{base, base}, false) == nil ||
		validateURLBaseline([]urlExpectation{{ID: "wrong", Path: "/a", WithGrant: true, Status: 200}}, true) == nil ||
		validateURLBaseline([]urlExpectation{{ID: "missing", Path: download, WithGrant: true, Status: 200}}, false) == nil {
		t.Fatal("accepted duplicate identity or invalid grant scope")
	}
}

func TestVerifyURLReportsPartialRecording(t *testing.T) {
	first, second := uuid.New(), uuid.New()
	entries := []urlExpectation{{ID: "first", ContentID: first}, {ID: "second", ContentID: second}}
	checks := []urlObservation{{ID: "first", Mismatches: []string{"status"}}, {ID: "second"}}
	var recording urlQualityRecording
	reconcile := func(_ context.Context, check storage.QualityCheck) (storage.QualityCheckResult, error) {
		if check.ContentID == second {
			return storage.QualityCheckResult{}, storage.ErrConflict
		}
		return storage.QualityCheckResult{}, nil
	}
	err := recording.record(t.Context(), reconcile, uuid.New(), uuid.New(), uuid.New(), "review", nil, entries, checks)
	var out bytes.Buffer
	if err = writeURLReport(&out, checks, 1, &recording, err); !errors.Is(err, storage.ErrConflict) {
		t.Fatalf("lost recording error: %v", err)
	}
	var report struct {
		Checks    []urlObservation
		Failed    int
		Recording urlQualityRecording
	}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil || len(report.Checks) != 2 || report.Failed != 1 ||
		report.Recording.CompletedBatches != 1 || report.Recording.StoppedAt != second {
		t.Fatalf("partial receipt: %s (%v)", out.String(), err)
	}
}
