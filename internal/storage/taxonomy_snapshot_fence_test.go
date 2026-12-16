package storage

import (
	"errors"
	"github.com/google/uuid"
	"sync"
	"testing"
)

func TestTaxonomyFullSnapshotAndConflictFence(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	site := uuid.New()
	owner := analyticsOperationSession(t, s, site, "taxonomy-fence-admin", UserGrant{Role: "admin"}, true)
	create := func(label string, parent *uuid.UUID) TaxonomyTerm {
		t.Helper()
		out, err := s.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: site, Kind: "category", Locale: "en", Label: label, Slug: label, ParentID: parent})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	parent := create("parent", nil)
	child := create("child", nil)
	stale := &TaxonomyTermSnapshot{Label: "child", Slug: "child"}
	in := TaxonomyTermInput{TermID: child.ID, Kind: "category", Locale: "en", Label: "child", Slug: "child"}
	description := "changed"
	in.Description = &description
	out, err := s.WriteOperationTaxonomyTerm(ctx, OperationAuthority(owner), in, stale)
	if err != nil || out.Current != nil {
		t.Fatal("description write", err)
	}
	in.Description = nil
	out, err = s.WriteOperationTaxonomyTerm(ctx, OperationAuthority(owner), in, stale)
	if err != nil || out.Current == nil || out.Current.Description != "changed" {
		t.Fatalf("description-only stale: %+v %v", out, err)
	}
	state := TaxonomyTermSnapshot{Label: "child", Slug: "child", Description: "changed"}
	in.ParentID = &parent.ID
	out, err = s.WriteOperationTaxonomyTerm(ctx, OperationAuthority(owner), in, &state)
	if err != nil || out.Current != nil {
		t.Fatal("parent write", err)
	}
	in.ParentID = nil
	out, err = s.WriteOperationTaxonomyTerm(ctx, OperationAuthority(owner), in, &state)
	if err != nil || out.Current == nil || out.Current.ParentID != parent.ID {
		t.Fatalf("parent-only stale: %+v %v", out, err)
	}
	state.ParentID = parent.ID
	cycle := TaxonomyTermInput{TermID: parent.ID, Kind: "category", Locale: "en", Label: "parent", Slug: "parent", ParentID: &child.ID}
	_, err = s.WriteOperationTaxonomyTerm(ctx, OperationAuthority(owner), cycle, &TaxonomyTermSnapshot{Label: "parent", Slug: "parent"})
	if !errors.Is(err, ErrTaxonomyParent) {
		t.Fatalf("cycle: %v", err)
	}
	parents := []TaxonomyTerm{create("first", nil), create("second", nil)}
	var wg sync.WaitGroup
	var writes [2]OperationTaxonomyResult
	var errs [2]error
	start := make(chan struct{})
	for i := range writes {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			v := in
			v.ParentID = &parents[i].ID
			writes[i], errs[i] = s.WriteOperationTaxonomyTerm(ctx, OperationAuthority(owner), v, &state)
		}(i)
	}
	close(start)
	wg.Wait()
	if errs[0] != nil || errs[1] != nil || (writes[0].Current == nil) == (writes[1].Current == nil) {
		t.Fatalf("concurrent snapshot: %+v %+v %v", writes, errs[0], errs[1])
	}
	for i, write := range writes {
		if write.Current != nil && write.Current.ParentID != parents[1-i].ID {
			t.Fatalf("second move did not report the winning parent: %+v", write.Current)
		}
	}
	legacy := TaxonomyTermInput{TermID: child.ID, Kind: "category", Locale: "en", Label: "new", Slug: "new", Expected: &TaxonomyTermLocalization{Label: "old", Slug: "old"}}
	var revoked bool
	s.provisionHook = func(point string) error {
		if point == "taxonomy-write:before-error-fence" {
			revoked = true
			return s.RevokeUserSession(ctx, site, owner.SessionDigest)
		}
		return nil
	}
	_, err = s.WriteOperationTaxonomyTerm(ctx, OperationAuthority(owner), legacy, nil)
	s.provisionHook = nil
	var leaked *TaxonomyLocalizationConflict
	if !revoked || !errors.Is(err, ErrEditorialCredentials) || errors.As(err, &leaked) {
		t.Fatalf("revoked conflict leaked: %v", err)
	}
}
