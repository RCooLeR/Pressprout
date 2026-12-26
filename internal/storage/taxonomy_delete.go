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
	Articles int64 `json:"articles"`
	// Menus counts menus in the locale that still link to the term's archive.
	Menus int64 `json:"menus"`
}

func (e *TaxonomyTermInUse) Error() string { return "taxonomy term in use" }
func (e *TaxonomyTermInUse) Unwrap() error { return ErrConflict }

// TaxonomyTermUsage counts what deleting one localization of a term changes.
type TaxonomyTermUsage struct {
	Revision string `json:"revision"`
	// Articles counts articles in the locale whose current draft, published,
	// or pending scheduled revision has the term.
	Articles int64 `json:"articles"`
	// Published counts the articles among them whose live revision has the
	// term, so the public article changes.
	Published int64 `json:"published"`
	// Menus counts menus in the locale that link to the term's archive.
	Menus int64 `json:"menus"`
	// MenuItems counts the entries that link to it in those menus.
	MenuItems int64 `json:"menu_items"`
	// Schedules counts pending scheduled publications that get a new version:
	// their revision has the term, or they expect a live revision that has it.
	Schedules int64 `json:"schedules"`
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
	// Schedules counts the pending scheduled publications rewritten without the
	// term (a new version of each schedule), so they still run when due.
	Schedules int64 `json:"schedules"`
}

// termArticlesSQL selects the articles in a locale whose draft, live revision
// or pending scheduled revision has the term.
const termArticlesSQL = `SELECT DISTINCT c.content_id` + termArticlesFrom

const termArticlesFrom = ` FROM term_assignments a
	JOIN content_items c ON c.site_id=a.site_id AND c.content_id=a.content_id
	LEFT JOIN published_items p ON p.site_id=c.site_id AND p.content_id=c.content_id
	LEFT JOIN publication_schedules s ON s.site_id=c.site_id AND s.content_id=c.content_id AND s.state='pending' AND s.action<>'withdraw'
	WHERE a.site_id=? AND a.term_id=? AND c.locale=? AND (a.revision=c.draft_revision OR a.revision=p.revision OR a.revision=s.revision)`

// termSchedulesSQL counts the pending schedules a deletion rewrites: their
// revision has the term, or they expect the live edition and it has the term.
const termSchedulesSQL = `SELECT COUNT(*) FROM publication_schedules s
	JOIN content_items c ON c.site_id=s.site_id AND c.content_id=s.content_id
	LEFT JOIN published_items p ON p.site_id=s.site_id AND p.content_id=s.content_id
	WHERE s.site_id=? AND s.state='pending' AND c.locale=? AND (
		(s.action<>'withdraw' AND EXISTS (SELECT 1 FROM term_assignments a WHERE a.content_id=s.content_id AND a.revision=s.revision AND a.term_id=?))
		OR ((s.action<>'publish' OR s.campaign_launch) AND EXISTS (
			SELECT 1 FROM term_assignments a WHERE a.content_id=p.content_id AND a.revision=p.revision AND a.term_id=?)))`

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
	articles, menus, revision, items, err := s.tagUse(ctx, s.db, site, termID, locale)
	if err != nil {
		return usage, err
	}
	usage.Revision, usage.Articles = revision, int64(len(articles))
	usage.MenuItems, usage.Menus = items, int64(len(menus))
	if err := s.db.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM published_items p
		JOIN term_assignments a ON a.content_id=p.content_id AND a.revision=p.revision AND a.site_id=p.site_id
		WHERE p.site_id=? AND p.locale=? AND a.term_id=?`), s.id(site), locale, s.id(termID)).Scan(&usage.Published); err != nil {
		return usage, err
	}
	if err := s.db.QueryRowContext(ctx, s.bind(termSchedulesSQL), s.id(site), locale, s.id(termID), s.id(termID)).Scan(&usage.Schedules); err != nil {
		return usage, err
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
			removal, err := s.removeTermFromArticle(ctx, site, actor, id, termID)
			switch {
			case err == nil:
				if !removal.changed {
					continue
				}
				result.Articles++
				if removal.published {
					result.Published++
				}
				if removal.scheduled {
					result.Schedules++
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
		return s.deleteTaxonomyLocalizationTx(ctx, tx, site, actor, termID, locale, &result)
	})
	if err != nil {
		result.MenuItems, result.Menus = 0, 0
		return result, err
	}
	return result, nil
}

func (s *Store) deleteTaxonomyLocalizationTx(ctx context.Context, tx *sql.Tx, site, actor, termID uuid.UUID, locale string, result *TaxonomyTermDeletion) error {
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
	if err := s.advanceDependency(ctx, tx, site, articleTermsScope, locale); err != nil {
		return err
	}
	var remaining bool
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM taxonomy_localizations WHERE site_id=? AND term_id=?)`),
		s.id(site), s.id(termID)).Scan(&remaining); err != nil || remaining {
		return err
	}
	return s.retireTaxonomyTerm(ctx, tx, site, termID)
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

// termRemoval reports what removing a term from one article changed.
type termRemoval struct {
	// published reports a replaced live revision, scheduled a rewritten schedule.
	published, scheduled, changed bool
}

// removeTermFromArticle writes new revisions of one article without the term
// and reports whether its live revision was replaced. The draft stays the
// newest revision, so a live revision copy comes first:
//
//   - draft has the term, nothing live has it: a draft copy;
//   - the live revision is the draft: one copy, which becomes both;
//   - the live revision is older than the draft: a live copy, published at
//     its address and visibility, then a draft copy.
//
// A pending scheduled publication gets a new version too: a scheduled
// revision with the term is replaced by its copy without it (made before the
// draft copy when it is neither the draft nor the live revision), and a
// schedule that expects the live edition expects its replacement. So the
// schedule still runs when due instead of failing on a changed edition.
func (s *Store) removeTermFromArticle(ctx context.Context, site, actor, contentID, termID uuid.UUID) (termRemoval, error) {
	var removal termRemoval
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		return s.rewriteArticleTermTx(ctx, tx, site, actor, contentID, termID, uuid.Nil, &removal)
	})
	return removal, err
}

func (s *Store) rewriteArticleTermTx(ctx context.Context, tx *sql.Tx, site, actor, contentID, termID, destination uuid.UUID, removal *termRemoval) error {
	*removal = termRemoval{}
	// The scheduler locks a schedule before its article; so does this.
	schedule, err := s.scheduleBase(ctx, tx, site, contentID)
	if err != nil {
		return err
	}
	pending := schedule.ID != uuid.Nil && schedule.State == "pending"
	change := PublicationChange{SiteID: site, ContentID: contentID, ActorID: actor}
	t, err := s.lockPublicationVersion(ctx, tx, change, true)
	if err != nil {
		return err
	}
	before := liveEdition{contentGeneration: t.generation - 1}
	var live struct {
		revision         int64
		host             uuid.UUID
		path, visibility string
	}
	err = tx.QueryRowContext(ctx, s.bind(`SELECT revision,host_id,canonical_path,visibility,publication_generation FROM published_items WHERE site_id=? AND content_id=?`),
		s.id(site), s.id(contentID)).Scan(&live.revision, &live.host, &live.path, &live.visibility, &before.generation)
	before.revision = live.revision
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
	scheduledHas := false
	if pending && schedule.Action != "withdraw" {
		if scheduledHas, err = has(schedule.Revision); err != nil {
			return err
		}
	}
	if !draftHas && !liveHas && !scheduledHas {
		return nil
	}
	removal.changed = true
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
		removal.published = true
		return nil
	}
	copies := map[int64]int64{}
	if liveHas && live.revision != t.draftRevision {
		next++
		if err := s.copyRevisionChangingTerm(ctx, tx, site, contentID, live.revision, next, actor, termID, destination, when); err != nil {
			return err
		}
		copies[live.revision] = next
		if err := publish(next); err != nil {
			return err
		}
	}
	if _, copied := copies[schedule.Revision]; scheduledHas && !copied && schedule.Revision != t.draftRevision {
		next++
		if err := s.copyRevisionChangingTerm(ctx, tx, site, contentID, schedule.Revision, next, actor, termID, destination, when); err != nil {
			return err
		}
		copies[schedule.Revision] = next
	}
	next++
	if err := s.copyRevisionChangingTerm(ctx, tx, site, contentID, t.draftRevision, next, actor, termID, destination, when); err != nil {
		return err
	}
	copies[t.draftRevision] = next
	if _, err := tx.ExecContext(ctx, s.bind(`UPDATE content_items SET draft_revision=?,concurrency_version=concurrency_version+1
			WHERE site_id=? AND content_id=?`), next, s.id(site), s.id(contentID)); err != nil {
		return err
	}
	var title string
	var body, rawFields []byte
	var version int64
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT a.title,a.body,a.fields,i.concurrency_version FROM article_revisions a
			JOIN content_items i ON i.content_id=a.content_id WHERE a.content_id=? AND a.revision=?`), s.id(contentID), next).
		Scan(&title, &body, &rawFields, &version); err != nil {
		return err
	}
	draftValues, err := decodeFieldValues(rawFields)
	if err != nil {
		return err
	}
	if err := s.writeDraftSearchDocument(ctx, tx, contentID, next, title, body, draftValues); err != nil {
		return err
	}
	if err := s.enqueueContentQuality(ctx, tx, site, contentID, next, version); err != nil {
		return err
	}
	if liveHas && live.revision == t.draftRevision {
		if err := publish(next); err != nil {
			return err
		}
	}
	if !pending {
		return nil
	}
	removal.scheduled, err = s.rewriteTermSchedule(ctx, tx, &schedule, copies, scheduledHas, removal.published, before)
	return err
}

// liveEdition is an article's publication state before a term was removed.
type liveEdition struct{ revision, generation, contentGeneration int64 }

// rewriteTermSchedule writes a new version of a pending schedule after its
// article lost a term: the scheduled revision moves to its copy without the
// term, and an expected live edition that was replaced moves to its
// replacement. A schedule that did not match the old edition stays as it was.
func (s *Store) rewriteTermSchedule(ctx context.Context, tx *sql.Tx, p *PublicationSchedule, copies map[int64]int64, remap, republished bool,
	before liveEdition) (bool, error) {
	changed := false
	if next, ok := copies[p.Revision]; remap && ok {
		// The copy differs from the approved revision only by the term, so it
		// carries the approval and the review gate decides as it would have.
		if err := s.copyApprovedReview(ctx, tx, p.SiteID, p.ContentID, p.Revision, next); err != nil {
			return false, err
		}
		p.Revision, changed = next, true
	}
	if republished {
		var revision, generation, contentGeneration int64
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT p.revision,p.publication_generation,c.publication_generation FROM published_items p
			JOIN content_items c ON c.site_id=p.site_id AND c.content_id=p.content_id WHERE p.site_id=? AND p.content_id=?`),
			s.id(p.SiteID), s.id(p.ContentID)).Scan(&revision, &generation, &contentGeneration); err != nil {
			return false, err
		}
		switch {
		case (p.Action == "replace" || p.Action == "withdraw") && p.ExpectedPublicRevision == before.revision && p.ExpectedPublicationGeneration == before.generation:
			if p.Action == "withdraw" {
				p.Revision = revision
			}
			p.ExpectedPublicRevision, p.ExpectedPublicationGeneration, changed = revision, generation, true
		case p.Action == "publish" && p.campaignLaunch && p.ExpectedPublicationGeneration == before.contentGeneration:
			p.ExpectedPublicationGeneration, changed = contentGeneration, true
		}
	}
	if !changed {
		return false, nil
	}
	if p.Generation == int64(^uint64(0)>>1) {
		return false, ErrInvalid
	}
	p.Generation++
	// Only the revision and the expected edition change: the due time, zone,
	// actor, window and campaign stay as scheduled.
	_, err := tx.ExecContext(ctx, s.bind(`UPDATE publication_schedules SET revision=?,expected_public_revision=?,expected_publication_generation=?,generation=?
		WHERE schedule_id=?`), p.Revision, p.ExpectedPublicRevision, p.ExpectedPublicationGeneration, p.Generation, s.id(p.ID))
	return true, err
}

// copyApprovedReview gives a system copy of a revision the approval its
// source has, if any, with the same reviewer, decision and times.
func (s *Store) copyApprovedReview(ctx context.Context, tx *sql.Tx, site, contentID uuid.UUID, from, to int64) error {
	id, err := s.newID()
	if err != nil {
		return err
	}
	review, revision := "?", "?"
	if s.engine == PostgreSQL {
		review, revision = "?::uuid", "?::bigint"
	}
	_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO editorial_reviews
		(review_id,site_id,content_id,revision,requester_id,reviewer_id,state,version,request_note,decision_note,requested_at,decided_by,decided_at)
		SELECT `+review+`,site_id,content_id,`+revision+`,requester_id,reviewer_id,state,version,request_note,decision_note,requested_at,decided_by,decided_at
		FROM editorial_reviews WHERE site_id=? AND content_id=? AND revision=? AND state='approved'`), s.id(id), to, s.id(site), s.id(contentID), from)
	return err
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

// copyRevisionChangingTerm appends an exact copy of an immutable revision,
// written by the actor now, without one term assignment. The copy keeps the
// schema version, fields, body, featured image, attribution, media and
// article references and shared edition of its source, so it passes every
// check its source passed.
func (s *Store) copyRevisionChangingTerm(ctx context.Context, tx *sql.Tx, site, contentID uuid.UUID, from, to int64, actor, termID, destination uuid.UUID, when time.Time) error {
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
			if destination == uuid.Nil {
				query += ` AND term_id<>?`
				args = append(args, s.id(termID))
			} else {
				// The same revision may already carry both tags.
				target := "?"
				if s.engine == PostgreSQL {
					target = "?::uuid"
				}
				query = `INSERT INTO term_assignments(site_id,content_id,revision,term_id)
                    SELECT DISTINCT site_id,content_id,` + revision + `,CASE WHEN term_id=? THEN ` + target + ` ELSE term_id END
                    FROM term_assignments WHERE content_id=? AND revision=?`
				args = []any{to, s.id(termID), s.id(destination), s.id(contentID), from}
			}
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
