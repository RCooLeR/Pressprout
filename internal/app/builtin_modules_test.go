package app

import (
	"testing"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// turnOnModules turns built-in modules on for a test installation.
func turnOnModules(t *testing.T, store *storage.Store, ids ...string) {
	t.Helper()
	for _, id := range ids {
		if _, err := store.SetModule(t.Context(), id, true); err != nil {
			t.Fatalf("turn on module %s: %v", id, err)
		}
	}
}

// turnOffModules turns built-in modules off for a test installation.
func turnOffModules(t *testing.T, store *storage.Store, ids ...string) {
	t.Helper()
	for _, id := range ids {
		if _, err := store.SetModule(t.Context(), id, false); err != nil {
			t.Fatalf("turn off module %s: %v", id, err)
		}
	}
}
