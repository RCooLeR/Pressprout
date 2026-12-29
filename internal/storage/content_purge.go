package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/pkg/extension"
)

// ErrContentNotTrashed refuses to purge an article that is not in Trash.
var ErrContentNotTrashed = errors.New("article is not in Trash")

// ContentPurgeBlocked refuses a purge that would break something still retained.
type ContentPurgeBlocked struct {
	// Sections counts other articles where any retained revision
	// depends on this section, including through an older pinned wrapper.
	Sections int64
	// LeasedDeliveries counts worker deliveries of this article's events that
	// a worker holds right now.
	LeasedDeliveries int64
}

func (e *ContentPurgeBlocked) Error() string { return "article purge blocked" }
func (e *ContentPurgeBlocked) Unwrap() error { return ErrConflict }

// PurgeContentInput names a trashed article, the operator and the version the
// operator read, like a Trash move.
type PurgeContentInput struct {
	SiteID          uuid.UUID `json:"site_id"`
	ContentID       uuid.UUID `json:"content_id"`
	ActorID         uuid.UUID `json:"actor_id"`
	ExpectedVersion int64     `json:"expected_version"`
}

// ContentPurge is the record kept after an article is deleted permanently. It
// says that the article existed, where it came from and who removed it, and
// holds no title, slug, body or field value.
type ContentPurge struct {
	ContentID             uuid.UUID             `json:"content_id"`
	TypeID                uuid.UUID             `json:"type_id"`
	Locale                string                `json:"locale"`
	TranslationGroupID    uuid.UUID             `json:"translation_group_id"`
	OwnerID               uuid.UUID             `json:"owner_id"`
	ActorID               uuid.UUID             `json:"actor_id"`
	Revisions             int64                 `json:"revisions"`
	PublicationGeneration int64                 `json:"publication_generation"`
	AuditEntries          int64                 `json:"audit_entries"`
	FirstRevisionAt       *time.Time            `json:"first_revision_at,omitempty"`
	WordPressSourceKey    string                `json:"wordpress_source_key,omitempty"`
	WordPressExternalID   int64                 `json:"wordpress_external_id,omitempty"`
	Source                *ContentPackageSource `json:"source,omitempty"`
	SourceContentID       uuid.UUID             `json:"source_content_id,omitzero"`
	SourceRevision        int64                 `json:"source_revision,omitempty"`
	PurgedAt              time.Time             `json:"purged_at"`
	// MenuItems counts the menu entries removed with the article.
	MenuItems int `json:"menu_items"`
	// RevokedPackages counts download packages pinned to the article, which
	// are revoked and unpinned so they can never deliver without it.
	RevokedPackages int `json:"revoked_packages"`
}

// purgeOwnedTables are deleted by content ID in this order, children before
// parents, before the article's revisions and identity. Every table here
// holds rows the article owns; rows other articles own are rewritten or
// unlinked first. Tables keyed by a revision cascade from article_revisions
// on some engines and are listed anyway, so no engine depends on a cascade.
var purgeOwnedTables = []string{
	"preview_grants",
	"published_field_values",
	"retained_article_routes",
	"routes",
	"published_items",
	"publication_schedules",
	"module_projections",
	"discussion_submission_receipts",
	"discussion_moderation_audit",
	"discussion_comments",
	"discussion_policy_audit",
	"discussion_policies",
	"content_quality_findings",
	"content_quality_pending",
	"article_quality_policies",
	"section_public_approvals",
	"content_syndication_updates",
	"content_syndication_subscriptions",
	"editorial_campaign_members",
	"editorial_mcp_connections",
	"article_password_policies",
	"article_seo_focus",
	"news_publication_dates",
	"wordpress_event_feed_identities",
	"wordpress_feed_identities",
	"wordpress_import_items",
	"navigation_menu_targets",
	"term_assignments",
	"revision_shared_editions",
	"content_search_terms",
	"content_search_documents",
	"revision_inline_images",
	"revision_gallery_images",
	"wordpress_revision_attribution",
	"revision_reference_uses",
	"revision_usage_sets",
}

// purgeSiteScoped lists the owned tables without a site_id column; their
// content ID is globally unique, so the article's ID alone selects its rows.
var purgeSiteScoped = map[string]bool{
	"published_field_values": true, "revision_shared_editions": true, "content_search_terms": true,
	"content_search_documents": true, "wordpress_revision_attribution": true,
}

// PurgeTrashedContent deletes a trashed article and everything that names it
// in one transaction: revisions and their indexes, localization pointers,
// term assignments, field and search projections, media references,
// schedules, reviews, discussion, redirects and routes, worker events and
// module projections. Menu entries that link to it are removed with a new,
// audited menu version; download packages pinned to it are revoked and
// unpinned; links from form receipts, quality policies and translation groups
// are cleared. A ContentPurge row records that the article existed. The caller
// authorizes the actor as a site operator.
func (s *Store) PurgeTrashedContent(ctx context.Context, in PurgeContentInput) (ContentPurge, error) {
	if in.SiteID == uuid.Nil || in.ContentID == uuid.Nil || in.ActorID == uuid.Nil || in.ExpectedVersion < 1 {
		return ContentPurge{}, ErrInvalid
	}
	var result ContentPurge
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		// Schedules lock before their item everywhere else; keep that order.
		if _, err := s.lockSchedule(ctx, tx, in.SiteID, in.ContentID); err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		change := PublicationChange{SiteID: in.SiteID, ContentID: in.ContentID, ActorID: in.ActorID, ExpectedVersion: in.ExpectedVersion}
		t, err := s.lockPublicationVersion(ctx, tx, change, false)
		if err != nil {
			return err
		}
		if !t.trashed {
			return ErrContentNotTrashed
		}
		record := ContentPurge{ContentID: in.ContentID, TypeID: t.typeID, Locale: t.locale, TranslationGroupID: t.groupID,
			ActorID: in.ActorID, Revisions: 0, PublicationGeneration: t.generation - 1}
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT owner_id FROM content_items WHERE site_id=? AND content_id=?`),
			s.id(in.SiteID), s.id(in.ContentID)).Scan(&record.OwnerID); err != nil {
			return err
		}
		if err := s.checkPurgeBlockers(ctx, tx, t); err != nil {
			return err
		}
		if err := s.readPurgeProvenance(ctx, tx, in.SiteID, in.ContentID, &record); err != nil {
			return err
		}
		if err := s.readPurgePromotionSource(ctx, tx, in.SiteID, in.ContentID, &record); err != nil {
			return err
		}
		menus, err := s.linkedNavigationMenus(ctx, tx, in.SiteID, "navigation_menu_targets", "content_id", in.ContentID, "")
		if err != nil {
			return err
		}
		record.MenuItems, err = s.removeNavigationTargets(ctx, tx, in.SiteID, in.ActorID, menus, func(entry NavigationEntry) bool {
			return entry.ContentID != nil && *entry.ContentID == in.ContentID
		})
		if err != nil {
			return err
		}
		if record.RevokedPackages, err = s.unpinPurgedDownloads(ctx, tx, in.SiteID, in.ContentID); err != nil {
			return err
		}
		if err := s.unlinkPurgedContent(ctx, tx, in.SiteID, in.ContentID); err != nil {
			return err
		}
		if err := s.deletePurgedContent(ctx, tx, t); err != nil {
			return err
		}
		// Listings, archives and language switchers that still counted the
		// article (it left them when it moved to Trash) rebuild once more.
		for _, scope := range [][2]string{{"alternates", t.groupID.String()}, {"content", t.locale}} {
			if err := s.advanceDependency(ctx, tx, in.SiteID, scope[0], scope[1]); err != nil {
				return err
			}
		}
		record.PurgedAt = s.now().UTC().Truncate(time.Microsecond)
		var kind, sourceID, sourceContent, sourceRevision any
		if record.Source != nil {
			kind, sourceID, sourceContent, sourceRevision = record.Source.Kind, s.id(record.Source.ID), s.id(record.SourceContentID), record.SourceRevision
		}
		// Deterministic WordPress imports reuse the same content_id after a prior
		// purge; replace any earlier tombstone for this item in the same transaction.
		if _, err = tx.ExecContext(ctx, s.bind(`DELETE FROM content_purges WHERE site_id=? AND content_id=?`),
			s.id(in.SiteID), s.id(in.ContentID)); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO content_purges(site_id,content_id,type_id,locale,translation_group_id,owner_id,actor_id,
			revisions,publication_generation,audit_entries,first_revision_at,wordpress_source_key,wordpress_external_id,purged_at,source_kind,source_id,source_content_id,source_revision)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`), s.id(in.SiteID), s.id(in.ContentID), s.id(t.typeID), t.locale, s.id(t.groupID),
			s.id(record.OwnerID), s.id(in.ActorID), record.Revisions, record.PublicationGeneration, record.AuditEntries,
			nullableTime(record.FirstRevisionAt), nullableText(record.WordPressSourceKey), nullablePositive(record.WordPressExternalID), record.PurgedAt, kind, sourceID, sourceContent, sourceRevision)
		if err != nil {
			return err
		}
		result = record
		return nil
	})
	if err != nil {
		return ContentPurge{}, err
	}
	return result, nil
}

func (s *Store) checkPurgeBlockers(ctx context.Context, tx *sql.Tx, t transition) error {
	var blocked ContentPurgeBlocked
	if t.typeID == SectionTypeID(t.SiteID) {
		if err := s.checkReferenceUsageReady(ctx, tx, t.SiteID); err != nil {
			return err
		}
		// Walk backwards through exact pins. A wrapper can drop a section
		// from its draft while a page still embeds the earlier revision.
		// UNION deduplicates shared paths through the same revision.
		if err := tx.QueryRowContext(ctx, s.bind(`WITH RECURSIVE parents(site_id,content_id,revision) AS (
			SELECT site_id,content_id,revision FROM revision_reference_uses
			WHERE site_id=? AND target_kind='article' AND target_id=? AND target_revision>0
			UNION
			SELECT u.site_id,u.content_id,u.revision FROM revision_reference_uses u
			JOIN parents child ON child.site_id=u.site_id AND child.content_id=u.target_id AND child.revision=u.target_revision
			WHERE u.target_kind='article'
		)
		SELECT COUNT(DISTINCT r.content_id) FROM parents r
		JOIN content_items i ON i.site_id=r.site_id AND i.content_id=r.content_id
		WHERE r.content_id<>?`),
			s.id(t.SiteID), s.id(t.ContentID), s.id(t.ContentID)).Scan(&blocked.Sections); err != nil {
			return err
		}
	}
	// Lock the article's outbox events in event_id order before checking leased
	// deliveries or deleting them. Workers discovering new deliveries use
	// FOR UPDATE SKIP LOCKED on outbox and will skip these locked rows,
	// preventing a concurrent insert into outbox_deliveries before outbox rows
	// are deleted.
	outboxRows, err := tx.QueryContext(ctx, s.bind(`SELECT event_id FROM outbox
		WHERE site_id=? AND content_id=? ORDER BY event_id FOR UPDATE`),
		s.id(t.SiteID), s.id(t.ContentID))
	if err != nil {
		return err
	}
	var eventIDs []uuid.UUID
	for outboxRows.Next() {
		var eid uuid.UUID
		if err := outboxRows.Scan(&eid); err != nil {
			outboxRows.Close()
			return err
		}
		eventIDs = append(eventIDs, eid)
	}
	outboxRows.Close()
	if err := outboxRows.Err(); err != nil {
		return err
	}
	now, err := s.outboxNow(ctx, tx)
	if err != nil {
		return err
	}
	// Lock matching outbox_deliveries rows in consumer,event_id order right after
	// locking outbox so lockDueDelivery (which uses FOR UPDATE SKIP LOCKED on
	// outbox_deliveries) cannot lease a ready delivery between this check and DELETE.
	if len(eventIDs) > 0 {
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(eventIDs)), ",")
		args := make([]any, 0, len(eventIDs)+1)
		args = append(args, s.id(t.SiteID))
		for _, eid := range eventIDs {
			args = append(args, s.id(eid))
		}
		delRows, err := tx.QueryContext(ctx, s.bind(`SELECT state,available_at FROM outbox_deliveries
			WHERE site_id=? AND event_id IN (`+placeholders+`) ORDER BY consumer,event_id FOR UPDATE`), args...)
		if err != nil {
			return err
		}
		for delRows.Next() {
			var state string
			var avail time.Time
			if err := delRows.Scan(&state, &avail); err != nil {
				delRows.Close()
				return err
			}
			if state == "leased" && avail.UTC().After(now) {
				blocked.LeasedDeliveries++
			}
		}
		delRows.Close()
		if err := delRows.Err(); err != nil {
			return err
		}
	}
	if blocked.Sections > 0 || blocked.LeasedDeliveries > 0 {
		return &blocked
	}
	return nil
}

func (s *Store) readPurgeProvenance(ctx context.Context, tx *sql.Tx, site, contentID uuid.UUID, record *ContentPurge) error {
	var first sql.NullTime
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*),MIN(created_at) FROM article_revisions WHERE content_id=?`),
		s.id(contentID)).Scan(&record.Revisions, &first); err != nil {
		return err
	}
	if first.Valid {
		at := first.Time.UTC()
		record.FirstRevisionAt = &at
	}
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM audit_entries WHERE site_id=? AND content_id=?`),
		s.id(site), s.id(contentID)).Scan(&record.AuditEntries); err != nil {
		return err
	}
	err := tx.QueryRowContext(ctx, s.bind(`SELECT source_key,external_id FROM wordpress_import_items WHERE site_id=? AND content_id=?`),
		s.id(site), s.id(contentID)).Scan(&record.WordPressSourceKey, &record.WordPressExternalID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}

// unpinPurgedDownloads revokes every package pinned to the article and clears
// the pin. A revoked package stays revoked, so clearing the pin can never make
// its files downloadable without the article.
func (s *Store) unpinPurgedDownloads(ctx context.Context, tx *sql.Tx, site, contentID uuid.UUID) (int, error) {
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT package_id,revoked FROM download_packages
		WHERE site_id=? AND content_id=? ORDER BY package_id FOR UPDATE`), s.id(site), s.id(contentID))
	if err != nil {
		return 0, err
	}
	type pinned struct {
		id      uuid.UUID
		revoked bool
	}
	var packages []pinned
	for rows.Next() {
		var p pinned
		if err := rows.Scan(&p.id, &p.revoked); err != nil {
			rows.Close()
			return 0, err
		}
		packages = append(packages, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, p := range packages {
		if !p.revoked {
			if _, err := tx.ExecContext(ctx, s.bind(`UPDATE download_packages SET revoked=true,generation=generation+1
				WHERE site_id=? AND package_id=?`), s.id(site), s.id(p.id)); err != nil {
				return 0, err
			}
			if _, err := s.insertDownloadAudit(ctx, tx, site, p.id, uuid.Nil, "package_revoked", false); err != nil {
				return 0, err
			}
		}
		if _, err := tx.ExecContext(ctx, s.bind(`UPDATE download_packages SET content_id=NULL,publication_generation=NULL,public_version_id=NULL
			WHERE site_id=? AND package_id=?`), s.id(site), s.id(p.id)); err != nil {
			return 0, err
		}
	}
	return len(packages), nil
}

// unlinkPurgedContent clears links that other records hold to the article and
// that do not make sense without it, as WordPress resets a deleted front page.
func (s *Store) unlinkPurgedContent(ctx context.Context, tx *sql.Tx, site, contentID uuid.UUID) error {
	if err := s.clearDocumentationImportContent(ctx, tx, site, contentID); err != nil {
		return err
	}
	for _, statement := range []string{
		// A promoted form receipt keeps its submission; only the link goes.
		`UPDATE form_submissions SET promoted_content_id=NULL WHERE site_id=? AND promoted_content_id=?`,
		// Another article's quality policy copied from this one keeps its rules.
		`UPDATE article_quality_policies SET source_content_id=NULL,source_revision=NULL WHERE site_id=? AND source_content_id=?`,
		// The remaining translations no longer name a source article.
		`UPDATE translation_groups SET source_content_id=NULL WHERE site_id=? AND source_content_id=?`,
		// The posts page reverts to none for its host and language.
		`DELETE FROM reading_posts_pages WHERE site_id=? AND content_id=?`,
	} {
		if _, err := tx.ExecContext(ctx, s.bind(statement), s.id(site), s.id(contentID)); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, s.bind("DELETE FROM content_promotion_links WHERE site_id=? AND target_content_id=?"), s.id(site), s.id(contentID)); err != nil {
		return err
	}
	return s.provisionPoint("content-purge:promotion-unlinked")
}

func (s *Store) deletePurgedContent(ctx context.Context, tx *sql.Tx, t transition) error {
	site, contentID := s.id(t.SiteID), s.id(t.ContentID)
	// Worker events, their deliveries and the local journal go together. The
	// envelopes hold no content, but they name an article that no longer exists.
	for _, table := range []string{"outbox_deliveries", "publication_event_journal"} {
		if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM `+table+` WHERE site_id=? AND event_id IN (
			SELECT event_id FROM outbox WHERE site_id=? AND content_id=?)`), site, site, contentID); err != nil {
			return err
		}
	}
	if err := s.provisionPoint("content-purge:outbox-deliveries-deleted"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM editorial_review_comments WHERE site_id=? AND review_id IN (
		SELECT review_id FROM editorial_reviews WHERE site_id=? AND content_id=?)`), site, site, contentID); err != nil {
		return err
	}
	for _, statement := range []string{
		`DELETE FROM outbox WHERE site_id=? AND content_id=?`,
		`DELETE FROM audit_entries WHERE site_id=? AND content_id=?`,
		`DELETE FROM editorial_reviews WHERE site_id=? AND content_id=?`,
		// MySQL checks a self-reference row by row; detach replies first.
		`UPDATE discussion_comments SET parent_id=NULL WHERE site_id=? AND content_id=? AND parent_id IS NOT NULL`,
	} {
		if _, err := tx.ExecContext(ctx, s.bind(statement), site, contentID); err != nil {
			return err
		}
	}
	for _, table := range purgeOwnedTables {
		query, args := `DELETE FROM `+table+` WHERE site_id=? AND content_id=?`, []any{site, contentID}
		if purgeSiteScoped[table] {
			query, args = `DELETE FROM `+table+` WHERE content_id=?`, []any{contentID}
		}
		if _, err := tx.ExecContext(ctx, s.bind(query), args...); err != nil {
			return err
		}
	}
	if err := s.deleteModuleOwnedProjections(ctx, tx, t.SiteID, t.ContentID); err != nil {
		return err
	}
	// Installations upgraded from the per-type layout keep those tables.
	for _, table := range []string{metadataTable(t.typeID), articleTable(t.typeID)} {
		exists, err := s.tableExists(ctx, tx, table)
		if err != nil {
			return err
		}
		if exists {
			if table == metadataTable(t.typeID) {
				if _, err := tx.ExecContext(ctx, s.bind(`UPDATE `+table+` SET parent_value_id=NULL WHERE content_id=?`), contentID); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM `+table+` WHERE content_id=?`), contentID); err != nil {
				return err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM article_revisions WHERE content_id=?`), contentID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM content_items WHERE site_id=? AND content_id=?`), site, contentID); err != nil {
		return err
	}
	// The last language of a translation group takes the group and its
	// shared field editions with it; other languages keep both.
	var members bool
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM content_items WHERE site_id=? AND translation_group_id=?)`),
		site, s.id(t.groupID)).Scan(&members); err != nil || members {
		return err
	}
	if err := s.purgePageTreeGroup(ctx, tx, t.SiteID, t.groupID); err != nil {
		return err
	}
	for _, statement := range []string{
		`DELETE FROM shared_field_editions WHERE site_id=? AND translation_group_id=?`,
		`DELETE FROM translation_groups WHERE site_id=? AND translation_group_id=?`,
	} {
		if _, err := tx.ExecContext(ctx, s.bind(statement), site, s.id(t.groupID)); err != nil {
			return err
		}
	}
	return nil
}

// deleteModuleOwnedProjections removes the article from the projection tables
// that installed modules own. Their names derive from the module ID.
func (s *Store) deleteModuleOwnedProjections(ctx context.Context, tx *sql.Tx, site, contentID uuid.UUID) error {
	rows, err := tx.QueryContext(ctx, "SELECT module_id FROM module_states WHERE "+compiledModuleRows+" ORDER BY module_id")
	if err != nil {
		return err
	}
	var modules []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		modules = append(modules, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, module := range modules {
		table := extension.ModuleStoragePrefix(module) + "projections"
		exists, err := s.tableExists(ctx, tx, table)
		if err != nil {
			return err
		}
		if !exists {
			continue
		}
		if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM `+table+` WHERE site_id=? AND content_id=?`), s.id(site), s.id(contentID)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) tableExists(ctx context.Context, q rowQueryer, name string) (bool, error) {
	query := "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name=? AND table_type='BASE TABLE'"
	if s.engine == PostgreSQL {
		query = "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=current_schema() AND table_name=? AND table_type='BASE TABLE'"
	}
	var count int
	err := q.QueryRowContext(ctx, s.bind(query), name).Scan(&count)
	return count == 1, err
}

func nullableTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return *t
}

func nullableText(text string) any {
	if text == "" {
		return nil
	}
	return text
}

func nullablePositive(n int64) any {
	if n < 1 {
		return nil
	}
	return n
}

// Capture repository provenance before unlinking, including detached links.
// Site-sourced import/purge behavior deliberately remains unchanged.
func (s *Store) readPurgePromotionSource(ctx context.Context, tx *sql.Tx, site, contentID uuid.UUID, record *ContentPurge) error {
	var source ContentPackageSource
	var entry uuid.UUID
	var revision int64
	err := tx.QueryRowContext(ctx, s.bind("SELECT source_kind,source_site_id,source_content_id,source_revision FROM content_promotion_links WHERE site_id=? AND target_content_id=? FOR UPDATE"), s.id(site), s.id(contentID)).Scan(&source.Kind, &source.ID, &entry, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if source.Kind == "site" {
		return nil
	}
	if source.Kind != "repository" || source.ID == uuid.Nil || entry == uuid.Nil || revision < 1 {
		return ErrInvalid
	}
	record.Source, record.SourceContentID, record.SourceRevision = &source, entry, revision
	return nil
}
