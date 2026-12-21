//go:build pressprout_test_schema

package app

import (
	"os"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func init() {
	if os.Getenv("PRESSPROUT_TEST_SCHEMA") != "" {
		workflowDatabase = storage.IsolatedTestDatabase
	}
}
