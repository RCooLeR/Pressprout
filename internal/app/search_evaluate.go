package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/semantic"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type searchObservation struct {
	Mode             string                    `json:"mode"`
	Paths            []string                  `json:"paths"`
	Score            semantic.SearchQueryScore `json:"score"`
	ElapsedUS        int64                     `json:"elapsed_us"`
	PartialLanguages bool                      `json:"partial_languages,omitempty"`
}

type evaluatedSearchCase struct {
	Number  int                `json:"case"`
	Locale  string             `json:"locale"`
	Scope   string             `json:"scope,omitempty"`
	Keyword searchObservation  `json:"keyword"`
	Ranked  *searchObservation `json:"ranked"`
}

type searchModeSummary struct {
	semantic.SearchScoreSummary
	P95Microseconds *int64 `json:"p95_us"`
}

type searchComparison struct {
	Keyword               searchModeSummary `json:"keyword"`
	PairedKeyword         searchModeSummary `json:"paired_keyword"`
	Hybrid                searchModeSummary `json:"hybrid"`
	Fallbacks             int               `json:"fallbacks"`
	PartialLanguages      int               `json:"partial_languages"`
	CompletePairedKeyword searchModeSummary `json:"complete_paired_keyword"`
	CompleteHybrid        searchModeSummary `json:"complete_hybrid"`
}

type searchEvaluationReport struct {
	SiteID           uuid.UUID                   `json:"site_id"`
	HostID           uuid.UUID                   `json:"host_id"`
	RuntimeEpoch     uuid.UUID                   `json:"runtime_epoch"`
	JudgmentsSHA256  string                      `json:"judgments_sha256"`
	StartedAt        time.Time                   `json:"started_at"`
	FinishedAt       time.Time                   `json:"finished_at"`
	Cutoff           int                         `json:"cutoff"`
	VectorConfigured bool                        `json:"vector_configured"`
	VectorEngine     string                      `json:"vector_engine,omitempty"`
	ModelDigest      string                      `json:"model_digest,omitempty"`
	ProfileID        string                      `json:"profile_id,omitempty"`
	Dimensions       int                         `json:"dimensions,omitempty"`
	MaxDistance      *float64                    `json:"max_distance,omitempty"`
	Cases            []evaluatedSearchCase       `json:"cases"`
	Summary          searchComparison            `json:"summary"`
	Locales          map[string]searchComparison `json:"locales"`
	Scopes           map[string]searchComparison `json:"scopes"`
}

func runSearchEvaluation(ctx context.Context, c *cli.Command, output io.Writer) error {
	if c.NArg() != 0 {
		return errors.New("search evaluate accepts named flags only")
	}
	file, err := os.Open(c.String("judgments-file"))
	if err != nil {
		return errors.New("could not open search judgment file")
	}
	defer file.Close()
	digest := sha256.New()
	judgments, err := semantic.ReadSearchJudgments(io.TeeReader(file, digest))
	if err != nil {
		return err
	}
	store, err := openCommandStore(ctx, c)
	if err != nil {
		return err
	}
	defer store.Close()
	if err := store.CheckSchema(ctx); err != nil {
		return err
	}
	epoch, err := store.RuntimeEpoch(ctx)
	if err != nil {
		return err
	}
	site, host, err := publicationIdentity(ctx, c, store)
	if err != nil {
		return err
	}
	search, index, err := configuredSearch(c, store, epoch)
	if err != nil {
		return err
	}
	if search == nil && c.Bool("require-complete-vectors") {
		return errors.New("complete vector evaluation requires a configured vector profile")
	}
	report := searchEvaluationReport{SiteID: site, HostID: host, Cutoff: semantic.SearchEvaluationLimit,
		RuntimeEpoch: epoch, JudgmentsSHA256: hex.EncodeToString(digest.Sum(nil)), StartedAt: time.Now().UTC(),
		VectorConfigured: index != nil, Locales: make(map[string]searchComparison), Scopes: make(map[string]searchComparison)}
	if index != nil {
		defer index.Close()
		distance := c.Float64("search-max-distance")
		report.VectorEngine, report.ModelDigest = c.String("search-vector-engine"), c.String("search-model-digest")
		report.ProfileID = search.ProfileInfo().ID
		report.Dimensions, report.MaxDistance = searchDimensions(c), &distance
	}
	locales := make(map[string][]evaluatedSearchCase)
	// Evaluate the same first page the public handler requests. Reducing its
	// limit to the scoring cutoff would also shrink the hybrid candidate pool.
	for i, judgment := range judgments {
		q := storage.ArchiveQuery{SiteID: site, HostID: host, Locale: judgment.Locale, Limit: httpserver.DefaultSearchPageSize + 1}
		start := time.Now()
		var items []storage.PublishedItem
		if judgment.Scope == "all" {
			q.Limit = httpserver.DefaultSearchPageSize
			var editions []storage.SearchEdition
			editions, err = store.SearchPublishedLanguages(ctx, q, judgment.Query)
			for _, edition := range editions {
				items = append(items, edition.PublishedItem)
			}
		} else {
			items, err = store.SearchPublished(ctx, q, judgment.Query)
		}
		if err != nil {
			return evaluationReadError(ctx, i+1, "keyword")
		}
		row := evaluatedSearchCase{Number: i + 1, Locale: judgment.Locale, Scope: judgment.Scope,
			Keyword: observeSearch("keyword", judgment, items, time.Since(start))}
		if search != nil {
			q.Limit = httpserver.DefaultSearchPageSize
			start = time.Now()
			var usedVector, partial bool
			if judgment.Scope == "all" {
				var editions []storage.SearchEdition
				editions, usedVector, partial, err = search.SearchLanguages(ctx, q, judgment.Query)
				items = nil
				for _, edition := range editions {
					items = append(items, edition.PublishedItem)
				}
			} else {
				items, usedVector, err = search.SearchHybrid(ctx, q, judgment.Query)
			}
			if err != nil {
				return evaluationReadError(ctx, i+1, "ranked")
			}
			mode := "keyword_fallback"
			if usedVector {
				mode = "hybrid"
			}
			obs := observeSearch(mode, judgment, items, time.Since(start))
			obs.PartialLanguages = partial
			row.Ranked = &obs
		}
		if c.Bool("require-complete-vectors") {
			if err := requireCompleteVectorCase(row); err != nil {
				return err
			}
		}
		report.Cases = append(report.Cases, row)
		locales[judgment.Locale] = append(locales[judgment.Locale], row)
	}
	// Emit a single complete document. A database failure halfway through the
	// input must not leave an apparently successful report for a shorter run.
	report.Summary = compareSearchCases(report.Cases)
	for locale, cases := range locales {
		report.Locales[locale] = compareSearchCases(cases)
	}
	report.Scopes = compareSearchScopes(report.Cases)
	currentEpoch, err := store.RuntimeEpoch(ctx)
	if err != nil {
		return errors.New("could not verify search evaluation runtime epoch")
	}
	if currentEpoch != epoch {
		return errors.New("runtime epoch changed during search evaluation; rerun against the restored installation")
	}
	report.FinishedAt = time.Now().UTC()
	return json.NewEncoder(output).Encode(report)
}

func requireCompleteVectorCase(row evaluatedSearchCase) error {
	if row.Ranked == nil || row.Ranked.Mode != "hybrid" || row.Ranked.PartialLanguages {
		return fmt.Errorf("complete vector coverage unavailable at search judgment %d", row.Number)
	}
	return nil
}

func compareSearchScopes(cases []evaluatedSearchCase) map[string]searchComparison {
	groups := make(map[string][]evaluatedSearchCase)
	for _, row := range cases {
		key := "same_language"
		if row.Scope == "all" {
			key = "all_languages"
		}
		groups[key] = append(groups[key], row)
	}
	result := make(map[string]searchComparison, len(groups))
	for key, rows := range groups {
		result[key] = compareSearchCases(rows)
	}
	return result
}

func evaluationReadError(ctx context.Context, number int, mode string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return fmt.Errorf("%s retrieval failed at search judgment %d", mode, number)
}

func observeSearch(mode string, judgment semantic.SearchJudgment, items []storage.PublishedItem, elapsed time.Duration) searchObservation {
	paths := make([]string, min(len(items), semantic.SearchEvaluationLimit))
	for i := range paths {
		paths[i] = items[i].Path
	}
	return searchObservation{Mode: mode, Paths: paths, Score: semantic.ScoreSearchResults(judgment.RelevantPaths, paths), ElapsedUS: elapsed.Microseconds()}
}

func compareSearchCases(cases []evaluatedSearchCase) searchComparison {
	var all, paired, hybrid []searchObservation
	var completePaired, completeHybrid []searchObservation
	var result searchComparison
	for _, row := range cases {
		all = append(all, row.Keyword)
		if row.Ranked == nil {
			continue
		}
		if row.Ranked.PartialLanguages {
			result.PartialLanguages++
		}
		if row.Ranked.Mode == "keyword_fallback" {
			result.Fallbacks++
			continue
		}
		// Both sides of the comparison must cover exactly the same judgments.
		// A partial outage in one language could otherwise skew the baseline.
		paired = append(paired, row.Keyword)
		hybrid = append(hybrid, *row.Ranked)
		if !row.Ranked.PartialLanguages {
			completePaired = append(completePaired, row.Keyword)
			completeHybrid = append(completeHybrid, *row.Ranked)
		}
	}
	result.Keyword = summarizeSearchMode(all)
	result.PairedKeyword = summarizeSearchMode(paired)
	result.Hybrid = summarizeSearchMode(hybrid)
	result.CompletePairedKeyword = summarizeSearchMode(completePaired)
	result.CompleteHybrid = summarizeSearchMode(completeHybrid)
	return result
}

func summarizeSearchMode(observations []searchObservation) searchModeSummary {
	scores := make([]semantic.SearchQueryScore, len(observations))
	timings := make([]int64, len(observations))
	for i, obs := range observations {
		scores[i], timings[i] = obs.Score, obs.ElapsedUS
	}
	summary := searchModeSummary{SearchScoreSummary: semantic.SummarizeSearchScores(scores)}
	if len(timings) > 0 {
		slices.Sort(timings)
		summary.P95Microseconds = &timings[(95*len(timings)+99)/100-1]
	}
	return summary
}
