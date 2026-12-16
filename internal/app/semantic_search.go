package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/aiorigin"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/semantic"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func searchFlags() []cli.Flag {
	return []cli.Flag{
		&cli.StringFlag{Name: "search-vector-engine", Value: string(storage.PostgreSQL), Usage: "Vector database engine: postgres (pgvector) or mariadb (native vectors)", Sources: cli.EnvVars("PRESSPROUT_SEARCH_VECTOR_ENGINE")},
		&cli.StringFlag{Name: "search-vector-dsn-file", Usage: "File containing the DSN for the separate vector database", Sources: cli.EnvVars("PRESSPROUT_SEARCH_VECTOR_DSN_FILE")},
		&cli.StringFlag{Name: "search-model", Value: "qwen3-embedding:0.6b", Usage: "Installed Qwen3 embedding size tag or embeddinggemma:300m", Sources: cli.EnvVars("PRESSPROUT_SEARCH_MODEL")},
		&cli.StringFlag{Name: "search-model-digest", Usage: "Pinned SHA-256 digest reported by local Ollama", Sources: cli.EnvVars("PRESSPROUT_SEARCH_MODEL_DIGEST")},
		&cli.IntFlag{Name: "search-dimensions", Value: 1024, Usage: "Embedding dimensions (default: Qwen3 1024, EmbeddingGemma 768)", Sources: cli.EnvVars("PRESSPROUT_SEARCH_DIMENSIONS")},
		&cli.StringFlag{Name: "search-ollama-origin", Value: "http://127.0.0.1:11434", Usage: "Origin of the Ollama embedding encoder: plain HTTP on loopback, a private network or a single-label container name such as ollama, else HTTPS", Sources: cli.EnvVars("PRESSPROUT_SEARCH_OLLAMA_ORIGIN")},
		&cli.StringFlag{Name: "search-ollama-key-file", Usage: "Private file with a bearer key for search-ollama-origin, such as an Llm gateway llmk_ key", Sources: cli.EnvVars("PRESSPROUT_SEARCH_OLLAMA_KEY_FILE")},
		&cli.DurationFlag{Name: "search-timeout", Value: 2 * time.Second, Usage: "Maximum time spent on semantic retrieval per public request", Sources: cli.EnvVars("PRESSPROUT_SEARCH_TIMEOUT")},
		&cli.Float64Flag{Name: "search-max-distance", Value: 0.64, Usage: "Largest cosine distance for semantic matches, from 0 to 2", Sources: cli.EnvVars("PRESSPROUT_SEARCH_MAX_DISTANCE")},
	}
}

func searchDimensions(c *cli.Command) int {
	if c.IsSet("search-dimensions") {
		return c.Int("search-dimensions")
	}
	return semantic.DefaultDimensions(c.String("search-model"))
}

func configuredSearch(c *cli.Command, store *storage.Store, epoch uuid.UUID) (*semantic.Search, semantic.VectorIndex, error) {
	path := c.String("search-vector-dsn-file")
	if path == "" {
		for _, name := range []string{"search-vector-engine", "search-vector-dsn-file", "search-model", "search-model-digest", "search-dimensions", "search-ollama-origin", "search-ollama-key-file", "search-timeout", "search-max-distance"} {
			if c.IsSet(name) {
				return nil, nil, errors.New("semantic search requires a search-vector-dsn-file and search-model-digest")
			}
		}
		return nil, nil, nil
	}
	dimensions := searchDimensions(c)
	encoder, err := semantic.NewEncoder(c.String("search-ollama-origin"), c.String("search-model"), c.String("search-model-digest"), dimensions)
	if err != nil {
		return nil, nil, err
	}
	key, err := aiorigin.ReadKey(c.String("search-ollama-key-file"))
	if err != nil {
		return nil, nil, err
	}
	encoder.Authorize(key)
	dsn, err := readBoundedTextFile(path, 16<<10)
	if err != nil {
		return nil, nil, errors.New("could not read secondary vector database credential file")
	}
	dsn = strings.TrimRight(dsn, "\r\n")
	var index semantic.VectorIndex
	switch storage.Engine(c.String("search-vector-engine")) {
	case storage.PostgreSQL:
		index, err = semantic.OpenIndex(dsn)
	case storage.MariaDB:
		index, err = semantic.OpenMariaDBIndex(dsn, dimensions)
	default:
		return nil, nil, errors.New("search-vector-engine must be postgres or mariadb")
	}
	if err != nil {
		return nil, nil, err
	}
	search, err := semantic.NewSearch(store, index, encoder, epoch, c.Duration("search-timeout"), c.Float64("search-max-distance"))
	if err != nil {
		index.Close()
		return nil, nil, errors.New("invalid semantic search timeout or maximum distance")
	}
	return search, index, nil
}

func workerSearchIndexFlag() cli.Flag {
	return &cli.DurationFlag{
		Name:    "search-index-interval",
		Value:   5 * time.Minute,
		Usage:   "Interval between automatic semantic search index refreshes across all host locales (0 disables; minimum one minute)",
		Sources: cli.EnvVars("PRESSPROUT_SEARCH_INDEX_INTERVAL"),
	}
}

func hostIndexLocales(layout storage.LanguageLayout) []string {
	if len(layout.Locales) > 0 {
		return layout.Locales
	}
	if layout.Default != "" {
		return []string{layout.Default}
	}
	return nil
}

func searchCommand(output io.Writer) *cli.Command {
	index := &cli.Command{Name: "index", Usage: "Rebuild or refresh published passage indexes (one locale, or all host locales when --locale is omitted)",
		Flags: append(searchFlags(),
			installedSiteFlag(), publicationHostFlag(),
			&cli.StringFlag{Name: "locale", Usage: "Canonical publication language tag (defaults to all configured host locales)"},
			&cli.DurationFlag{Name: "every", Usage: "Repeat a completed or failed pass after this interval (minimum one minute)"}),
		Action: func(ctx context.Context, c *cli.Command) error { return runSearchIndex(ctx, c, output) },
	}
	evaluate := &cli.Command{Name: "evaluate", Usage: "Compare the public reader's first five matches with editorial judgments",
		Flags: append(searchFlags(), installedSiteFlag(), publicationHostFlag(),
			&cli.BoolFlag{Name: "require-complete-vectors", Usage: "Fail without a report if any query uses keyword fallback or incomplete language indexes"},
			&cli.StringFlag{Name: "judgments-file", Required: true, Usage: "JSON file of queries, locales and relevant public article paths"}),
		Action: func(ctx context.Context, c *cli.Command) error { return runSearchEvaluation(ctx, c, output) },
	}
	return &cli.Command{Name: "search", Usage: "Index and evaluate public reader search", Commands: []*cli.Command{index, evaluate}}
}

func runSearchIndex(ctx context.Context, c *cli.Command, output io.Writer) error {
	every := c.Duration("every")
	if c.NArg() != 0 || (every != 0 && every < time.Minute) {
		return errors.New("search index requires a canonical locale and a repeat interval of zero or at least one minute")
	}
	var explicitLocale string
	if c.IsSet("locale") {
		raw := c.String("locale")
		locale, err := storage.CanonicalLocale(raw)
		if err != nil || locale != raw {
			return errors.New("search index requires a canonical locale and a repeat interval of zero or at least one minute")
		}
		explicitLocale = locale
	}
	store, err := openCommandStore(ctx, c)
	if err != nil {
		return err
	}
	defer store.Close()
	if err := store.CheckReady(ctx); err != nil {
		return err
	}
	site, host, err := publicationIdentity(ctx, c, store)
	if err != nil {
		return err
	}
	epoch, err := store.RuntimeEpoch(ctx)
	if err != nil {
		return err
	}
	search, index, err := configuredSearch(c, store, epoch)
	if err != nil {
		return err
	}
	if index == nil {
		return errors.New("search index requires a search-vector-dsn-file and search-model-digest")
	}
	defer index.Close()
	if err := index.Prepare(ctx); err != nil {
		return err
	}
	encoder := json.NewEncoder(output)
	for {
		var locales []string
		if explicitLocale != "" {
			locales = []string{explicitLocale}
		} else {
			layout, err := store.LanguageLayout(ctx, site, host)
			if err != nil {
				if every == 0 || ctx.Err() != nil {
					return err
				}
				slog.WarnContext(ctx, "could not read host languages for semantic search", "error", err)
			} else {
				locales = hostIndexLocales(layout)
			}
		}
		for _, locale := range locales {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			receipt, err := search.Rebuild(ctx, site, host, locale)
			if err == nil {
				if err := encoder.Encode(receipt); err != nil {
					return err
				}
			} else if every == 0 || ctx.Err() != nil {
				return err
			} else {
				// A failed sweep leaves the previously activated passages readable.
				slog.WarnContext(ctx, "semantic index refresh failed", "locale", locale, "error", err)
			}
		}
		if every == 0 {
			return nil
		}
		timer := time.NewTimer(every)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

type workerSearchIndexer struct {
	moduleEnabled func(context.Context) (bool, error)
	hybridEnabled func(context.Context) (bool, error)
	prepare       func(context.Context) error
	locales       func(context.Context) ([]string, error)
	rebuild       func(context.Context, string) (semantic.IndexReceipt, error)
	emit          func(any) error
	interval      time.Duration
	debounce      time.Duration
	wake          <-chan struct{}
}

func newWorkerSearchIndexer(store *storage.Store, siteID, hostID uuid.UUID, search *semantic.Search, index semantic.VectorIndex, interval time.Duration, wake <-chan struct{}, emit func(any) error) *workerSearchIndexer {
	return &workerSearchIndexer{
		moduleEnabled: func(ctx context.Context) (bool, error) {
			set, err := store.ReadModules(ctx)
			if err != nil {
				return false, err
			}
			return set.On(builtinmodules.SemanticSearch), nil
		},
		hybridEnabled: func(ctx context.Context) (bool, error) { return search.HybridEnabled(ctx, siteID, hostID) },
		prepare:       index.Prepare,
		locales: func(ctx context.Context) ([]string, error) {
			layout, err := store.LanguageLayout(ctx, siteID, hostID)
			if err != nil {
				return nil, err
			}
			return hostIndexLocales(layout), nil
		},
		rebuild: func(ctx context.Context, locale string) (semantic.IndexReceipt, error) {
			return search.Rebuild(ctx, siteID, hostID, locale)
		},
		emit:     emit,
		interval: interval,
		debounce: 3 * time.Second,
		wake:     wake,
	}
}

func (w *workerSearchIndexer) run(ctx context.Context) {
	prepared := false
	lastReceipts := make(map[string]semantic.IndexReceipt)
	sweep := func() {
		if ctx.Err() != nil {
			return
		}
		enabled, err := w.moduleEnabled(ctx)
		if err != nil {
			if ctx.Err() == nil {
				slog.WarnContext(ctx, "could not check semantic search module state", "error", err)
			}
			return
		}
		if !enabled {
			return
		}
		enabled, err = w.hybridEnabled(ctx)
		if err != nil {
			if ctx.Err() == nil {
				slog.WarnContext(ctx, "could not check host search policy", "error", err)
			}
			return
		}
		if !enabled {
			return
		}
		if !prepared {
			if err := w.prepare(ctx); err != nil {
				if ctx.Err() == nil {
					slog.WarnContext(ctx, "semantic search index preparation failed", "error", err)
				}
				return
			}
			prepared = true
		}
		locales, err := w.locales(ctx)
		if err != nil {
			if ctx.Err() == nil {
				slog.WarnContext(ctx, "could not read host languages for semantic search", "error", err)
			}
			return
		}
		for _, locale := range locales {
			if ctx.Err() != nil {
				return
			}
			receipt, err := w.rebuild(ctx, locale)
			if err != nil {
				if ctx.Err() == nil {
					slog.WarnContext(ctx, "semantic index refresh failed", "locale", locale, "error", err)
				}
				continue
			}
			if prev, seen := lastReceipts[locale]; !seen || prev != receipt {
				lastReceipts[locale] = receipt
				if err := w.emit(receipt); err != nil && ctx.Err() == nil {
					slog.WarnContext(ctx, "could not write semantic index receipt", "locale", locale, "error", err)
				}
			}
		}
	}

	sweep()
	timer := time.NewTimer(w.interval)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			sweep()
			timer.Reset(w.interval)
		case <-w.wake:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			if w.debounce > 0 {
				debounceTimer := time.NewTimer(w.debounce)
				select {
				case <-ctx.Done():
					debounceTimer.Stop()
					return
				case <-debounceTimer.C:
				}
				// Coalesce any additional wake signals that arrived during debounce.
				select {
				case <-w.wake:
				default:
				}
			}
			sweep()
			timer.Reset(w.interval)
		}
	}
}
