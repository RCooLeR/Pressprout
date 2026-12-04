package storage

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"sync/atomic"
	"testing"
)

func TestTaxonomyUnknownCommitContract(t *testing.T) {
	ctx, s, engine, dsn := contractStore(t, false)
	owner := analyticsOperationSession(t, s, contractSite, "taxonomy-ack-admin", UserGrant{Role: "admin"}, true)
	connector, err := s.db.Driver().(driver.DriverContext).OpenConnector(dsn)
	if err != nil {
		t.Fatal(err)
	}
	var commits atomic.Int32
	db := sql.OpenDB(navigationAckConnector{connector, &commits})
	wrapped, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err = wrapped.db.Close(); err != nil {
		t.Fatal(err)
	}
	wrapped.db = db
	defer wrapped.Close()
	result, err := wrapped.WriteOperationTaxonomyTerm(ctx, OperationAuthority(owner), TaxonomyTermInput{Kind: "tag", Locale: "en", Label: "Durable", Slug: "durable"}, nil)
	if !errors.Is(err, ErrWriteOutcomeUnknown) || !errors.Is(err, navigationCommitAckLost) || result.Release.Committed() || commits.Load() != 1 {
		t.Fatalf("commits=%d err=%v", commits.Load(), err)
	}
	terms, err := s.ListTaxonomyTerms(ctx, contractSite, "en", "tag", [16]byte{}, 100)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, term := range terms {
		if term.Slug == "durable" {
			found++
		}
	}
	if found != 1 {
		t.Fatalf("durable count=%d", found)
	}
}
