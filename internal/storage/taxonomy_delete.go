package storage

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// TaxonomyTermInUse reports articles that still use a localization after its
// deletion tried to remove it from them, for example because a live article
// could not be republished. The localization stays until they are fixed.
type TaxonomyTermInUse struct {
	// Articles counts content items in the locale whose draft or published
	// revision still has the term.
	Articles int64
	// Menus counts menus in the locale that still link to the term's archive.
	Menus int64
}

func (e *TaxonomyTermInUse) Error() string { return "taxonomy term in use" }
func (e *TaxonomyTermInUse) Unwrap() error { return ErrConflict }

// TaxonomyTermUsage counts what deleting one localization of a term changes.
type TaxonomyTermUsage struct {
	// Articles counts articles in the locale whose current draft or published
	// revision has the term; each gets new revisions without it.
	Articles int64 `json:"articles"`
	// Published counts the articles among them whose live revision has the
	// term, so the public article changes.
	Published int64 `json:"published"`
	// Menus counts menus in the locale that link to the term's archive.
	Menus int64 `json:"menus"`
	// MenuItems counts the entries that link to it in those menus.
	MenuItems int64 `json:"menu_items"`
}

// TaxonomyTermDeletion reports what a deletion changed.
type TaxonomyTermDeletion struct {
	// Articles counts articles that got new revisions without the term.
	Articles int64 `json:"articles"`
	// Published counts the articles among them whose live revision was
	// replaced by a copy without the term.
	Published int64 `json:"published"`
	// MenuItems counts the menu entries removed, Menus the menus they were in.
	MenuItems int64 `json:"menu_items"`
	Menus     int64 `json:"menus"`
}

const termArticlesSQL = `SELECT DISTINCT c.content_id FROM term_assignments a
	JOIN content_items c ON c.site_id=a.site_id AND c.content_id=a.content_id
	LEFT JOIN published_items p ON p.site_id=c.site_id AND p.content_id=c.content_id
	WHERE a.site_id=? AND a.term_id=? AND c.locale=? AND (a.revision=c.draft_revision OR a.revision=p.revision)`

// TaxonomyTermUsage counts the articles and menu entries that deleting the
// localization would change, for the confirmation shown before deleting.
func (s *Store) TaxonomyTermUsage(ctx context.Context, site, termID uuid.UUID, locale string) (TaxonomyTermUsage, error) {
	if site == uuid.Nil || termID == uuid.Nil {
		return TaxonomyTermUsage{}, ErrInvalid
	}
	locale, err := normalizeLocale(locale)
	if err != nil {
		return TaxonomyTermUsage{}, err
	}
	var usage TaxonomyTermUsage
	var found int
	err = s.db.QueryRowContext(ctx, s.bind(`SELECT 1 FROM taxonomy_localizations WHERE site_id=? AND locale=? AND term_id=?`),
		s.id(site), locale, s.id(termID)).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return usage, ErrNotFound
	}
	if err != nil {
		return usage, err
	}
	if err := s.db.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM (`+termArticlesSQL+`) used`), s.id(site), s.id(termID), locale).
		Scan(&usage.Articles); err != nil {
		return usage, err
	}
	if err := s.db.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM published_items p
		JOIN term_assignments a ON a.content_id=p.content_id AND a.revision=p.revision AND a.site_id=p.site_id
		WHERE p.site_id=? AND p.locale=? AND a.term_id=?`), s.id(site), locale, s.id(termID)).Scan(&usage.Published); err != nil {
		return usage, err
	}
	menus, err := s.linkedNavigationMenus(ctx, s.db, site, "navigation_menu_term_targets", "term_id", termID, locale)
	if err != nil {
		return usage, err
	}
	usage.Menus = int64(len(menus))
	for _, ref := range menus {
		menu, err := s.readNavigationMenu(ctx, s.db, site, ref.locale, ref.key)
		if err != nil {
			return usage, err
		}
		usage.MenuItems += int64(countNavigationEntries(menu.Entries, termEntry(termID)))
	}
	return usage, nil
}

func termEntry(termID uuid.UUID) func(NavigationEntry) bool {
	return func(entry NavigationEntry) bool { return entry.TermID != nil && *entry.TermID == termID }
}

// DeleteTaxonomyLocalization deletes one locale of a term the way WordPress
// deletes a term. Every article in the locale whose current draft or live
// revision has the term gets new revisions without it: a copy of the draft,
// and for a live article a copy of the live revision that replaces it on the
// site. Earlier revisions keep the term in their history. Menu entries that
// link to the term's archive are removed with an audited menu version. Then
// the localization goes with its label, slug, description, archive addresses
// and term field editions. Deleting the last localization moves the term's
// children to its parent and removes the term when no revision names it.
//
// Articles are rewritten one transaction at a time, so a large vocabulary
// never holds one long lock. If an article cannot be rewritten (a live
// revision that no longer passes publication), the localization stays and
// TaxonomyTermInUse reports what still uses it; the result counts the
// articles already changed, and repeating the deletion continues.
func (s *Store) DeleteTaxonomyLocalization(ctx context.Context, site, actor, termID uuid.UUID, locale string) (TaxonomyTermDeletion, error) {
	var result TaxonomyTermDeletion
	if site == uuid.Nil || actor == uuid.Nil || termID == uuid.Nil {
		return result, ErrInvalid
	}
	locale, err := normalizeLocale(locale)
	if err != nil {
		return result, err
	}
	if _, err := s.TaxonomyTermUsage(ctx, site, termID, locale); err != nil {
		return result, err
	}
	failed := map[uuid.UUID]bool{}
	// A second pass picks up drafts that gained the term while the first ran.
	for pass := 0; pass < 2; pass++ {
		ids, err := s.termArticles(ctx, site, termID, locale)
		if err != nil {
			return result, err
		}
		changed := false
		for _, id := range ids {
			if failed[id] {
				continue
			}
			published, err := s.removeTermFromArticle(ctx, site, actor, id, termID)
			switch {
			case err == nil:
				result.Articles++
				if published {
					result.Published++
				}
				changed = true
			case errors.Is(err, ErrNotFound):
				// Purged meanwhile.
			case ctx.Err() != nil:
				return result, ctx.Err()
			case errors.Is(err, ErrInvalid), errors.Is(err, ErrConflict), errors.Is(err, ErrReviewRequired):
				failed[id] = true
			default:
				return result, err
			}
		}
		if !changed {
			break
		}
	}
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		if _, err := s.lockTaxonomyTerm(ctx, tx, site, termID); err != nil {
			return err
		}
		var found int
		err := tx.QueryRowContext(ctx, s.bind(`SELECT 1 FROM taxonomy_localizations WHERE site_id=? AND locale=? AND term_id=? FOR UPDATE`),
			s.id(site), locale, s.id(termID)).Scan(&found)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		// Revisions become current through content_items and published_items;
		// both writers lock the article, not the term. A draft written after
		// the passes above still names the term: refuse rather than delete a
		// localization a current revision depends on.
		var use TaxonomyTermInUse
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM (`+termArticlesSQL+`) used`), s.id(site), s.id(termID), locale).
			Scan(&use.Articles); err != nil {
			return err
		}
		if use.Articles > 0 {
			return &use
		}
		menus, err := s.linkedNavigationMenus(ctx, tx, site, "navigation_menu_term_targets", "term_id", termID, locale)
		if err != nil {
			return err
		}
		removed, err := s.removeNavigationTargets(ctx, tx, site, actor, menus, termEntry(termID))
		if err != nil {
			return err
		}
		result.MenuItems, result.Menus = int64(removed), int64(len(menus))
		for _, statement := range []string{
			`DELETE FROM taxonomy_field_editions WHERE site_id=? AND term_id=? AND locale=?`,
			`DELETE FROM taxonomy_slug_claims WHERE site_id=? AND term_id=? AND locale=?`,
			`DELETE FROM taxonomy_localizations WHERE site_id=? AND term_id=? AND locale=?`,
		} {
			if _, err := tx.ExecContext(ctx, s.bind(statement), s.id(site), s.id(termID), locale); err != nil {
				return err
			}
		}
		var remaining bool
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM taxonomy_localizations WHERE site_id=? AND term_id=?)`),
			s.id(site), s.id(termID)).Scan(&remaining); err != nil || remaining {
			return err
		}
		return s.retireTaxonomyTerm(ctx, tx, site, termID)
	})
	if err != nil {
		result.MenuItems, result.Menus = 0, 0
		return result, err
	}
	return result, nil
}

func (s *Store) termArticles(ctx context.Context, site, termID uuid.UUID, locale string) ([]uuid.UUID, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(termArticlesSQL+` ORDER BY c.content_id`), s.id(site), s.id(termID), locale)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// removeTermFromArticle writes new revisions of one article without the term
// and reports whether its live revision was replaced. The draft stays the
// newest revision, so a live revision copy comes first:
//
//   - draft has the term, nothing live has it: a draft copy;
//   - the live revision is the draft: one copy, which becomes both;
//   - the live revision is older than the draft: a live copy, published at
//     its address and visibility, then a draft copy.
func (s *Store) removeTermFromArticle(ctx context.Context, site, actor, contentID, termID uuid.UUID) (bool, error) {
	var published bool
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		published = false
		change := PublicationChange{SiteID: site, ContentID: contentID, ActorID: actor}
		t, err := s.lockPublicationVersion(ctx, tx, change, true)
		if err != nil {
			return err
		}
		var live struct {
			revision         int64
			host             uuid.UUID
			path, visibility string
		}
		err = tx.QueryRowContext(ctx, s.bind(`SELECT revision,host_id,canonical_path,visibility FROM published_items WHERE site_id=? AND content_id=?`),
			s.id(site), s.id(contentID)).Scan(&live.revision, &live.host, &live.path, &live.visibility)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		has := func(revision int64) (bool, error) {
			if revision < 1 {
				return false, nil
			}
			var found bool
			err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM term_assignments WHERE content_id=? AND revision=? AND term_id=?)`),
				s.id(contentID), revision, s.id(termID)).Scan(&found)
			return found, err
		}
		draftHas, err := has(t.draftRevision)
		if err != nil {
			return err
		}
		liveHas, err := has(live.revision)
		if err != nil {
			return err
		}
		if !draftHas && !liveHas {
			return nil
		}
		var next int64
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT COALESCE(MAX(revision),0) FROM article_revisions WHERE content_id=?`),
			s.id(contentID)).Scan(&next); err != nil {
			return err
		}
		if next == int64(^uint64(0)>>1)-1 {
			return ErrInvalid
		}
		when := s.now().UTC().Truncate(time.Microsecond)
		publish := func(revision int64) error {
			in := PublishInput{PublicationChange: t.PublicationChange, HostID: live.host, Revision: revision, Path: live.path, Visibility: live.visibility}
			path, err := normalizedPublishPath(in)
			if err != nil {
				return err
			}
			t.reviewedCopy = true
			var item PublishedItem
			var eventID uuid.UUID
			if err := s.publishLocked(ctx, tx, in, path, t, &item, &eventID); err != nil {
				return err
			}
			published = true
			return nil
		}
		if liveHas && live.revision != t.draftRevision {
			next++
			if err := s.copyRevisionWithoutTerm(ctx, tx, site, contentID, live.revision, next, actor, termID, when); err != nil {
				return err
			}
			if err := publish(next); err != nil {
				return err
			}
		}
		next++
		if err := s.copyRevisionWithoutTerm(ctx, tx, site, contentID, t.draftRevision, next, actor, termID, when); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`UPDATE content_items SET draft_revision=?,concurrency_version=concurrency_version+1
			WHERE site_id=? AND content_id=?`), next, s.id(site), s.id(contentID)); err != nil {
			return err
		}
		var title string
		var body []byte
		var version int64
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT a.title,a.body,i.concurrency_version FROM article_revisions a
			JOIN content_items i ON i.content_id=a.content_id WHERE a.content_id=? AND a.revision=?`), s.id(contentID), next).
			Scan(&title, &body, &version); err != nil {
			return err
		}
		if err := s.writeSearchDocument(ctx, tx, contentID, searchDraftScope, next, 0, title, body); err != nil {
			return err
		}
		if err := s.enqueueContentQuality(ctx, tx, site, contentID, next, version); err != nil {
			return err
		}
		if liveHas && live.revision == t.draftRevision {
			return publish(next)
		}
		return nil
	})
	return published, err
}

// revisionCopyTables lists the per-revision rows a draft save writes besides
// article_revisions itself; a copy duplicates them under the new revision.
var revisionCopyTables = []struct{ table, columns string }{
	{"wordpress_revision_attribution", "content_id,revision,author_id,source_published_at"},
	{"revision_inline_images", "content_id,revision,site_id,version_id,direct_reference"},
	{"revision_gallery_images", "content_id,revision,site_id,version_id,field_id"},
	{"revision_usage_sets", "site_id,content_id,revision,occurrence_count"},
	{"revision_reference_uses", "site_id,target_kind,target_id,content_id,revision,ordinal,occurrence_path,field_key,target_revision"},
	{"revision_shared_editions", "content_id,revision,edition_id"},
	{"term_assignments", "site_id,content_id,revision,term_id"},
}

// copyRevisionWithoutTerm appends an exact copy of an immutable revision,
// written by the actor now, without one term assignment. The copy keeps the
// schema version, fields, body, featured image, attribution, media and
// article references and shared edition of its source, so it passes every
// check its source passed.
func (s *Store) copyRevisionWithoutTerm(ctx context.Context, tx *sql.Tx, site, contentID uuid.UUID, from, to int64, actor, termID uuid.UUID, when time.Time) error {
	revision, editor, created := "?", "?", "?"
	if s.engine == PostgreSQL {
		revision, editor, created = "?::bigint", "?::uuid", "?::timestamptz"
	}
	result, err := tx.ExecContext(ctx, s.bind(`INSERT INTO article_revisions
		(content_id,revision,type_id,schema_version,title,slug,layout_key,body,fields,editor_id,created_at,featured_image_version_id,has_public_article_links,module_overrides)
		SELECT content_id,`+revision+`,type_id,schema_version,title,slug,layout_key,body,fields,`+editor+`,`+created+`,featured_image_version_id,has_public_article_links,module_overrides
		FROM article_revisions WHERE content_id=? AND revision=?`), to, s.id(actor), when, s.id(contentID), from)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		if err == nil {
			err = ErrNotFound
		}
		return err
	}
	for _, copy := range revisionCopyTables {
		selected := strings.Split(copy.columns, ",")
		for i, column := range selected {
			if column == "revision" {
				selected[i] = revision
			}
		}
		query := `INSERT INTO ` + copy.table + `(` + copy.columns + `) SELECT ` + strings.Join(selected, ",") + ` FROM ` + copy.table + ` WHERE content_id=? AND revision=?`
		args := []any{to, s.id(contentID), from}
		if copy.table == "term_assignments" {
			query += ` AND term_id<>?`
			args = append(args, s.id(termID))
		}
		if _, err := tx.ExecContext(ctx, s.bind(query), args...); err != nil {
			return err
		}
	}
	return nil
}

// localizedTerms splits term IDs into those with a localization in the
// locale and those without one, in their given order.
func (s *Store) localizedTerms(ctx context.Context, tx *sql.Tx, site uuid.UUID, locale string, ids []uuid.UUID) ([]uuid.UUID, []uuid.UUID, error) {
	if len(ids) == 0 {
		return ids, nil, nil
	}
	args := []any{s.id(site), locale}
	for _, id := range ids {
		args = append(args, s.id(id))
	}
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT term_id FROM taxonomy_localizations WHERE site_id=? AND locale=? AND term_id IN (`+
		strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`)`), args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	present := map[uuid.UUID]bool{}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, nil, err
		}
		present[id] = true
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	var kept, dropped []uuid.UUID
	for _, id := range ids {
		if present[id] {
			kept = append(kept, id)
		} else if !slices.Contains(dropped, id) {
			dropped = append(dropped, id)
		}
	}
	if kept == nil {
		kept = []uuid.UUID{}
	}
	return kept, dropped, nil
}

// retireTaxonomyTerm handles a locked term that lost its last localization.
func (s *Store) retireTaxonomyTerm(ctx context.Context, tx *sql.Tx, site, termID uuid.UUID) error {
	var parent uuid.NullUUID
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT parent_id FROM taxonomy_terms WHERE site_id=? AND term_id=?`),
		s.id(site), s.id(termID)).Scan(&parent); err != nil {
		return err
	}
	grandparent := uuid.Nil
	if parent.Valid {
		grandparent = parent.UUID
	}
	// Children move up one level, as in WordPress.
	if _, err := tx.ExecContext(ctx, s.bind(`UPDATE taxonomy_terms SET parent_id=? WHERE site_id=? AND parent_id=?`),
		s.nullableID(grandparent), s.id(site), s.id(termID)); err != nil {
		return err
	}
	var assigned bool
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM term_assignments WHERE site_id=? AND term_id=?)`),
		s.id(site), s.id(termID)).Scan(&assigned); err != nil {
		return err
	}
	if assigned {
		// Earlier revisions still name the term. It stays without a
		// localization, so no list, selector or archive shows it.
		_, err := tx.ExecContext(ctx, s.bind(`UPDATE taxonomy_terms SET parent_id=NULL WHERE site_id=? AND term_id=?`),
			s.id(site), s.id(termID))
		return err
	}
	_, err := tx.ExecContext(ctx, s.bind(`DELETE FROM taxonomy_terms WHERE site_id=? AND term_id=?`), s.id(site), s.id(termID))
	return err
}
