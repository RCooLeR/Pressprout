package app

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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
