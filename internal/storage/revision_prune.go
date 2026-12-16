package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"
)

type PruneRevisionsInput struct {
	PublicationChange
	Before     time.Time `json:"before"`
	KeepLatest int       `json:"keep_latest"`
	Keep       []int64   `json:"keep,omitempty"`
	Confirm    []int64   `json:"confirm,omitempty"`
}

type RevisionPrune struct {
	Eligible      []int64        `json:"eligible"`
	EligibleCount int            `json:"eligible_count"`
	Protected     map[string]int `json:"protected"`
	Removed       int            `json:"removed"`
}

// A preview takes the same locks as confirmation. No row can become eligible
// between the check and deletion, or be added silently to a previous preview.
func (s *Store) PruneRevisions(ctx context.Context, in PruneRevisionsInput) (RevisionPrune, error) {
	if in.Before.IsZero() || in.Before.After(s.now()) || in.KeepLatest < 1 {
		return RevisionPrune{}, ErrInvalid
	}
	var result RevisionPrune
	err := s.runWriteWithoutCommitRetry(ctx, func(tx *sql.Tx) error {
		if _, err := s.lockSchedule(ctx, tx, in.SiteID, in.ContentID); err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		t, err := s.lockPublicationVersion(ctx, tx, in.PublicationChange, false)
		if err != nil {
			return err
		}
		if err = s.checkReferenceUsageReady(ctx, tx, in.SiteID); err != nil {
			return err
		}
		result, err = s.revisionPrunePlan(ctx, tx, t, in)
		if err != nil || len(in.Confirm) == 0 {
			return err
		}
		if !slices.Equal(in.Confirm, result.Eligible) {
			return fmt.Errorf("%w: preview revision cleanup again", ErrConflict)
		}
		for _, revision := range result.Eligible {
			// Image claims and the outgoing reference index cascade with the revision.
			if _, err := tx.ExecContext(ctx, s.bind("DELETE FROM term_assignments WHERE content_id=? AND revision=?"), s.id(in.ContentID), revision); err != nil {
				return err
			}
			deleted, err := tx.ExecContext(ctx, s.bind("DELETE FROM article_revisions WHERE content_id=? AND revision=?"), s.id(in.ContentID), revision)
			if err != nil {
				return err
			}
			n, err := deleted.RowsAffected()
			if err != nil {
				return err
			}
			if n != 1 {
				return ErrConflict
			}
			result.Removed++
		}
		return nil
	})
	if err != nil {
		return RevisionPrune{}, err
	}
	return result, nil
}

// Keep all campaign and import history where a serialized receipt or intent
// may refer to a revision. Protect every section, including indirect pins.
const revisionPruneQuery = `SELECT a.revision,a.created_at,CASE
 WHEN EXISTS (SELECT 1 FROM published_items WHERE content_id=a.content_id AND revision=a.revision) THEN 'published'
 WHEN EXISTS (SELECT 1 FROM audit_entries WHERE content_id=a.content_id AND revision=a.revision) THEN 'audited'
 WHEN EXISTS (SELECT 1 FROM outbox WHERE content_id=a.content_id AND revision=a.revision) THEN 'event'
 WHEN EXISTS (SELECT 1 FROM publication_schedules WHERE content_id=a.content_id AND (revision=a.revision OR expected_public_revision=a.revision)) THEN 'scheduled'
 WHEN EXISTS (SELECT 1 FROM preview_grants WHERE content_id=a.content_id AND revision=a.revision) THEN 'preview'
 WHEN EXISTS (SELECT 1 FROM editorial_reviews WHERE content_id=a.content_id AND revision=a.revision) THEN 'review'
 WHEN EXISTS (SELECT 1 FROM editorial_campaign_members WHERE content_id=a.content_id) THEN 'campaign'
 WHEN EXISTS (SELECT 1 FROM agent_requests WHERE content_id=a.content_id) THEN 'agent_request'
 WHEN EXISTS (SELECT 1 FROM editorial_mcp_connections WHERE content_id=a.content_id AND draft_revision=a.revision)
 OR EXISTS (SELECT 1 FROM remote_mcp_grants WHERE content_id=a.content_id AND draft_revision=a.revision) THEN 'grant'
 WHEN EXISTS (SELECT 1 FROM editing_presence WHERE content_id=a.content_id AND saved_revision=a.revision AND expires_at>?) THEN 'editing'
 WHEN EXISTS (SELECT 1 FROM revision_shared_editions WHERE content_id=a.content_id AND revision=a.revision) THEN 'shared'
 WHEN EXISTS (SELECT 1 FROM revision_reference_uses WHERE target_kind='article' AND target_id=a.content_id AND target_revision=a.revision) THEN 'pinned'
 WHEN EXISTS (SELECT 1 FROM wordpress_import_items WHERE content_id=a.content_id)
 OR EXISTS (SELECT 1 FROM wordpress_revision_attribution WHERE content_id=a.content_id AND revision=a.revision)
 OR EXISTS (SELECT 1 FROM documentation_import_editions WHERE content_id=a.content_id)
 OR EXISTS (SELECT 1 FROM content_promotion_links WHERE target_content_id=a.content_id OR source_content_id=a.content_id)
 OR EXISTS (SELECT 1 FROM content_syndication_subscriptions WHERE content_id=a.content_id OR source_content_id=a.content_id) THEN 'import'
 WHEN EXISTS (SELECT 1 FROM article_quality_policies WHERE source_content_id=a.content_id AND source_revision=a.revision)
 OR EXISTS (SELECT 1 FROM content_quality_pending WHERE content_id=a.content_id AND saved_revision=a.revision)
 OR EXISTS (SELECT 1 FROM content_quality_findings WHERE content_id=a.content_id AND (first_revision=a.revision OR checked_revision=a.revision)) THEN 'quality'
 WHEN EXISTS (SELECT 1 FROM module_projections WHERE content_id=a.content_id AND revision=a.revision)
 OR EXISTS (SELECT 1 FROM content_search_documents WHERE content_id=a.content_id AND revision=a.revision)
 OR EXISTS (SELECT 1 FROM published_field_values WHERE content_id=a.content_id AND revision=a.revision)
 OR EXISTS (SELECT 1 FROM article_password_policies WHERE content_id=a.content_id AND revision=a.revision) THEN 'projection'
 ELSE '' END FROM article_revisions a WHERE a.content_id=? ORDER BY a.revision DESC`

func (s *Store) revisionPrunePlan(ctx context.Context, tx *sql.Tx, t transition, in PruneRevisionsInput) (RevisionPrune, error) {
	plan := RevisionPrune{Eligible: []int64{}, Protected: map[string]int{}}
	keep := make(map[int64]bool, len(in.Keep))
	for _, revision := range in.Keep {
		if revision <= 0 || keep[revision] {
			return plan, ErrInvalid
		}
		keep[revision] = true
	}
	rows, err := tx.QueryContext(ctx, s.bind(revisionPruneQuery), s.editingNow(), s.id(in.ContentID))
	if err != nil {
		return plan, err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var revision int64
		var created time.Time
		var reason string
		if err := rows.Scan(&revision, &created, &reason); err != nil {
			return plan, err
		}
		count++
		switch {
		case revision == t.draftRevision:
			reason = "current"
		case count <= in.KeepLatest:
			reason = "latest"
		case !created.Before(in.Before):
			reason = "recent"
		case t.typeID == SectionTypeID(in.SiteID):
			reason = "section"
		case reason == "" && keep[revision]:
			reason = "kept"
		}
		delete(keep, revision)
		if reason != "" {
			plan.Protected[reason]++
		} else {
			plan.Eligible = append(plan.Eligible, revision)
		}
	}
	plan.EligibleCount = len(plan.Eligible)
	if err := rows.Err(); err != nil {
		return plan, err
	}
	if len(keep) != 0 {
		return plan, fmt.Errorf("%w: a revision selected to keep is unavailable", ErrConflict)
	}
	return plan, nil
}
