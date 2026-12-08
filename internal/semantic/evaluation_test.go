package semantic

import (
	"bytes"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestReadSearchJudgments(t *testing.T) {
	const valid = `{"queries":[{"locale":"uk","query":"Кава","relevant_paths":["/uk/%D0%BA%D0%B0%D0%B2%D0%B0"]},
		{"locale":"en","query":"Coffee","relevant_paths":["/en/coffee"]},{"locale":"uk","query":"Немає","relevant_paths":[]}]}`
	judgments, err := ReadSearchJudgments(strings.NewReader(valid))
	if err != nil || len(judgments) != 3 {
		t.Fatalf("valid fixture returned %d judgments, %v", len(judgments), err)
	}
	if got := judgments[0]; got.Locale != "uk" || got.Query != "Кава" || len(got.RelevantPaths) != 1 || got.RelevantPaths[0] != "/uk/кава" {
		t.Fatalf("unexpected canonical judgment: %+v", got)
	}
	if judgments[2].RelevantPaths == nil || len(judgments[2].RelevantPaths) != 0 {
		t.Fatal("explicit no-answer judgment was lost")
	}

	for name, raw := range map[string]string{
		"invalid scope":    `{"queries":[{"locale":"en","scope":"latest","query":"secret fixture","relevant_paths":[]}]}`,
		"missing queries":  `{}`,
		"missing paths":    `{"queries":[{"locale":"uk","query":"secret fixture"}]}`,
		"null paths":       `{"queries":[{"locale":"uk","query":"secret fixture","relevant_paths":null}]}`,
		"duplicate key":    `{"queries":[{"locale":"uk","locale":"en","query":"secret fixture","relevant_paths":[]}]}`,
		"unexpected ID":    `{"queries":[{"locale":"uk","query":"secret fixture","relevant_paths":[],"content_id":"private"}]}`,
		"blank query":      `{"queries":[{"locale":"uk","query":"  ","relevant_paths":[]}]}`,
		"invalid query":    `{"queries":[{"locale":"uk","query":"<&","relevant_paths":[]}]}`,
		"noncanonical tag": `{"queries":[{"locale":"UK","query":"secret fixture","relevant_paths":[]}]}`,
		"query token":      `{"queries":[{"locale":"uk","query":"secret fixture","relevant_paths":["/uk/coffee?preview=secret"]}]}`,
		"trailing slash":   `{"queries":[{"locale":"uk","query":"secret fixture","relevant_paths":["/uk/coffee/"]}]}`,
		"unsafe path":      `{"queries":[{"locale":"uk","query":"secret fixture","relevant_paths":["/uk/%2e%2e/admin"]}]}`,
		"duplicate path":   `{"queries":[{"locale":"uk","query":"secret fixture","relevant_paths":["/uk/кава","/uk/%D0%BA%D0%B0%D0%B2%D0%B0"]}]}`,
		"duplicate query": `{"queries":[{"locale":"uk","query":"Секретна   кава","relevant_paths":[]},
			{"locale":"uk","query":" секретна КАВА ","relevant_paths":["/uk/coffee"]}]}`,
		"bad unicode":       `{"queries":[{"locale":"uk","query":"secret fixture \ud800","relevant_paths":[]}]}`,
		"trailing document": valid + `{}`,
	} {
		t.Run(name, func(t *testing.T) {
			judgments, err := ReadSearchJudgments(strings.NewReader(raw))
			if judgments != nil || !errors.Is(err, storage.ErrInvalid) || strings.Contains(err.Error(), "secret") {
				t.Fatalf("loader exposed fixture contents or returned partial data: %d, %v", len(judgments), err)
			}
		})
	}
}

func TestSearchJudgmentLimits(t *testing.T) {
	if _, err := ReadSearchJudgments(bytes.NewReader(bytes.Repeat([]byte(" "), MaxSearchJudgmentBytes+1))); !errors.Is(err, storage.ErrInvalid) {
		t.Fatalf("oversized fixture returned %v", err)
	}
	var file struct {
		Queries []SearchJudgment `json:"queries"`
	}
	for i := range maxSearchJudgments + 1 {
		file.Queries = append(file.Queries, SearchJudgment{Locale: "en", Query: fmt.Sprintf("Query %d", i), RelevantPaths: []string{}})
	}
	check := func(want int) {
		t.Helper()
		raw, err := json.Marshal(file)
		if err != nil {
			t.Fatal(err)
		}
		judgments, err := ReadSearchJudgments(bytes.NewReader(raw))
		if (want == 0 && (judgments != nil || !errors.Is(err, storage.ErrInvalid))) ||
			(want > 0 && (err != nil || len(judgments) != want)) {
			t.Fatalf("fixture with %d queries returned %d, %v", len(file.Queries), len(judgments), err)
		}
	}
	check(0)
	file.Queries = file.Queries[:maxSearchJudgments]
	check(maxSearchJudgments)
	file.Queries = file.Queries[:1]
	for i := range maxRelevantPaths {
		file.Queries[0].RelevantPaths = append(file.Queries[0].RelevantPaths, fmt.Sprintf("/en/result-%d", i))
	}
	check(1)
	file.Queries[0].RelevantPaths = append(file.Queries[0].RelevantPaths, "/en/excess")
	check(0)
}

func TestSearchJudgmentErrorLocations(t *testing.T) {
	const first = `{"locale":"uk","query":"Secret marker","relevant_paths":[]}`
	for _, test := range []struct {
		row  string
		want string
	}{
		{`{"locale":"uk","query":"Different secret"}`, "case 2 requires a relevant_paths array"},
		{`{"locale":"uk","query":"!","relevant_paths":[]}`, "case 2 has an invalid query"},
		{`{"locale":"uk","query":" secret   MARKER ","relevant_paths":[]}`, "case 2 duplicates case 1"},
		{`{"locale":"uk","query":"Different secret","relevant_paths":["/uk/secret","/uk/secret"]}`, "case 2 path 2 duplicates path 1"},
		{`{"locale":"uk","query":"Different secret","relevant_paths":["/uk/secret","/uk/../secret"]}`, "case 2 path 2 must be a canonical root-relative route"},
		{`{"locale":"uk","query":"Different secret","relevant_paths":[],"secret_field":true}`, "case 2 must be an object"},
		{`{"locale":"uk","locale":"en","query":"Different secret","relevant_paths":[]}`, "case 2 must be an object"},
	} {
		raw := `{"queries":[` + first + "," + test.row + `]}`
		judgments, err := ReadSearchJudgments(strings.NewReader(raw))
		if judgments != nil || !errors.Is(err, storage.ErrInvalid) || !strings.Contains(err.Error(), test.want) ||
			strings.Contains(strings.ToLower(err.Error()), "secret") {
			t.Fatalf("want redacted %q, got %d judgments and %v", test.want, len(judgments), err)
		}
	}
	_, err := ReadSearchJudgments(strings.NewReader(`{"secret_field":[]}`))
	if !errors.Is(err, storage.ErrInvalid) || !strings.Contains(err.Error(), "queries array with 1 to 250 cases") ||
		strings.Contains(err.Error(), "secret") {
		t.Fatalf("root guidance disclosed fixture content or omitted bounds: %v", err)
	}
}

func TestScoreSearchResults(t *testing.T) {
	hit := ScoreSearchResults([]string{"/a", "/a", "/b"}, []string{"/z", "/a", "/a", "/z", "/x", "/b"})
	if hit != (SearchQueryScore{Returned: 5, Matched: 1, FirstRelevantRank: 2, Relevant: 2}) {
		t.Fatalf("top-five duplicate handling returned %+v", hit)
	}
	miss := ScoreSearchResults([]string{"/b"}, []string{"/a"})
	apples := ScoreSearchResults(nil, []string{"/irrelevant"})
	none := ScoreSearchResults(nil, nil)
	summary := SummarizeSearchScores([]SearchQueryScore{hit, miss, apples, none})
	if summary.Queries != 4 || summary.Answerable != 2 || summary.NoAnswerCorrect != 1 || summary.NoAnswerTotal != 2 ||
		summary.HitAt5 == nil || *summary.HitAt5 != .5 || summary.MRRAt5 == nil || *summary.MRRAt5 != .25 ||
		summary.RecallAt5 == nil || *summary.RecallAt5 != .25 || summary.ReturnedPrecisionAt5 == nil || *summary.ReturnedPrecisionAt5 != 1.0/6 {
		t.Fatalf("incorrect normalized metrics: %+v", summary)
	}
	summary = SummarizeSearchScores([]SearchQueryScore{none, apples})
	if summary.HitAt5 != nil || summary.MRRAt5 != nil || summary.RecallAt5 != nil ||
		summary.ReturnedPrecisionAt5 != nil || summary.NoAnswerCorrect != 1 {
		t.Fatalf("no-answer judgments allocated a ranking ratio: %+v", summary)
	}
	emptyAnswerable := SummarizeSearchScores([]SearchQueryScore{ScoreSearchResults([]string{"/a"}, nil)})
	if emptyAnswerable.HitAt5 == nil || *emptyAnswerable.HitAt5 != 0 || emptyAnswerable.ReturnedPrecisionAt5 != nil {
		t.Fatalf("ranking and precision used the wrong denominators: %+v", emptyAnswerable)
	}
	clean := SummarizeSearchScores([]SearchQueryScore{ScoreSearchResults([]string{"/a"}, []string{"/a"})})
	noisy := SummarizeSearchScores([]SearchQueryScore{ScoreSearchResults([]string{"/a"}, []string{"/a", "/a", "/b", "/c", "/d"})})
	if clean.ReturnedPrecisionAt5 == nil || *clean.ReturnedPrecisionAt5 != 1 ||
		noisy.ReturnedPrecisionAt5 == nil || *noisy.ReturnedPrecisionAt5 != .2 || *clean.HitAt5 != *noisy.HitAt5 ||
		*clean.MRRAt5 != *noisy.MRRAt5 || *clean.RecallAt5 != *noisy.RecallAt5 {
		t.Fatalf("extra displays did not lower precision independently: clean=%+v noisy=%+v", clean, noisy)
	}
}
