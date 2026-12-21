//go:build pressprout_test_schema

package storage

import (
	"os"
	"regexp"
	"testing"

	"github.com/jackc/pgx/v5"
)

// search_path alone cannot isolate the installation's schema-qualified
// recovery marker. Use the same generated schema for every Store in this test
// process, including stores opened independently by a contract.
func init() {
	if !testing.Testing() {
		panic("isolated schemas require a test binary")
	}
	schema := os.Getenv("PRESSPROUT_TEST_SCHEMA")
	if schema == "" {
		return
	}
	cfg, err := pgx.ParseConfig(os.Getenv("PRESSPROUT_TEST_DSN"))
	if os.Getenv("PRESSPROUT_TEST_ENGINE") != "postgres" || os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" ||
		!regexp.MustCompile(`^ps_test_[0-9]+_[0-9]+_[0-9]+$`).MatchString(schema) || len(schema) > 63 ||
		err != nil || cfg.RuntimeParams["search_path"] != schema {
		panic("invalid isolated storage test schema")
	}
	postgresRestoreSchema = schema
}

// IsolatedTestDatabase returns the validated schema fixture for host contracts.
func IsolatedTestDatabase(t *testing.T) (Engine, string) {
	t.Helper()
	if os.Getenv("PRESSPROUT_TEST_SCHEMA") == "" {
		t.Fatal("missing disposable schema")
	}
	return PostgreSQL, os.Getenv("PRESSPROUT_TEST_DSN")
}
