package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// This in-process driver exercises the production batching and scanning path
// without external database access. Engine syntax is covered by DB contracts.
type hydrationConnector struct {
	begin func(driver.TxOptions)
	query func(string, []driver.NamedValue) (driver.Rows, error)
	exec  func(string, []driver.NamedValue) (driver.Result, error)
}

func (c *hydrationConnector) Connect(context.Context) (driver.Conn, error) {
	return &hydrationConnection{c}, nil
}
func (c *hydrationConnector) Driver() driver.Driver { return hydrationDriver{} }

type hydrationDriver struct{}

func (hydrationDriver) Open(string) (driver.Conn, error) { return nil, errors.New("use connector") }

type hydrationConnection struct{ connector *hydrationConnector }

func (*hydrationConnection) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("unexpected prepare")
}
func (*hydrationConnection) Close() error { return nil }
func (*hydrationConnection) Begin() (driver.Tx, error) {
	return hydrationTransaction{}, nil
}
func (c *hydrationConnection) BeginTx(_ context.Context, options driver.TxOptions) (driver.Tx, error) {
	if c.connector.begin != nil {
		c.connector.begin(options)
	}
	return hydrationTransaction{}, nil
}

type hydrationTransaction struct{}

func (hydrationTransaction) Commit() error   { return nil }
func (hydrationTransaction) Rollback() error { return nil }
func (c *hydrationConnection) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if c.connector.exec == nil {
		return nil, errors.New("unexpected write")
	}
	return c.connector.exec(query, args)
}
func (c *hydrationConnection) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	return c.connector.query(query, args)
}

type hydrationRows struct{ values [][]driver.Value }

func (*hydrationRows) Columns() []string {
	return []string{"content_id", "type_id", "site_id", "host_id", "locale", "title", "path", "revision", "generation", "published_at", "updated_at", "excerpt", "schema_version", "body"}
}
func (*hydrationRows) Close() error { return nil }
func (r *hydrationRows) Next(dest []driver.Value) error {
	if len(r.values) == 0 {
		return io.EOF
	}
	copy(dest, r.values[0])
	r.values = r.values[1:]
	return nil
}

func TestPublishedArticleHydrationBatchesAndPreservesSelectionOrder(t *testing.T) {
	for _, engine := range []Engine{PostgreSQL, MySQL, MariaDB} {
		t.Run(string(engine), func(t *testing.T) {
			site, typeA, typeB := uuid.New(), uuid.New(), uuid.New()
			a := PublishedItem{SiteID: site, TypeID: typeA, ContentID: uuid.New(), Revision: 3, Generation: 7, Title: "untrusted input"}
			b := PublishedItem{SiteID: site, TypeID: typeB, ContentID: uuid.New(), Revision: 4, Generation: 8}
			withheld := PublishedItem{SiteID: site, TypeID: typeA, ContentID: uuid.New(), Revision: 2, Generation: 6}
			published := time.Date(2009, 1, 1, 0, 0, 0, 0, time.UTC)
			updated := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			calls := 0
			s := &Store{engine: engine}
			connector := &hydrationConnector{query: func(query string, args []driver.NamedValue) (driver.Rows, error) {
				calls++
				for _, gate := range []string{"p.site_id=", "a.type_id=", "p.visibility='public'", "p.revision=a.revision", "p.publication_generation=", "t.provisioning_state='active'"} {
					if !strings.Contains(query, gate) {
						t.Fatalf("missing public gate %q: %s", gate, query)
					}
				}
				if len(args) != 13 {
					t.Fatalf("duplicate selections caused redundant fetch: %d args", len(args))
				}
				if engine == PostgreSQL && strings.Contains(query, "?") {
					t.Fatal("unbound PostgreSQL placeholders")
				}
				id := func(value uuid.UUID) driver.Value {
					if engine == PostgreSQL {
						return value.String()
					}
					return value[:]
				}
				values := [][]driver.Value{}
				for _, item := range []PublishedItem{a, b} {
					values = append(values, []driver.Value{id(item.ContentID), id(item.TypeID), id(site), id(uuid.New()), "en", "database title", "/current", item.Revision, item.Generation, published, updated, "Selected excerpt", int64(1), []byte(`[{"kind":"text"}]`)})
				}
				if !strings.Contains(query, "FROM article_revisions") {
					t.Fatal("hydration must use shared immutable revisions")
				}
				return &hydrationRows{values: values}, nil
			}}
			s.db = sql.OpenDB(connector)
			defer s.db.Close()
			got, err := s.LoadPublishedArticles(context.Background(), site, []PublishedItem{b, a, withheld, a})
			if err != nil {
				t.Fatal(err)
			}
			if calls != 1 || len(got) != 3 || got[0].ContentID != b.ContentID || got[1].ContentID != a.ContentID || got[2].ContentID != a.ContentID {
				t.Fatalf("wrong batching/order/withholding: calls=%d rows=%+v", calls, got)
			}
			for _, row := range got {
				if row.Title != "database title" || row.Excerpt != "Selected excerpt" || row.Path != "/current" || string(row.Body) != `[{"kind":"text"}]` ||
					!row.PublishedAt.Equal(published) || !row.UpdatedAt.Equal(updated) {
					t.Fatalf("incorrect hydrated projection: %+v", row)
				}
			}
		})
	}
}

func TestPublishedArticleHydrationBoundsAndEmpty(t *testing.T) {
	s := &Store{}
	site := uuid.New()
	got, err := s.LoadPublishedArticles(context.Background(), site, nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("empty page queried database: %v", err)
	}
	for _, items := range [][]PublishedItem{make([]PublishedItem, 101), {{SiteID: uuid.New()}}, {{SiteID: site, TypeID: uuid.New(), ContentID: uuid.New(), Revision: 0, Generation: 1}}} {
		if _, err := s.LoadPublishedArticles(context.Background(), site, items); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid selection accepted: %v", err)
		}
	}
}

func TestPublishedArticleHydrationPreservesEvolvedSchemaVersion(t *testing.T) {
	site, typeID, contentID := uuid.New(), uuid.New(), uuid.New()
	published := time.Now()
	s := &Store{engine: PostgreSQL}
	s.db = sql.OpenDB(&hydrationConnector{query: func(string, []driver.NamedValue) (driver.Rows, error) {
		return &hydrationRows{values: [][]driver.Value{{contentID.String(), typeID.String(), site.String(), uuid.New().String(), "en", "title", "/", int64(1), int64(1), published, published, "", int64(2), []byte(`[]`)}}}, nil
	}})
	defer s.db.Close()
	articles, err := s.LoadPublishedArticles(context.Background(), site, []PublishedItem{{SiteID: site, TypeID: typeID, ContentID: contentID, Revision: 1, Generation: 1}})
	if err != nil || len(articles) != 1 || articles[0].SchemaVersion != 2 || string(articles[0].Body) != "[]" {
		t.Fatalf("evolved article hydration returned %+v, %v", articles, err)
	}
}
