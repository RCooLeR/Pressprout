package storage

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
)

func testTaxonomyLocalizationExpected(t *testing.T, ctx context.Context, first *Store, engine Engine, dsn string) {
	second, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	in := TaxonomyTermInput{SiteID: uuid.New(), Kind: "category", Locale: "en", Label: "Original", Slug: "café"}
	term, err := first.RegisterTaxonomyTerm(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	in.TermID = term.ID
	in.Expected = &TaxonomyTermLocalization{Label: term.Label, Slug: "caf%C3%A9"}
	in.Label = "Edited label"
	current, err := second.RegisterTaxonomyTerm(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	in.Label, in.Slug = "Stale rename", "stale"
	_, err = first.RegisterTaxonomyTerm(ctx, in)
	var conflict *TaxonomyLocalizationConflict
	if !errors.Is(err, ErrConflict) || !errors.As(err, &conflict) ||
		conflict.Current != (TaxonomyTermLocalization{Label: current.Label, Slug: current.Slug}) {
		t.Fatalf("stale localization returned %v", err)
	}
	aliases, err := first.ListTaxonomyAliases(ctx, in.SiteID, in.TermID, in.Locale, "", 2)
	if err != nil || len(aliases) != 0 {
		t.Fatalf("stale rename left alias claims %v: %v", aliases, err)
	}
	in.Expected = &TaxonomyTermLocalization{Label: current.Label, Slug: current.Slug}
	current, err = first.RegisterTaxonomyTerm(ctx, in)
	if err != nil || current.Label != in.Label || current.Slug != in.Slug {
		t.Fatalf("reviewed update returned %+v: %v", current, err)
	}
	in.Expected = nil
	in.Label = "Unconditional legacy update"
	if current, err = second.RegisterTaxonomyTerm(ctx, in); err != nil || current.Label != in.Label {
		t.Fatalf("legacy update returned %+v: %v", current, err)
	}
}
