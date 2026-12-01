package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/semantic"
	"pressprout/internal/storage"
)

func TestSearchEvaluationPairsOnlyQueriesWithLiveVectors(t *testing.T) {
	judgment := semantic.SearchJudgment{Locale: "uk", Query: "кава", RelevantPaths: []string{"/uk/кава"}}
	items := []storage.PublishedItem{
		{Path: "/uk/a"}, {Path: "/uk/b"}, {Path: "/uk/c"}, {Path: "/uk/d"}, {Path: "/uk/e"}, {Path: "/uk/кава"},
	}
	keyword := observeSearch("keyword", judgment, items, 10*time.Microsecond)
	if !slices.Equal(keyword.Paths, []string{"/uk/a", "/uk/b", "/uk/c", "/uk/d", "/uk/e"}) || keyword.Score.FirstRelevantRank != 0 {
		t.Fatal("unseen page results should not affect the score")
	}
	ranked := observeSearch("hybrid", judgment, items[5:], 20*time.Microsecond)
	fallback := ranked
	fallback.Mode = "keyword_fallback"
	// The fallback had a successful word hit. Including it only in the keyword
	// side of the comparison would reward a mode for a different set of cases.
	hit := observeSearch("keyword", judgment, items[5:], 400*time.Microsecond)
	summary := compareSearchCases([]evaluatedSearchCase{
		{Locale: "uk", Keyword: keyword, Ranked: &ranked}, {Locale: "en", Keyword: hit, Ranked: &fallback},
	})
	if summary.Keyword.Queries != 2 || *summary.Keyword.HitAt5 != 0.5 || *summary.Keyword.P95Microseconds != 400 ||
		summary.PairedKeyword.Queries != 1 || *summary.PairedKeyword.HitAt5 != 0 || *summary.PairedKeyword.P95Microseconds != 10 ||
		summary.Hybrid.Queries != 1 || *summary.Hybrid.HitAt5 != 1 || *summary.Hybrid.P95Microseconds != 20 || summary.Fallbacks != 1 {
		t.Fatalf("unexpected paired comparison: %+v", summary)
	}
	disabled := compareSearchCases([]evaluatedSearchCase{{Keyword: keyword}})
	if disabled.Hybrid.Queries != 0 || disabled.Hybrid.P95Microseconds != nil || disabled.Fallbacks != 0 {
		t.Fatal("an unconfigured vector service should have no samples")
	}
}

func TestSearchLanguagesEvaluationContract(t *testing.T) {
	engine, dsn := ManagedTestDatabase(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer store.Close()
	site, host, kind, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "evaluation", Key: "article", Label: "Article"}))
	settings, err := store.ReadingSettings(ctx, site, host)
	must(err)
	settings.Locales = []storage.HomepageLocale{{Locale: "en"}, {Locale: "uk"}}
	_, err = store.SetReadingSettings(ctx, site, host, 0, settings)
	must(err)
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "uk", Title: "кава", Slug: "coffee", Body: []byte(`[]`)})
	must(err)
	_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version}, HostID: host, Revision: draft.Revision, Path: "/uk/coffee", Visibility: "public"})
	must(err)
	write := func(name, value string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), name)
		must(os.WriteFile(path, []byte(value), 0600))
		return path
	}
	mainFile := write("primary.dsn", dsn)
	vectorFile := write("vector.dsn", "postgres://fixture@127.0.0.1:1/unavailable?connect_timeout=1")
	judgments := write("judgments.json", `{"queries":[{"locale":"en","query":"кава","relevant_paths":[]},{"locale":"en","scope":"all","query":"кава","relevant_paths":["/uk/coffee"]}]}`)
	for _, profile := range []struct {
		model      string
		dimensions int
	}{{"embeddinggemma:300m", 768}, {"qwen3-embedding:0.6b", 1024}} {
		var output bytes.Buffer
		must(Run(ctx, []string{"pressprout", "--engine", string(engine), "--dsn-file", mainFile, "search", "evaluate", "--site-id", site.String(), "--host-id", host.String(), "--judgments-file", judgments, "--search-vector-dsn-file", vectorFile, "--search-model", profile.model, "--search-model-digest", strings.Repeat("a", 64)}, &output))
		var report searchEvaluationReport
		must(json.Unmarshal(output.Bytes(), &report))
		if report.Dimensions != profile.dimensions || !report.VectorConfigured || len(report.Cases) != 2 || report.Cases[0].Keyword.Score.FirstRelevantRank != 0 || report.Cases[1].Scope != "all" || report.Cases[1].Keyword.Score.FirstRelevantRank != 1 || report.Cases[1].Ranked.Mode != "keyword_fallback" || !slices.Equal(report.Cases[1].Ranked.Paths, []string{"/uk/coffee"}) {
			t.Fatalf("wrong profile dimensions, language scope or fallback report: %+v", report)
		}
	}
}

func TestSearchEvaluateRejectsInvalidInputBeforeRetrieval(t *testing.T) {
	file := filepath.Join(t.TempDir(), "judgments.json")
	if err := os.WriteFile(file, []byte(`{"queries":[{"locale":"en","query":"sensitive search","relevant_paths":[]},{"locale":"uk","query":"invalid"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	err := Run(t.Context(), []string{"pressprout", "search", "evaluate", "--judgments-file", file}, &output)
	if !errors.Is(err, storage.ErrInvalid) || strings.Contains(err.Error(), "sensitive search") || output.Len() != 0 {
		t.Fatal("invalid input should stop the CLI before database access or report output")
	}
}
