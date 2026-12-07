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

	"pressprout/internal/aiorigin"
	"pressprout/internal/semantic"
	"pressprout/internal/storage"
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

func searchCommand(output io.Writer) *cli.Command {
	index := &cli.Command{Name: "index", Usage: "Rebuild or refresh one locale's published passage index",
		Flags: append(searchFlags(),
			installedSiteFlag(), publicationHostFlag(),
			&cli.StringFlag{Name: "locale", Required: true, Usage: "Canonical publication language tag"},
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
	locale, err := storage.CanonicalLocale(c.String("locale"))
	if err != nil || locale != c.String("locale") || c.NArg() != 0 || (every != 0 && every < time.Minute) {
		return errors.New("search index requires a canonical locale and a repeat interval of zero or at least one minute")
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
		receipt, err := search.Rebuild(ctx, site, host, locale)
		if err == nil {
			if err := encoder.Encode(receipt); err != nil {
				return err
			}
		} else if every == 0 || ctx.Err() != nil {
			return err
		} else {
			// A failed sweep leaves the previously activated passages readable.
			slog.Warn("semantic index refresh failed", "locale", locale, "error", err)
		}
		if every == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(every):
		}
	}
}
