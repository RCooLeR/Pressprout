package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"github.com/google/uuid"
	"sync/atomic"
	"testing"
	"time"
)

var taxonomyDeleteInterrupted = errors.New("delete interrupted")

func taxonomyDeleteFixture(t *testing.T, s *Store) (EditorialAuthority, TaxonomyTerm, []Snapshot) {
	t.Helper()
	ctx := t.Context()
	site, typ := uuid.New(), uuid.New()
	owner := analyticsOperationSession(t, s, site, "taxonomy-delete-admin", UserGrant{Role: "admin"}, true)
	if err := s.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typ, Namespace: "contract", Key: "article", Label: "Article"}); err != nil {
		t.Fatal(err)
	}
	term, err := s.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: site, Kind: "tag", Locale: "en", Label: "Delete", Slug: "delete"})
	if err != nil {
		t.Fatal(err)
	}
	var articles []Snapshot
	for _, slug := range []string{"first", "second"} {
		article, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: owner.ActorID, EditorID: owner.ActorID, Locale: "en", Title: slug, Slug: slug, Body: []byte(`[]`), TermIDs: []uuid.UUID{term.ID}})
		if err != nil {
			t.Fatal(err)
		}
		articles = append(articles, article)
	}
	return owner, term, articles
}
func TestTaxonomyDeletePartialAndRevocation(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	owner, term, articles := taxonomyDeleteFixture(t, s)
	expected := TaxonomyTermSnapshot{Label: term.Label, Slug: term.Slug}
	s.provisionHook = func(point string) error {
		if point == "taxonomy-delete:article-committed" {
			return taxonomyDeleteInterrupted
		}
		return nil
	}
	result, err := s.DeleteOperationTaxonomyTerm(ctx, OperationAuthority(owner), term.ID, "en", expected)
	s.provisionHook = nil
	if !errors.Is(err, taxonomyDeleteInterrupted) || result.Progress.Articles != 1 || !result.Release.Committed() || result.Complete || result.Unknown {
		t.Fatalf("partial=%+v err=%v", result, err)
	}
	if err = s.FenceOperationRelease(ctx, result.Release); err != nil {
		t.Fatal(err)
	}
	changed := 0
	for _, article := range articles {
		status, err := s.ContentStatus(ctx, owner.SiteID, article.ContentID)
		if err != nil {
			t.Fatal(err)
		}
		if status.DraftRevision == 2 {
			changed++
		}
	}
	if changed != 1 {
		t.Fatalf("partial changed %d articles", changed)
	}
	done, err := s.DeleteOperationTaxonomyTerm(ctx, OperationAuthority(owner), term.ID, "en", expected)
	if err != nil || !done.Complete || done.Progress.Articles != 1 {
		t.Fatalf("resume=%+v err=%v", done, err)
	}
	owner, term, articles = taxonomyDeleteFixture(t, s)
	expected, err = s.PrepareTaxonomyDeletion(ctx, OperationAuthority(owner), term.ID, "en")
	if err != nil {
		t.Fatal("native initial snapshot", err)
	}
	var revoked bool
	s.provisionHook = func(point string) error {
		if point == "taxonomy-delete:article-committed" && !revoked {
			revoked = true
			return s.RevokeUserSession(ctx, owner.SiteID, owner.SessionDigest)
		}
		return nil
	}
	result, err = s.DeleteOperationTaxonomyTerm(ctx, OperationAuthority(owner), term.ID, "en", expected)
	s.provisionHook = nil
	if !revoked || !errors.Is(err, ErrEditorialCredentials) || result.Progress.Articles != 1 {
		t.Fatalf("revocation=%+v err=%v", result, err)
	}
	if err = s.FenceOperationRelease(ctx, result.Release); !errors.Is(err, ErrEditorialCredentials) {
		t.Fatalf("released revoked progress: %v", err)
	}
	changed = 0
	for _, article := range articles {
		status, err := s.ContentStatus(ctx, owner.SiteID, article.ContentID)
		if err != nil {
			t.Fatal(err)
		}
		if status.DraftRevision == 2 {
			changed++
		}
	}
	if changed != 1 {
		t.Fatalf("revocation changed %d articles", changed)
	}
	owner, term, _ = taxonomyDeleteFixture(t, s)
	expected = TaxonomyTermSnapshot{Label: term.Label, Slug: term.Slug}
	var attempts int
	s.provisionHook = func(point string) error {
		if point == "taxonomy-delete:article-before-commit" {
			attempts++
			if attempts == 2 {
				return ErrReviewRequired
			}
		}
		return nil
	}
	result, err = s.DeleteOperationTaxonomyTerm(ctx, OperationAuthority(owner), term.ID, "en", expected)
	s.provisionHook = nil
	if err != nil || result.InUse == nil || result.InUse.Articles != 1 || result.Progress.Articles != 1 || result.Complete {
		t.Fatalf("in-use partial=%+v err=%v", result, err)
	}
	owner, term, _ = taxonomyDeleteFixture(t, s)
	expected = TaxonomyTermSnapshot{Label: term.Label, Slug: term.Slug}
	var changedTerm bool
	s.provisionHook = func(point string) error {
		if point == "taxonomy-delete:article-committed" && !changedTerm {
			changedTerm = true
			_, e := s.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: owner.SiteID, TermID: term.ID, Kind: "tag", Locale: "en", Label: "Changed", Slug: "changed"})
			return e
		}
		return nil
	}
	result, err = s.DeleteOperationTaxonomyTerm(ctx, OperationAuthority(owner), term.ID, "en", expected)
	s.provisionHook = nil
	if err != nil || result.Current == nil || result.Current.Label != "Changed" || result.Progress.Articles != 1 || result.Complete {
		t.Fatalf("stale partial=%+v err=%v", result, err)
	}

	owner, term, articles = taxonomyDeleteFixture(t, s)
	expected = TaxonomyTermSnapshot{Label: term.Label, Slug: term.Slug}
	ids, e := s.termArticles(ctx, owner.SiteID, term.ID, "en")
	if e != nil || len(ids) != 2 {
		t.Fatal("enumeration fixture", e)
	}
	var selected Snapshot
	for _, article := range articles {
		if article.ContentID == ids[0] {
			selected = article
		}
	}
	var removed bool
	s.provisionHook = func(point string) error {
		if point == "taxonomy-delete:article-enumerated" && !removed {
			removed = true
			_, e := s.SaveDraft(ctx, SaveDraftInput{ContentID: selected.ContentID, TypeID: selected.TypeID, EditorID: owner.ActorID, ExpectedVersion: selected.Version, Title: selected.Title, Slug: "removed", Body: []byte(`[]`), TermIDs: []uuid.UUID{}})
			return e
		}
		return nil
	}
	issued, e := s.CreatePersonalKey(ctx, owner, "taxonomy race", PersonalKeyPolicy{Capabilities: keyCapabilities([]string{"deleteTaxonomyTerm"}), ExpiresAt: time.Now().Add(time.Hour)})
	if e != nil {
		t.Fatal(e)
	}
	_, digest, e := ParsePersonalKeyCredential(issued.Credential)
	if e != nil {
		t.Fatal(e)
	}
	key := OperationAuthority{Kind: EditorialPersonalKey, SiteID: owner.SiteID, ActorID: owner.ActorID, ExpectedEpoch: owner.ExpectedEpoch, KeyID: issued.Key.ID, KeyVersion: issued.Key.Version, KeyDigest: digest, Operation: "deleteTaxonomyTerm"}
	result, err = s.DeleteOperationTaxonomyTerm(ctx, key, term.ID, "en", expected)
	s.provisionHook = nil
	var events int
	if e = s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM site_api_key_events WHERE site_id=? AND key_id=? AND action='operation_committed'"), s.id(owner.SiteID), s.id(issued.Key.ID)).Scan(&events); e != nil || events != 2 {
		t.Fatalf("no-op audit count=%d err=%v", events, e)
	}
	if err != nil || !result.Complete || result.Progress.Articles != 1 {
		t.Fatalf("membership race=%+v err=%v", result, err)
	}

}

type taxonomyDeleteAckConnector struct {
	driver.Connector
	commits *atomic.Int32
}
type taxonomyDeleteAckConn struct {
	driver.Conn
	commits *atomic.Int32
}
type taxonomyDeleteAckTx struct {
	driver.Tx
	commits *atomic.Int32
}

func (c taxonomyDeleteAckConnector) Connect(ctx context.Context) (driver.Conn, error) {
	v, e := c.Connector.Connect(ctx)
	if e != nil {
		return nil, e
	}
	return taxonomyDeleteAckConn{v, c.commits}, nil
}
func (c taxonomyDeleteAckConn) BeginTx(ctx context.Context, o driver.TxOptions) (driver.Tx, error) {
	v, e := c.Conn.(driver.ConnBeginTx).BeginTx(ctx, o)
	if e != nil {
		return nil, e
	}
	return taxonomyDeleteAckTx{v, c.commits}, nil
}
func (t taxonomyDeleteAckTx) Commit() error {
	if err := t.Tx.Commit(); err != nil {
		return err
	}
	if t.commits.Add(1) == 2 {
		return navigationCommitAckLost
	}
	return nil
}
func TestTaxonomyDeleteUnknownCommit(t *testing.T) {
	ctx, s, engine, dsn := contractStore(t, false)
	owner, term, articles := taxonomyDeleteFixture(t, s)
	connector, err := s.db.Driver().(driver.DriverContext).OpenConnector(dsn)
	if err != nil {
		t.Fatal(err)
	}
	var commits atomic.Int32
	db := sql.OpenDB(taxonomyDeleteAckConnector{connector, &commits})
	wrapped, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err = wrapped.db.Close(); err != nil {
		t.Fatal(err)
	}
	wrapped.db = db
	defer wrapped.Close()
	result, err := wrapped.DeleteOperationTaxonomyTerm(ctx, OperationAuthority(owner), term.ID, "en", TaxonomyTermSnapshot{Label: term.Label, Slug: term.Slug})
	if !errors.Is(err, ErrWriteOutcomeUnknown) || !result.Unknown || result.Progress.Articles != 0 || commits.Load() != 2 {
		t.Fatalf("unknown=%+v commits=%d err=%v", result, commits.Load(), err)
	}
	changed := 0
	for _, article := range articles {
		status, err := s.ContentStatus(ctx, owner.SiteID, article.ContentID)
		if err != nil {
			t.Fatal(err)
		}
		if status.DraftRevision == 2 {
			changed++
		}
	}
	if changed != 1 {
		t.Fatalf("ambiguous commit changed %d articles", changed)
	}
}
