package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestCollectionQueryGatesCanonicalOwnershipBeforeLimit(t *testing.T) {
	site, host := uuid.New(), uuid.New()
	store := &Store{engine: PostgreSQL}
	store.db = sql.OpenDB(&hydrationConnector{query: func(query string, args []driver.NamedValue) (driver.Rows, error) {
		want := []any{site.String(), "uk", host.String(), int64(21)}
		if len(args) != len(want) {
			t.Errorf("unexpected bindings %+v", args)
			return &archiveProjectionRows{}, nil
		}
		for i, value := range want {
			if args[i].Value != value {
				t.Errorf("binding %d was %v, want %v", i, args[i].Value, value)
			}
		}
		limit := strings.Index(query, " ORDER BY p.published_at DESC")
		for _, gate := range []string{"p.host_id=$3", "p.visibility='public'", "r.host_id=p.host_id",
			"r.content_id=p.content_id", "r.normalized_path=p.canonical_path", "r.kind='canonical'", "a.revision=p.revision"} {
			index := strings.Index(query, gate)
			if index < 0 || index >= limit {
				t.Errorf("missing collection gate %q before LIMIT", gate)
			}
		}
		if strings.Contains(query, "a.body") || strings.Contains(query, "noindex") {
			t.Error("collection should select only public metadata; noindex applies to search discovery")
		}
		return &archiveProjectionRows{}, nil
	}})
	defer store.db.Close()
	if _, err := store.ListPublished(context.Background(), ArchiveQuery{SiteID: site, HostID: host, Locale: "uk", Limit: 21}); err != nil {
		t.Fatal(err)
	}
}

type archiveTypeRows struct{ hydrationRows }

func (*archiveTypeRows) Columns() []string {
	return []string{"type_id", "namespace", "api_key", "label"}
}

func TestTypedCollectionQueryKeepsScope(t *testing.T) {
	site, host, typ := uuid.New(), uuid.New(), uuid.New()
	s := &Store{engine: PostgreSQL}
	begins, calls := 0, 0
	s.db = sql.OpenDB(&hydrationConnector{
		begin: func(opts driver.TxOptions) {
			begins++
			if !opts.ReadOnly || opts.Isolation != driver.IsolationLevel(sql.LevelRepeatableRead) {
				t.Errorf("typed archive opts = %+v", opts)
			}
		},
		query: func(query string, args []driver.NamedValue) (driver.Rows, error) {
			calls++
			if calls == 1 {
				if !strings.Contains(query, "site_id=$1 AND namespace=$2 AND api_key=$3 AND provisioning_state='active'") ||
					len(args) != 3 || args[0].Value != site.String() || args[1].Value != "notes" || args[2].Value != "guide" {
					t.Errorf("registry lookup did not bind exact scope: %s %v", query, args)
				}
				return &archiveTypeRows{hydrationRows{values: [][]driver.Value{{typ.String(), "notes", "guide", "Guides"}}}}, nil
			}
			if !strings.Contains(query, "p.host_id=$3") || !strings.Contains(query, "p.type_id=$4 ORDER BY") ||
				len(args) != 5 || args[0].Value != site.String() || args[1].Value != "uk" ||
				args[2].Value != host.String() || args[3].Value != typ.String() || args[4].Value != int64(21) {
				t.Errorf("projection lookup did not bind type and host scope: %s %v", query, args)
			}
			return &archiveProjectionRows{}, nil
		},
	})
	defer s.db.Close()
	label, items, err := s.ListPublishedType(context.Background(), ArchiveQuery{SiteID: site, HostID: host, Locale: "uk", Limit: 21}, "notes", "guide")
	if !errors.Is(err, ErrNotFound) || label != "" || len(items) != 0 || calls != 2 || begins != 1 {
		t.Fatalf("a type without public items yielded %q %+v %v in %d transactions and %d calls", label, items, err, begins, calls)
	}
}

func TestPublicCollectionContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	if err := store.ProvisionType(ctx, TypeDefinition{
		SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "article", Label: "Collection article",
	}); err != nil {
		t.Fatal(err)
	}
	create := func(locale, slug, body string) uuid.UUID {
		t.Helper()
		item, err := store.CreateDraft(ctx, CreateDraftInput{
			SiteID: contractSite, TypeID: contractType, OwnerID: contractActor, EditorID: contractActor,
			Locale: locale, Slug: slug, Title: slug, Body: []byte(body),
		})
		if err != nil {
			t.Fatal(err)
		}
		return item.ContentID
	}
	publish := func(id, host uuid.UUID, path, visibility string, version int64) {
		t.Helper()
		if _, err := store.Publish(ctx, PublishInput{
			PublicationChange: PublicationChange{SiteID: contractSite, ContentID: id, ActorID: contractActor, ExpectedVersion: version},
			HostID:            host, Path: path, Revision: 1, Visibility: visibility,
		}); err != nil {
			t.Fatal(err)
		}
	}
	noindex := create("en", "guide", `{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"noindex":true}}`)
	publish(noindex, contractHost, "/en/guide", "public", 1)
	publish(create("uk", "other-language", "[]"), contractHost, "/uk/other-language", "public", 1)
	publish(create("en", "other-host", "[]"), uuid.New(), "/en/other-host", "public", 1)
	publish(create("en", "private", "[]"), contractHost, "/en/private", "private", 1)
	create("en", "draft", "[]")
	q := ArchiveQuery{SiteID: contractSite, HostID: contractHost, Locale: "en", Limit: 21}
	label, typed, err := store.ListPublishedType(ctx, q, "contract", "article")
	if err != nil || label != "Collection article" || len(typed) != 1 || typed[0].ContentID != noindex {
		t.Fatalf("typed public archive visited the wrong selection: %q %+v %v", label, typed, err)
	}
	exhausted := q
	exhausted.After = &ArchiveCursor{PublishedAt: typed[0].PublishedAt, ContentID: typed[0].ContentID}
	if label, tail, err := store.ListPublishedType(ctx, exhausted, "contract", "article"); err != nil || label == "" || len(tail) != 0 {
		t.Fatalf("valid exhausted selection returned %q %+v %v", label, tail, err)
	}
	for _, scoped := range []ArchiveQuery{
		{SiteID: uuid.New(), HostID: contractHost, Locale: "en"},
		{SiteID: contractSite, HostID: uuid.New(), Locale: "en"},
		{SiteID: contractSite, HostID: contractHost, Locale: "fr"},
	} {
		if label, rows, err := store.ListPublishedType(ctx, scoped, "contract", "article"); !errors.Is(err, ErrNotFound) || label != "" || len(rows) != 0 {
			t.Fatalf("typed archive exposed another site, host or locale: %q %+v %v", label, rows, err)
		}
	}
	assertPath := func(path string) {
		t.Helper()
		rows, err := store.ListPublished(ctx, q)
		if err != nil || len(rows) != 1 || rows[0].Path != path {
			t.Fatalf("expected just %q, got %+v, %v", path, rows, err)
		}
	}
	assertPath("/en/guide")
	sitemap, err := store.SitemapEntries(ctx, contractSite, contractHost, uuid.Nil, uuid.Nil)
	if err != nil || len(sitemap) != 1 || sitemap[0].Path != "/uk/other-language" {
		t.Fatalf("sitemap should omit the public noindex page: %+v, %v", sitemap, err)
	}
	publish(noindex, contractHost, "/en/moved", "public", 2)
	assertPath("/en/moved")
	if err := store.Unpublish(ctx, PublicationChange{SiteID: contractSite, ActorID: contractActor, ContentID: noindex, ExpectedVersion: 3}); err != nil {
		t.Fatal(err)
	}
	if rows, err := store.ListPublished(ctx, q); err != nil || len(rows) != 0 {
		t.Fatalf("withdrawn article remained in collection: %+v, %v", rows, err)
	}
	if label, rows, err := store.ListPublishedType(ctx, q, "contract", "article"); !errors.Is(err, ErrNotFound) || label != "" || len(rows) != 0 {
		t.Fatalf("withdrawal left a visible archive for a private and draft-only scope: %q %+v %v", label, rows, err)
	}
}
