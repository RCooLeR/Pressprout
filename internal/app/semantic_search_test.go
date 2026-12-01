package app

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"pressprout/internal/semantic"
	"pressprout/internal/storage"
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
