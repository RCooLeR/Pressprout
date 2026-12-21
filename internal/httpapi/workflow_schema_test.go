//go:build pressprout_test_schema

package httpapi

import (
	"os"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func init() {
	if os.Getenv("PRESSPROUT_TEST_SCHEMA") != "" {
		editorialTestDatabase = storage.IsolatedTestDatabase
	}
}
