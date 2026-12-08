package semantic

import (
	"bytes"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

const (
	MaxSearchJudgmentBytes = 1 << 20
	maxSearchJudgments     = 250
	maxRelevantPaths       = 32
	SearchEvaluationLimit  = 5
)

// SearchJudgment is one owner-supplied query and its set of relevant public
// paths. An explicitly empty set marks a query with no expected answer.
type SearchJudgment struct {
	Locale        string   `json:"locale"`
	Query         string   `json:"query"`
	RelevantPaths []string `json:"relevant_paths"`
	Scope         string   `json:"scope,omitempty"`
}

var errInvalidSearchJudgments = fmt.Errorf("%w: search judgments must be a JSON object containing only a queries array with 1 to %d cases",
	storage.ErrInvalid, maxSearchJudgments)

// ReadSearchJudgments validates a complete bounded input before making any
// query available. Errors never include query text or reference paths.
func ReadSearchJudgments(reader io.Reader) ([]SearchJudgment, error) {
	raw, err := io.ReadAll(io.LimitReader(reader, MaxSearchJudgmentBytes+1))
	if err != nil {
		return nil, errors.New("read search judgment file failed")
	}
	if len(raw) > MaxSearchJudgmentBytes {
		return nil, fmt.Errorf("%w: search judgment file exceeds %d bytes", storage.ErrInvalid, MaxSearchJudgmentBytes)
	}
	decoder := jsontext.NewDecoder(bytes.NewReader(raw))
	if !searchJudgmentToken(decoder, '{') {
		return nil, errInvalidSearchJudgments
	}
	name, err := decoder.ReadToken()
	if err != nil || name.Kind() != '"' || name.String() != "queries" || !searchJudgmentToken(decoder, '[') {
		return nil, errInvalidSearchJudgments
	}
	var judgments []SearchJudgment
	type queryKey struct{ locale, text, scope string }
	seen := make(map[queryKey]int)
	fold := cases.Fold()
	for decoder.PeekKind() != ']' {
		caseNumber := len(judgments) + 1
		if caseNumber > maxSearchJudgments {
			return nil, errInvalidSearchJudgments
		}
		var judgment SearchJudgment
		value, err := decoder.ReadValue()
		if err != nil || value.Kind() != '{' ||
			json.Unmarshal(value, &judgment, json.RejectUnknownMembers(true)) != nil {
			return nil, fmt.Errorf("%w: case %d must be an object with locale, query, and relevant_paths of the expected types",
				storage.ErrInvalid, caseNumber)
		}
		locale, err := storage.CanonicalLocale(judgment.Locale)
		if err != nil || locale != judgment.Locale {
			return nil, fmt.Errorf("%w: case %d requires a canonical locale", storage.ErrInvalid, caseNumber)
		}
		if judgment.Scope != "" && judgment.Scope != "all" {
			return nil, fmt.Errorf("%w: case %d requires scope all or no scope", storage.ErrInvalid, caseNumber)
		}
		if strings.TrimSpace(judgment.Query) == "" || storage.ValidateSearchQuery(judgment.Query) != nil {
			return nil, fmt.Errorf("%w: case %d has an invalid query", storage.ErrInvalid, caseNumber)
		}
		if judgment.RelevantPaths == nil {
			return nil, fmt.Errorf("%w: case %d requires a relevant_paths array (use [] for no answer)", storage.ErrInvalid, caseNumber)
		}
		if len(judgment.RelevantPaths) > maxRelevantPaths {
			return nil, fmt.Errorf("%w: case %d has more than %d relevant paths", storage.ErrInvalid, caseNumber, maxRelevantPaths)
		}
		key := queryKey{locale: locale, text: norm.NFC.String(fold.String(strings.Join(strings.Fields(judgment.Query), " "))), scope: judgment.Scope}
		if prior := seen[key]; prior > 0 {
			return nil, fmt.Errorf("%w: case %d duplicates case %d", storage.ErrInvalid, caseNumber, prior)
		}
		seen[key] = caseNumber
		paths := make(map[string]int, len(judgment.RelevantPaths))
		for j, rawPath := range judgment.RelevantPaths {
			// Judgments name no host, so any canonical path is a route of the case's language.
			path, err := storage.NormalizeWordPressRoute(storage.LanguageLayout{Default: locale}, locale, rawPath)
			escaped := (&url.URL{Path: path}).EscapedPath()
			if err != nil || (rawPath != path && rawPath != escaped) {
				return nil, fmt.Errorf("%w: case %d path %d must be a canonical root-relative route",
					storage.ErrInvalid, caseNumber, j+1)
			}
			if prior := paths[path]; prior > 0 {
				return nil, fmt.Errorf("%w: case %d path %d duplicates path %d", storage.ErrInvalid, caseNumber, j+1, prior)
			}
			paths[path] = j + 1
			judgment.RelevantPaths[j] = path
		}
		judgments = append(judgments, judgment)
	}
	if len(judgments) == 0 || !searchJudgmentToken(decoder, ']') || !searchJudgmentToken(decoder, '}') {
		return nil, errInvalidSearchJudgments
	}
	if _, err := decoder.ReadToken(); !errors.Is(err, io.EOF) {
		return nil, errInvalidSearchJudgments
	}
	return judgments, nil
}

func searchJudgmentToken(decoder *jsontext.Decoder, kind jsontext.Kind) bool {
	token, err := decoder.ReadToken()
	return err == nil && token.Kind() == kind
}

type SearchQueryScore struct {
	Returned          int `json:"returned"`
	Matched           int `json:"matched"`
	FirstRelevantRank int `json:"first_relevant_rank"`
	Relevant          int `json:"relevant"`
}

// ScoreSearchResults compares the first five result positions with distinct
// relevant paths. Repeated results consume positions but earn credit once.
// A first relevant rank of zero means the page missed every relevant path.
func ScoreSearchResults(relevant, returned []string) SearchQueryScore {
	wanted := make(map[string]bool, len(relevant))
	for _, path := range relevant {
		wanted[path] = true
	}
	score := SearchQueryScore{Returned: min(len(returned), SearchEvaluationLimit), Relevant: len(wanted)}
	for i, path := range returned[:score.Returned] {
		if wanted[path] {
			delete(wanted, path)
			score.Matched++
			if score.FirstRelevantRank == 0 {
				score.FirstRelevantRank = i + 1
			}
		}
	}
	return score
}

type SearchScoreSummary struct {
	Queries              int      `json:"queries"`
	Answerable           int      `json:"answerable"`
	NoAnswerCorrect      int      `json:"no_answer_correct"`
	NoAnswerTotal        int      `json:"no_answer_total"`
	HitAt5               *float64 `json:"hit_at_5"`
	MRRAt5               *float64 `json:"mrr_at_5"`
	RecallAt5            *float64 `json:"recall_at_5"`
	ReturnedPrecisionAt5 *float64 `json:"returned_precision_at_5"`
}

// SummarizeSearchScores averages over answerable queries and counts misses
// as zero. Returned precision counts all displayed positions across
// answerable queries and is null when no such positions were displayed.
func SummarizeSearchScores(scores []SearchQueryScore) SearchScoreSummary {
	summary := SearchScoreSummary{Queries: len(scores)}
	var hit, reciprocalRank, recall float64
	var displayed, matched int
	for _, score := range scores {
		if score.Relevant == 0 {
			summary.NoAnswerTotal++
			if score.Returned == 0 {
				summary.NoAnswerCorrect++
			}
			continue
		}
		summary.Answerable++
		displayed += score.Returned
		matched += score.Matched
		if score.FirstRelevantRank > 0 {
			hit++
			reciprocalRank += 1 / float64(score.FirstRelevantRank)
		}
		recall += float64(score.Matched) / float64(score.Relevant)
	}
	if summary.Answerable != 0 {
		denominator := float64(summary.Answerable)
		hit, reciprocalRank, recall = hit/denominator, reciprocalRank/denominator, recall/denominator
		summary.HitAt5, summary.MRRAt5, summary.RecallAt5 = &hit, &reciprocalRank, &recall
	}
	if displayed > 0 {
		precision := float64(matched) / float64(displayed)
		summary.ReturnedPrecisionAt5 = &precision
	}
	return summary
}
