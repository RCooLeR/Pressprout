package storage

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestPostsPageArchivePlan(t *testing.T) {
	ctx, store, engine, _ := contractStore(t, false)
	site, host, otherHost, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	number, container, year := uuid.New(), uuid.New(), uuid.New()
	fields := []FieldDefinition{
		{ID: number, Key: "number", Kind: "integer", Filterable: true},
		{ID: container, Key: "rows", Kind: "container", Layout: "repeater"},
		{ID: year, ParentID: container, Key: "year", Kind: "integer", Filterable: true},
	}
	posts := TypeDefinition{SiteID: site, TypeID: uuid.New(), Namespace: "core", Key: "post", Label: "Post", Fields: fields}
	pages := TypeDefinition{SiteID: site, TypeID: uuid.New(), Namespace: "core", Key: "page", Label: "Page", Fields: fields}
	for _, definition := range []TypeDefinition{posts, pages} {
		if err := store.ProvisionType(ctx, definition); err != nil {
			t.Fatal(err)
		}
	}
	scaleLoadType(t, ctx, store, pages, 1400, 0, actor, host, number, container, year, coreSchemaVersion)
	scaleLoadType(t, ctx, store, posts, 80, 1, actor, host, number, container, year, coreSchemaVersion)
	scaleLoadType(t, ctx, store, posts, 1600, 2, actor, otherHost, number, container, year, coreSchemaVersion)
	scaleAnalyze(t, ctx, store)
	t.Log("3,080 retained editions across two hosts and two locales. Requested host has 1,400 Pages and 80 Posts across both locales, including 32 public Ukrainian Posts. Other host has 1,600 Posts. Display size 5 and SQL take 6.")
	q := ArchiveQuery{SiteID: site, HostID: host, TypeID: posts.TypeID, Locale: "uk", Limit: 6}
	current, err := store.ListPublished(ctx, q)
	if err != nil || len(current) != 6 {
		t.Fatalf("expected first six public posts, got %d (%v)", len(current), err)
	}
	cursor := current[4]
	explain := "EXPLAIN ANALYZE "
	if engine == PostgreSQL {
		explain = "EXPLAIN (ANALYZE) "
	} else if engine == MariaDB {
		explain = "ANALYZE FORMAT=JSON "
	}
	for _, after := range []bool{false, true} {
		query := archiveColumnsSQL + store.archiveOrderedSource(q) + archiveHostSQL + " AND p.type_id=?"
		args := []any{store.id(site), q.Locale, store.id(host), store.id(posts.TypeID)}
		if after {
			if engine == PostgreSQL {
				query += " AND (p.published_at,p.content_id)<(?,?)"
				args = append(args, cursor.PublishedAt, store.id(cursor.ContentID))
			} else {
				query += " AND (p.published_at<? OR (p.published_at=? AND p.content_id<?))"
				args = append(args, cursor.PublishedAt, cursor.PublishedAt, store.id(cursor.ContentID))
			}
		}
		rows, err := store.db.QueryContext(ctx, store.bind(explain+query+archiveOrderSQL), append(args, q.Limit)...)
		if err != nil {
			t.Fatal(err)
		}
		var plan strings.Builder
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			plan.WriteString(line)
			plan.WriteByte('\n')
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		if err := rows.Close(); err != nil {
			t.Fatal(err)
		}
		t.Logf("continuation=%t plan:\n%s", after, plan.String())
		// Identify the used index, not an unused possible key in MariaDB.
		if !regexp.MustCompile(`(?i)(using |"key"\s*:\s*")published_host_type_archive_idx`).MatchString(plan.String()) {
			t.Errorf("continuation=%t did not use the ordered typed host index", after)
		}
	}
	q.After = &ArchiveCursor{PublishedAt: cursor.PublishedAt, ContentID: cursor.ContentID}
	continued, err := store.ListPublished(ctx, q)
	if err != nil || len(continued) != 6 || continued[0].ContentID != current[5].ContentID {
		t.Fatalf("continuation did not return the expected posts: %d (%v)", len(continued), err)
	}
	t.Run("sticky", func(t *testing.T) {
		_, err := store.db.ExecContext(ctx, store.bind("UPDATE published_items SET sticky=TRUE WHERE site_id=? AND host_id=? AND locale=? AND visibility='public'"), store.id(site), store.id(host), q.Locale)
		if err != nil {
			t.Fatal(err)
		}
		scaleAnalyze(t, ctx, store)
		for _, shape := range []struct {
			typeID uuid.UUID
			index  string
		}{{uuid.Nil, "published_sticky_archive_idx"}, {posts.TypeID, "published_sticky_posts_idx"}} {
			query := archiveColumnsSQL + ",p.sticky" + archiveSourceSQL + archiveHostSQL
			args := []any{store.id(site), q.Locale, store.id(host)}
			if shape.typeID != uuid.Nil {
				query += " AND p.type_id=?"
				args = append(args, store.id(shape.typeID))
			}
			if engine == PostgreSQL {
				query += " AND (p.sticky,p.published_at,p.content_id)<(TRUE,?,?)"
				args = append(args, current[4].PublishedAt.Add(-15*time.Second), store.id(current[4].ContentID))
			} else {
				query += " AND (p.sticky=FALSE OR (p.sticky=TRUE AND (p.published_at<? OR (p.published_at=? AND p.content_id<?))))"
				instant := current[4].PublishedAt.Add(-15 * time.Second)
				args = append(args, instant, instant, store.id(current[4].ContentID))
			}
			rows, err := store.db.QueryContext(ctx, store.bind(explain+query+stickyArchiveOrderSQL), append(args, q.Limit)...)
			if err != nil {
				t.Fatal(err)
			}
			var plan strings.Builder
			for rows.Next() {
				var line string
				if err := rows.Scan(&line); err != nil {
					rows.Close()
					t.Fatal(err)
				}
				plan.WriteString(line)
				plan.WriteByte('\n')
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			if err := rows.Close(); err != nil {
				t.Fatal(err)
			}
			t.Logf("sticky continuation %s plan:\n%s", shape.index, plan.String())
			if !regexp.MustCompile(`(?i)(using |"key"\s*:\s*")` + shape.index).MatchString(plan.String()) {
				t.Errorf("sticky continuation did not use %s", shape.index)
			}
		}
	})
}
