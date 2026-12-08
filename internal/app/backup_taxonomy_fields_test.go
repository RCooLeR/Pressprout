package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func prepareTaxonomyFieldsBackup(t *testing.T, ctx context.Context, source *storage.Store, site, operator uuid.UUID) func(*storage.Store) {
	t.Helper()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const kind, key = "tag", "private-term-details"
	term, err := source.RegisterTaxonomyTerm(ctx, storage.TaxonomyTermInput{SiteID: site, Kind: kind, Locale: "en",
		Label: "Private term fixture", Slug: "private-term-fixture"})
	check(err)
	_, err = source.RegisterTaxonomyTerm(ctx, storage.TaxonomyTermInput{SiteID: site, TermID: term.ID, Kind: kind, Locale: "uk",
		Label: "Дані терміна", Slug: "дані-терміна"})
	check(err)
	fieldID := uuid.New()
	group, err := source.DefineTaxonomyFieldGroup(ctx, site, kind, 0, storage.TaxonomyFieldGroupDefinition{
		TaxonomyFieldGroupSummary: storage.TaxonomyFieldGroupSummary{Key: key, Title: "Private term details"},
		Fields:                    []storage.FieldDefinition{{ID: fieldID, Key: "count", Kind: "integer"}},
	})
	check(err)
	session := sha256.Sum256([]byte(uuid.NewString()))
	check(source.CreateUserSession(ctx, site, operator, 1, session, time.Now().Add(time.Hour)))
	var expected []storage.TaxonomyFieldEdition
	for i, locale := range []string{"en", "uk"} {
		count := int64(9007199254740997 + i)
		value := storage.FieldValue{ID: uuid.New(), FieldID: fieldID, State: "scalar", Kind: "integer", Integer: &count}
		edition, err := source.SaveTaxonomyFieldEdition(ctx, site, operator, session, kind, term.ID, key, locale, 0, group.Version,
			[]storage.FieldValue{value})
		check(err)
		expected = append(expected, edition)
	}
	return func(restored *storage.Store) {
		t.Helper()
		check(restored.VerifyTaxonomyFields(ctx))
		for _, want := range expected {
			got, err := restored.TaxonomyFieldEdition(ctx, site, kind, term.ID, key, want.Locale)
			check(err)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("restored %s term edition changed schema, value identities or exact integers", want.Locale)
			}
			_, err = restored.SaveTaxonomyFieldEdition(ctx, site, operator, session, kind, term.ID, key, want.Locale, got.Version,
				got.Group.Version, got.Values)
			if !errors.Is(err, storage.ErrForbidden) {
				t.Fatalf("restored taxonomy fields accepted a snapshot session: %v", err)
			}
		}
	}
}
