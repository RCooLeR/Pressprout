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

// plainSite also makes the site's own ID its host and main garden. Articles are
// published there and imported into it.
func plainSite(t *testing.T, store *storage.Store, site uuid.UUID) uuid.UUID {
	t.Helper()
	withoutClosingSlash(t, store, site)
	settings, err := store.ReadingSettings(t.Context(), site, site)
	if err != nil {
		t.Fatal(err)
	}
	// Saving the settings of a host makes it the garden of a site that was not installed.
	if _, err := store.SetReadingSettings(t.Context(), site, site, 0, settings); err != nil {
		t.Fatal(err)
	}
	return site
}
