package app

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// A cleared guide and a locale that never had a guide display the same text.
// Recovery must keep their distinct versions so an old edit cannot revive a guide.
func prepareWritingGuideBackup(t *testing.T, ctx context.Context, source *storage.Store, site, operator uuid.UUID) func(*storage.Store) {
	t.Helper()
	write := func(locale, instructions string, expected int64) storage.EditorialWritingGuide {
		t.Helper()
		guide, err := source.SetEditorialWritingGuide(ctx, site, operator, locale, instructions, expected)
		if err != nil {
			t.Fatalf("prepare %s writing guide: %v", locale, err)
		}
		return guide
	}
	uk := write("uk", "Називайте видання повністю.\nЗберігайте підписи до ілюстрацій.", 0)
	en := write("en", "Spell out acronyms at first use.", 0)
	cleared := write("en", "", en.Version)
	return func(restored *storage.Store) {
		t.Helper()
		for _, want := range []storage.EditorialWritingGuide{uk, cleared, {Locale: "en-GB"}} {
			got, err := restored.EditorialWritingGuide(ctx, site, want.Locale)
			if err != nil || got != want {
				t.Fatalf("restored writing guide for %s differs from source: %v", want.Locale, err)
			}
		}
		_, err := restored.SetEditorialWritingGuide(ctx, site, operator, "en", en.Instructions, en.Version)
		if !errors.Is(err, storage.ErrConflict) {
			t.Fatalf("restored guide accepted an edit based on the cleared version's predecessor: %v", err)
		}
	}
}
