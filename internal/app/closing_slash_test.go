package app

import (
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// withoutClosingSlash gives a new site plain addresses. The closing slash is
// the default; these fixtures check other things with the shorter form.
func withoutClosingSlash(t *testing.T, store *storage.Store, site uuid.UUID) {
	t.Helper()
	if _, err := store.SavePermalinkBases(t.Context(), site, 0, storage.PermalinkBases{TrailingSlash: new(false)}); err != nil {
		t.Fatal(err)
	}
}
