package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

const (
	scaleBlogPath       = "/en/fixture-blog"
	minStickyScalePosts = 64
	stickyScalePageSize = 5
	scalePinInterval    = 200
)

func scaleFixtureType(index, types int) (namespace, key string) {
	switch index {
	case types - 2:
		return "core", "page"
	case types - 1:
		return "core", "post"
	default:
		return "scale", fmt.Sprintf("type-%03d", index)
	}
}

func scaleFixturePath(typeIndex, itemIndex int) string {
	return fmt.Sprintf("/fixture-%d-%d", typeIndex, itemIndex)
}

func scaleRevisionSticky(itemIndex, revision int) bool {
	switch itemIndex % scalePinInterval {
	case 20:
		return revision == 1 // A saved draft removes the selected pin.
	case 21, 22, 23, 29:
		return true // Item 29 is private and never projects a public pin.
	case 26:
		return revision > 1 // A saved draft adds a pin to an ordinary Post.
	default:
		return false
	}
}

func verifyScaleStickyArchives(t *testing.T, ctx context.Context, s *Store, site, host, postType uuid.UUID, typeIndex, count int, measure bool) {
	t.Helper()
	type readArchive func(context.Context, *ArchiveCursor) ([]PublishedItem, error)
	readMixed := func(ctx context.Context, after *ArchiveCursor) ([]PublishedItem, error) {
		return s.ListPublished(ctx, ArchiveQuery{SiteID: site, HostID: host, Locale: "en", StickyFirst: true, Limit: stickyScalePageSize + 1, After: after})
	}
	readPosts := func(ctx context.Context, after *ArchiveCursor) ([]PublishedItem, error) {
		page, err := s.ReadPostsPage(ctx, site, host, scaleBlogPath, after)
		return page.Items, err
	}
	lookup := func(i int) PublishedItem {
		t.Helper()
		item, redirect, err := s.ResolvePublic(ctx, site, host, scaleFixturePath(typeIndex, i))
		if err != nil || redirect {
			t.Fatalf("resolve scale post %d: redirect=%t err=%v", i, redirect, err)
		}
		return item
	}
	newCursor := func(item PublishedItem, sticky bool) *ArchiveCursor {
		return &ArchiveCursor{ContentID: item.ContentID, PublishedAt: item.PublishedAt, Sticky: sticky}
	}

	first, second := lookup(20), lookup(22)
	if bytes.Compare(first.ContentID[:], second.ContentID[:]) < 0 {
		first, second = second, first
	}
	if !first.PublishedAt.Equal(second.PublishedAt) || first.Revision != 1 || second.Revision != 1 {
		t.Fatal("expected two pinned publications with the same timestamp")
	}
	base := (count - 21) / scalePinInterval * scalePinInterval
	last := second
	if base > 0 {
		last = lookup(base + 20)
		if base+22 < count {
			tied := lookup(base + 22)
			if bytes.Compare(tied.ContentID[:], last.ContentID[:]) < 0 {
				last = tied
			}
		}
	}
	deepIndex := count * 3 / 4
	deepIndex -= deepIndex % 2
	if scaleRevisionSticky(deepIndex, 1) {
		deepIndex += 4
	}
	deep := lookup(deepIndex)
	nextIndex := deepIndex + 2
	for scaleRevisionSticky(nextIndex, 1) {
		nextIndex += 2
	}
	for _, example := range []struct {
		index      int
		publicPin  bool
		workingPin bool
	}{{20, true, false}, {26, false, true}} {
		published := lookup(example.index)
		status, err := s.ContentStatus(ctx, site, published.ContentID)
		if err != nil || status.DraftRevision <= published.Revision {
			t.Fatalf("scale post %d lost its working revision: %+v (%v)", example.index, status, err)
		}
		for _, edition := range []struct {
			revision int64
			sticky   bool
		}{{published.Revision, example.publicPin}, {status.DraftRevision, example.workingPin}} {
			snapshot, err := s.GetRevision(ctx, published.ContentID, postType, edition.revision)
			if err != nil {
				t.Fatal(err)
			}
			sticky, err := content.ArticleSticky(snapshot.Body)
			if err != nil || sticky != edition.sticky {
				t.Fatalf("scale post %d revision %d pin=%t want=%t (%v)", example.index, edition.revision, sticky, edition.sticky, err)
			}
		}
	}
	for _, archive := range []struct {
		name string
		kind uuid.UUID
		read readArchive
	}{{"sticky_mixed_archive", uuid.Nil, readMixed}, {"sticky_typed_blog", postType, readPosts}} {
		for _, probe := range []struct {
			name  string
			after *ArchiveCursor
			first []uuid.UUID
		}{
			{"first", nil, []uuid.UUID{first.ContentID, second.ContentID}},
			{"tied_pin", newCursor(first, true), []uuid.UUID{second.ContentID}},
			{"past_last_pin", newCursor(last, true), nil},
			{"deep_ordinary", newCursor(deep, false), nil},
		} {
			items, err := archive.read(ctx, probe.after)
			if err != nil || len(items) != stickyScalePageSize+1 {
				t.Fatalf("%s %s got %d rows (%v)", archive.name, probe.name, len(items), err)
			}
			if archive.kind != uuid.Nil {
				switch probe.name {
				case "past_last_pin":
					if items[0].Path != scaleFixturePath(typeIndex, 0) {
						t.Fatalf("typed blog lost its newest ordinary Post: %+v", items[0])
					}
				case "deep_ordinary":
					if items[0].Path != scaleFixturePath(typeIndex, nextIndex) {
						t.Fatalf("typed blog skipped its next ordinary Post: %+v", items[0])
					}
				}
			}
			containsAnotherType := false
			for i, item := range items {
				containsAnotherType = containsAnotherType || item.TypeID != postType
				if (archive.kind != uuid.Nil && item.TypeID != postType) || item.Locale != "en" ||
					item.HostID != host || (item.TypeID == postType && item.Revision != 1) {
					t.Fatalf("%s %s selected out-of-scope item: %+v", archive.name, probe.name, item)
				}
				if i < len(probe.first) && (item.ContentID != probe.first[i] || !item.Sticky) {
					t.Fatalf("%s %s lost the tied pin at position %d: %+v", archive.name, probe.name, i, item)
				}
				if len(probe.first) == 0 && item.Sticky {
					t.Fatalf("%s %s returned to the sticky phase: %+v", archive.name, probe.name, item)
				}
				previous := probe.after
				if i > 0 {
					previous = newCursor(items[i-1], items[i-1].Sticky)
				}
				if previous != nil && !scaleArchiveFollows(item, previous) {
					t.Fatalf("%s %s item is out of cursor order: %+v follows %+v", archive.name, probe.name, item, previous)
				}
			}
			if archive.kind == uuid.Nil && len(probe.first) == 0 && !containsAnotherType {
				t.Fatalf("mixed %s lost its other ordinary content types", probe.name)
			}
			if measure {
				name := archive.name + "_" + probe.name
				scaleMeasure(t, "production/"+name, func() (int, error) {
					rows, err := archive.read(ctx, probe.after)
					return len(rows), err
				})
				trace := diagnostics.NewStore(1, time.Minute)
				probeCtx, capture := trace.Begin(ctx, site, "GET", scaleBlogPath)
				if _, err := archive.read(probeCtx, probe.after); err != nil {
					t.Fatal(err)
				}
				trace.Finish(capture)
				q := ArchiveQuery{SiteID: site, HostID: host, TypeID: archive.kind, Locale: "en", StickyFirst: true,
					After: probe.after, Limit: stickyScalePageSize + 1}
				scaleStickyArchivePlan(t, ctx, s, q, name, trace.Latest(site, 1))
			}
		}
	}
}

// EXPLAIN runs the unhinted listing SQL with the same bind values as the
// measured request. Its fingerprint must match the statement the API ran.
func scaleStickyArchivePlan(t *testing.T, ctx context.Context, s *Store, q ArchiveQuery, name string, traces []diagnostics.Trace) {
	t.Helper()
	query := archiveColumnsSQL + ",p.sticky" + s.archiveOrderedSource(q) + archiveHostSQL
	args := []any{s.id(q.SiteID), q.Locale, s.id(q.HostID)}
	if q.TypeID != uuid.Nil {
		query += " AND p.type_id=?"
		args = append(args, s.id(q.TypeID))
	}
	if after := q.After; after != nil {
		id := s.id(after.ContentID)
		switch {
		case s.engine == PostgreSQL && after.Sticky:
			query += " AND (p.sticky,p.published_at,p.content_id)<(TRUE,?,?)"
			args = append(args, after.PublishedAt, id)
		case s.engine == PostgreSQL:
			query += " AND p.sticky=FALSE AND (p.published_at,p.content_id)<(?,?)"
			args = append(args, after.PublishedAt, id)
		case after.Sticky:
			query += " AND (p.sticky=FALSE OR (p.sticky=TRUE AND (p.published_at<? OR (p.published_at=? AND p.content_id<?))))"
			args = append(args, after.PublishedAt, after.PublishedAt, id)
		default:
			query += " AND p.sticky=FALSE AND (p.published_at<? OR (p.published_at=? AND p.content_id<?))"
			args = append(args, after.PublishedAt, after.PublishedAt, id)
		}
	}
	query += stickyArchiveOrderSQL
	args = append(args, q.Limit)
	hash := sha256.Sum256([]byte(query))
	fingerprint := fmt.Sprintf("%x", hash[:12])
	if len(traces) != 1 || !slices.ContainsFunc(traces[0].Operations, func(operation diagnostics.Operation) bool {
		return operation.Name == "public_archive_listing" && operation.Fingerprint == fingerprint
	}) {
		t.Fatalf("plan SQL for %s differs from the production listing statement", name)
	}
	explain := "EXPLAIN ANALYZE "
	switch s.engine {
	case PostgreSQL:
		explain = "EXPLAIN (ANALYZE, BUFFERS) "
	case MariaDB:
		explain = "ANALYZE FORMAT=JSON "
	}
	rows, err := s.db.QueryContext(ctx, s.bind(explain+query), args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var plan string
		if err := rows.Scan(&plan); err != nil {
			t.Fatal(err)
		}
		t.Logf("sticky archive plan probe=%s fingerprint=%s: %s", name, fingerprint, plan)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}

func scaleArchiveFollows(item PublishedItem, previous *ArchiveCursor) bool {
	if previous.Sticky != item.Sticky {
		return previous.Sticky
	}
	return item.PublishedAt.Before(previous.PublishedAt) ||
		item.PublishedAt.Equal(previous.PublishedAt) && bytes.Compare(item.ContentID[:], previous.ContentID[:]) < 0
}
