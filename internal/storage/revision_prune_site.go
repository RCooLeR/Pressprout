package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

const (
	siteRevisionPruneBatch   = 32
	siteRevisionPruneScanCap = 256
)

// SiteRevisionPruneSummary reports the outcome of a site-wide revision retention sweep.
type SiteRevisionPruneSummary struct {
	KeepLatest        int            `json:"keep_latest"`
	KeepDays          int            `json:"keep_days"`
	ArticlesScanned   int            `json:"articles_scanned"`
	ArticlesPruned    int            `json:"articles_pruned"`
	RevisionsEligible int            `json:"revisions_eligible"`
	RevisionsRemoved  int            `json:"revisions_removed"`
	Protected         map[string]int `json:"protected,omitempty"`
}

// PruneSiteRevisions applies the site's configured revision retention policy
// (LimitsSettings.RevisionKeepLatest and RevisionKeepDays) across a bounded
// batch of articles. When both settings are zero, pruning is disabled and it
// returns immediately without scanning.
func (s *Store) PruneSiteRevisions(ctx context.Context, siteID uuid.UUID, dryRun bool) (bool, SiteRevisionPruneSummary, error) {
	if siteID == uuid.Nil {
		return false, SiteRevisionPruneSummary{}, ErrInvalid
	}
	limits, err := s.ReadLimitsSettings(ctx, siteID)
	if err != nil {
		return false, SiteRevisionPruneSummary{}, err
	}
	if limits.RevisionKeepLatest <= 0 && limits.RevisionKeepDays <= 0 {
		return false, SiteRevisionPruneSummary{}, nil
	}
	keepLatest := max(1, limits.RevisionKeepLatest)
	now := s.now().UTC()
	before := now
	if limits.RevisionKeepDays > 0 {
		before = now.AddDate(0, 0, -limits.RevisionKeepDays)
	}
	summary := SiteRevisionPruneSummary{
		KeepLatest: keepLatest,
		KeepDays:   limits.RevisionKeepDays,
		Protected:  map[string]int{},
	}

	sectionType := SectionTypeID(siteID)
	var cursor uuid.NullUUID
	for {
		ids, err := s.siteRevisionPruneCandidates(ctx, siteID, sectionType, keepLatest, before, cursor, siteRevisionPruneBatch)
		if err != nil {
			return false, summary, err
		}
		if len(ids) == 0 {
			return false, summary, nil
		}
		cursor = uuid.NullUUID{UUID: ids[len(ids)-1], Valid: true}
		for _, contentID := range ids {
			plan, err := s.pruneArticleRevisionsByPolicy(ctx, siteID, contentID, keepLatest, before, dryRun)
			if errors.Is(err, ErrNotFound) {
				continue
			}
			if errors.Is(err, ErrReferenceUsageRebuilding) {
				return false, summary, nil
			}
			if err != nil {
				return false, summary, err
			}
			summary.ArticlesScanned++
			summary.RevisionsEligible += plan.EligibleCount
			summary.RevisionsRemoved += plan.Removed
			for reason, count := range plan.Protected {
				summary.Protected[reason] += count
			}
			if plan.Removed > 0 {
				summary.ArticlesPruned++
			}
			if !dryRun && summary.ArticlesPruned >= siteRevisionPruneBatch {
				return true, summary, nil
			}
			if !dryRun && summary.ArticlesScanned >= siteRevisionPruneScanCap {
				return summary.RevisionsRemoved > 0, summary, nil
			}
		}
		if len(ids) < siteRevisionPruneBatch {
			return false, summary, nil
		}
	}
}

func (s *Store) siteRevisionPruneCandidates(ctx context.Context, siteID, sectionType uuid.UUID, keepLatest int, before time.Time, cursor uuid.NullUUID, limit int) ([]uuid.UUID, error) {
	query := `SELECT i.content_id
		FROM content_items i
		JOIN article_revisions a ON a.content_id=i.content_id
		WHERE i.site_id=? AND i.trashed=FALSE AND i.type_id<>?`
	args := []any{s.id(siteID), s.id(sectionType)}
	if cursor.Valid {
		query += " AND i.content_id>?"
		args = append(args, s.id(cursor.UUID))
	}
	query += ` GROUP BY i.content_id
		HAVING COUNT(*)>? AND MIN(a.created_at)<?
		ORDER BY i.content_id
		LIMIT ?`
	args = append(args, keepLatest, before, limit)
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make([]uuid.UUID, 0, limit)
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) pruneArticleRevisionsByPolicy(ctx context.Context, siteID, contentID uuid.UUID, keepLatest int, before time.Time, dryRun bool) (RevisionPrune, error) {
	in := PruneRevisionsInput{
		PublicationChange: PublicationChange{
			SiteID:    siteID,
			ContentID: contentID,
			ActorID:   siteID,
		},
		Before:     before,
		KeepLatest: keepLatest,
	}
	var result RevisionPrune
	err := s.runWriteWithoutCommitRetry(ctx, func(tx *sql.Tx) error {
		if _, err := s.lockSchedule(ctx, tx, siteID, contentID); err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		t, err := s.lockPublicationVersion(ctx, tx, in.PublicationChange, true)
		if err != nil {
			return err
		}
		if t.trashed {
			return ErrNotFound
		}
		if err := s.checkReferenceUsageReady(ctx, tx, siteID); err != nil {
			return err
		}
		result, err = s.revisionPrunePlan(ctx, tx, t, in)
		if err != nil || dryRun || len(result.Eligible) == 0 {
			return err
		}
		result.Removed, err = s.deletePrunedRevisions(ctx, tx, contentID, result.Eligible)
		return err
	})
	if err != nil {
		return RevisionPrune{}, err
	}
	return result, nil
}
