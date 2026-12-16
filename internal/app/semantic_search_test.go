package app

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/semantic"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Serving opens the optional index lazily. A syntactically valid offline
// secondary must not stop the primary site starting and serving word results.
func TestSearchVectorEngineConfiguration(t *testing.T) {
	for _, tc := range []struct {
		name, engine, dsn, problem string
		wantMaria                  bool
	}{
		{name: "keyword-only"},
		{name: "existing pgvector installation", dsn: "postgres://user@127.0.0.1:1/passages"},
		{name: "native MariaDB", engine: "mariadb", dsn: "user@tcp(127.0.0.1:1)/passages", wantMaria: true},
		{name: "missing dedicated database", engine: "mariadb", dsn: "user@tcp(127.0.0.1:1)/", problem: "dedicated database"},
		{name: "unsupported vector engine", engine: "mysql", dsn: "private-fixture-dsn", problem: "postgres or mariadb"},
		{name: "engine specified without DSN", engine: "mariadb", problem: "requires a search-vector-dsn-file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Parse these flags without inheriting an operator's real environment.
			flags := searchFlags()
			for _, f := range flags {
				envKey := "PRESSPROUT_" + strings.ToUpper(strings.ReplaceAll(f.Names()[0], "-", "_"))
				t.Setenv(envKey, "")
				if err := os.Unsetenv(envKey); err != nil {
					t.Fatal(err)
				}
			}
			args := []string{"pressprout"}
			if tc.engine != "" {
				t.Setenv("PRESSPROUT_SEARCH_VECTOR_ENGINE", tc.engine)
			}
			if tc.dsn != "" {
				path := filepath.Join(t.TempDir(), "vector-dsn")
				if err := os.WriteFile(path, []byte(tc.dsn+"\r\n"), 0600); err != nil {
					t.Fatal(err)
				}
				args = append(args, "--search-vector-dsn-file", path, "--search-model-digest", strings.Repeat("a", 64))
			}
			cmd := &cli.Command{Flags: flags, Writer: io.Discard, Action: func(_ context.Context, c *cli.Command) error {
				search, index, err := configuredSearch(c, &storage.Store{}, uuid.Nil)
				if err != nil {
					return err
				}
				if index == nil {
					if search != nil || tc.dsn != "" || tc.engine != "" {
						t.Fatal("requested vector engine was silently disabled")
					}
					return nil
				}
				defer index.Close()
				_, maria := index.(*semantic.MariaDBIndex)
				if search == nil || tc.wantMaria != maria {
					t.Fatalf("incorrect configured engine %T", index)
				}
				return nil
			}}
			err := cmd.Run(t.Context(), args)
			if tc.problem == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.problem) || (tc.dsn != "" && strings.Contains(err.Error(), tc.dsn)) {
				t.Fatal("invalid configuration did not return the expected redacted error")
			}
		})
	}
}

func TestSearchModelDimensions(t *testing.T) {
	for _, tc := range []struct {
		name, model, environment string
		args                     []string
		want                     int
	}{
		{name: "existing default", want: 1024},
		{name: "Gemma default", model: "embeddinggemma:300m", want: 768},
		{name: "Gemma explicit", model: "embeddinggemma:300m", args: []string{"--search-dimensions", "256"}, want: 256},
		{name: "Gemma environment", model: "embeddinggemma:300m", environment: "512", want: 512},
		{name: "explicit beats environment", model: "embeddinggemma:300m", environment: "512", args: []string{"--search-dimensions", "128"}, want: 128},
		{name: "Qwen explicit", args: []string{"--search-dimensions", "256"}, want: 256},
		{name: "explicit zero remains invalid", model: "embeddinggemma:300m", args: []string{"--search-dimensions", "0"}, want: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, key := range []string{"PRESSPROUT_SEARCH_MODEL", "PRESSPROUT_SEARCH_DIMENSIONS"} {
				t.Setenv(key, "")
				if err := os.Unsetenv(key); err != nil {
					t.Fatal(err)
				}
			}
			if tc.environment != "" {
				t.Setenv("PRESSPROUT_SEARCH_DIMENSIONS", tc.environment)
			}
			args := []string{"pressprout"}
			if tc.model != "" {
				args = append(args, "--search-model", tc.model)
			}
			args = append(args, tc.args...)
			cmd := &cli.Command{Flags: searchFlags(), Writer: io.Discard, Action: func(_ context.Context, c *cli.Command) error {
				if got := searchDimensions(c); got != tc.want {
					t.Fatalf("dimensions = %d, want %d", got, tc.want)
				}
				return nil
			}}
			if err := cmd.Run(t.Context(), args); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestHostIndexLocales(t *testing.T) {
	for _, tc := range []struct {
		name   string
		layout storage.LanguageLayout
		want   []string
	}{
		{name: "configured locales", layout: storage.LanguageLayout{Default: "uk", Locales: []string{"uk", "en", "de"}}, want: []string{"uk", "en", "de"}},
		{name: "fallback to default", layout: storage.LanguageLayout{Default: "en"}, want: []string{"en"}},
		{name: "empty layout", layout: storage.LanguageLayout{}, want: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := hostIndexLocales(tc.layout); !slices.Equal(got, tc.want) {
				t.Fatalf("hostIndexLocales = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestWorkerSearchFlagValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{name: "negative interval", args: []string{"pressprout", "worker", "--search-index-interval", "-1m"}, want: "search-index-interval"},
		{name: "sub-minute interval", args: []string{"pressprout", "worker", "--search-index-interval", "30s"}, want: "search-index-interval"},
		{name: "host without site", args: []string{"pressprout", "worker", "--host-id", uuid.NewString()}, want: "supply both --site-id and --host-id"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := Run(t.Context(), tc.args, io.Discard)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("worker error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestSearchIndexOptionalLocaleValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{name: "invalid explicit locale", args: []string{"pressprout", "search", "index", "--locale", "not_a_locale"}, want: "canonical locale"},
		{name: "empty explicit locale", args: []string{"pressprout", "search", "index", "--locale", ""}, want: "canonical locale"},
		{name: "sub-minute interval", args: []string{"pressprout", "search", "index", "--every", "30s"}, want: "at least one minute"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := Run(t.Context(), tc.args, io.Discard)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("search index error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestWorkerSearchIndexerHostPolicy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		wake := make(chan struct{}, 1)
		var enabled atomic.Bool
		var checks, prepares, rebuilds atomic.Int32
		w := &workerSearchIndexer{
			moduleEnabled: func(context.Context) (bool, error) { return true, nil },
			hybridEnabled: func(context.Context) (bool, error) { checks.Add(1); return enabled.Load(), nil },
			prepare:       func(context.Context) error { prepares.Add(1); return nil },
			locales:       func(context.Context) ([]string, error) { return []string{"en"}, nil },
			rebuild: func(context.Context, string) (semantic.IndexReceipt, error) {
				rebuilds.Add(1)
				return semantic.IndexReceipt{}, nil
			},
			emit:     func(any) error { return nil },
			interval: time.Minute, wake: wake,
		}
		go w.run(ctx)
		synctest.Wait()
		wake <- struct{}{}
		synctest.Wait()
		time.Sleep(time.Minute)
		synctest.Wait()
		if checks.Load() != 3 || prepares.Load() != 0 || rebuilds.Load() != 0 {
			t.Fatalf("keyword startup, wake and timer: checks=%d prepares=%d rebuilds=%d", checks.Load(), prepares.Load(), rebuilds.Load())
		}
		enabled.Store(true)
		time.Sleep(time.Minute)
		synctest.Wait()
		if checks.Load() != 4 || prepares.Load() != 1 || rebuilds.Load() != 1 {
			t.Fatalf("enabled timer: checks=%d prepares=%d rebuilds=%d", checks.Load(), prepares.Load(), rebuilds.Load())
		}
	})
}

func TestWorkerSearchIndexerMultiLocaleAndWake(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	var enabled atomic.Bool
	var prepareAttempts atomic.Int32
	var mu sync.Mutex
	locales := []string{"uk", "en"}
	embedded := map[string]int{"uk": 2, "en": 1}
	var rebuilt []string
	var emitted []semantic.IndexReceipt
	sweepDone := make(chan int, 16)
	var sweeps atomic.Int32

	wake := make(chan struct{}, 1)
	indexer := &workerSearchIndexer{
		moduleEnabled: func(context.Context) (bool, error) {
			return enabled.Load(), nil
		},
		hybridEnabled: func(context.Context) (bool, error) { return true, nil },
		prepare: func(context.Context) error {
			if prepareAttempts.Add(1) == 1 {
				return errors.New("temporary vector db error")
			}
			return nil
		},
		locales: func(context.Context) ([]string, error) {
			mu.Lock()
			defer mu.Unlock()
			return append([]string(nil), locales...), nil
		},
		rebuild: func(_ context.Context, locale string) (semantic.IndexReceipt, error) {
			mu.Lock()
			rebuilt = append(rebuilt, locale)
			count := embedded[locale]
			embedded[locale] = 0
			lastLocale := locales[len(locales)-1]
			mu.Unlock()
			receipt := semantic.IndexReceipt{Locale: locale, Profile: "test", EmbeddedArticles: count, ReusedArticles: 5}
			if locale == lastLocale {
				sweepDone <- int(sweeps.Add(1))
			}
			return receipt, nil
		},
		emit: func(v any) error {
			mu.Lock()
			defer mu.Unlock()
			emitted = append(emitted, v.(semantic.IndexReceipt))
			return nil
		},
		interval: time.Hour,
		debounce: 5 * time.Millisecond,
		wake:     wake,
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		indexer.run(ctx)
	}()

	// Initial sweep ran while module was disabled: no prepare or rebuild yet.
	// Enable module and wake -> first prepare fails transiently.
	enabled.Store(true)
	wake <- struct{}{}
	deadline := time.After(2 * time.Second)
	for prepareAttempts.Load() < 1 {
		select {
		case <-deadline:
			t.Fatal("timed out waiting for first prepare attempt")
		case <-time.After(5 * time.Millisecond):
		}
	}

	// Second wake -> prepare succeeds and sweeps uk, then en sequentially.
	wake <- struct{}{}
	select {
	case <-sweepDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first sweep")
	}

	// Add a third language dynamically and wake -> sweeps uk, en, de; emits only changed/new receipts.
	mu.Lock()
	locales = []string{"uk", "en", "de"}
	embedded["de"] = 3
	mu.Unlock()
	wake <- struct{}{}
	select {
	case <-sweepDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for second sweep")
	}

	// Another wake with zero changes -> rebuild runs, but no duplicate receipts emitted.
	wake <- struct{}{}
	select {
	case <-sweepDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for third sweep")
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("worker search indexer did not stop after cancel")
	}

	if got := prepareAttempts.Load(); got != 2 {
		t.Fatalf("prepare attempts = %d, want 2 (one transient failure + one success)", got)
	}
	mu.Lock()
	defer mu.Unlock()
	wantRebuilt := []string{"uk", "en", "uk", "en", "de", "uk", "en", "de"}
	if !slices.Equal(rebuilt, wantRebuilt) {
		t.Fatalf("rebuilt order = %v, want %v", rebuilt, wantRebuilt)
	}
	// Sweep 1 emitted uk(2) and en(1).
	// Sweep 2 emitted uk(0), en(0) (changed from 2/1 -> 0), and de(3) (new locale).
	// Sweep 3 emitted de(0) (changed from 3 -> 0), while uk(0) and en(0) were unchanged and quiet.
	if len(emitted) != 6 {
		t.Fatalf("emitted receipts = %d (%+v), want 6", len(emitted), emitted)
	}
}
