package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

type QualityPolicy struct {
	SourceHidden      bool       `json:"source_hidden,omitempty"`
	SourceUnavailable bool       `json:"source_unavailable,omitempty"`
	Version           int64      `json:"version"`
	ReviewDueAt       *time.Time `json:"review_due_at,omitempty"`
	TranslationStale  bool       `json:"translation_stale"`
	SourceContentID   *uuid.UUID `json:"source_content_id,omitempty"`
	SourceRevision    int64      `json:"source_revision,omitempty"`
	CurrentSource     int64      `json:"current_source_revision,omitempty"`
}

type QualityPolicyChange struct {
	SiteID, ContentID, ActorID uuid.UUID
	ExpectedVersion            int64
	ReviewDueAt                *time.Time
	SourceContentID            uuid.UUID
	SourceRevision             int64
}

type policyRecord struct {
	QualityPolicy
	gardenID, typeID, ownerID                   uuid.UUID
	sourceGardenID, sourceTypeID, sourceOwnerID uuid.UUID
	locale, sourceLocale                        string
	group                                       uuid.UUID
	sourceTrashed                               bool
}

// QualitySweepScope resolves the operator-selected service account before
// each batch and refuses while the quality module is off. Every individual
// reconciliation checks the switch and the grant again.
func (s *Store) QualitySweepScope(ctx context.Context, site, actor uuid.UUID) (EditorialScope, error) {
	var scope EditorialScope
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, err := s.qualityGrant(ctx, tx, site, actor)
		if err != nil {
			return err
		}
		if !grant.Access().Anywhere(CapReadDraft) || !grant.Access().Anywhere(CapContent) {
			return ErrQualityForbidden
		}
		if err := s.requireBuiltinModule(ctx, tx, builtinmodules.Quality); err != nil {
			return err
		}
		scope = EditorialScope{SiteID: site, Reach: grant.Access().Reach(CapContent)}
		return nil
	})
	return scope, err
}

func (s *Store) readQualityPolicy(ctx context.Context, tx *sql.Tx, site, content uuid.UUID) (policyRecord, error) {
	var result policyRecord
	var source, srcGarden, srcType, srcOwner uuid.NullUUID
	err := tx.QueryRowContext(ctx, s.bind(`SELECT c.garden_id,c.type_id,c.owner_id,c.locale,c.translation_group_id,COALESCE(p.version,0),p.review_due_at,
		p.source_content_id,COALESCE(p.source_revision,0),COALESCE(src.draft_revision,0),COALESCE(src.locale,''),COALESCE(src.trashed,FALSE),
		src.garden_id,src.type_id,src.owner_id
		FROM content_items c LEFT JOIN article_quality_policies p ON p.site_id=c.site_id AND p.content_id=c.content_id
		LEFT JOIN content_items src ON src.site_id=p.site_id AND src.content_id=p.source_content_id
		WHERE c.site_id=? AND c.content_id=? AND c.trashed=FALSE`), s.id(site), s.id(content)).Scan(
		&result.gardenID, &result.typeID, &result.ownerID, &result.locale, &result.group, &result.Version, &result.ReviewDueAt, &source, &result.SourceRevision, &result.CurrentSource,
		&result.sourceLocale, &result.sourceTrashed, &srcGarden, &srcType, &srcOwner)
	if errors.Is(err, sql.ErrNoRows) {
		return result, ErrNotFound
	}
	if err == nil && source.Valid {
		result.SourceContentID = &source.UUID
		result.sourceGardenID, result.sourceTypeID, result.sourceOwnerID = srcGarden.UUID, srcType.UUID, srcOwner.UUID
		result.TranslationStale = result.SourceRevision != result.CurrentSource || result.sourceTrashed
	}
	return result, err
}

// A translator can see that their own edition needs attention even when they
// cannot read the source draft. The source identity and versions stay scoped.
func (p policyRecord) visible(grant UserGrant) QualityPolicy {
	result := p.QualityPolicy
	srcTarget := TargetFor(p.sourceGardenID, p.sourceLocale, p.sourceTypeID, p.sourceOwnerID)
	if result.SourceContentID != nil && (p.sourceTrashed || !grant.Access().Item(CapReadDraft, srcTarget)) {
		result.SourceContentID, result.SourceRevision, result.CurrentSource = nil, 0, 0
		result.SourceHidden = !grant.Access().Item(CapReadDraft, srcTarget)
		result.SourceUnavailable = !result.SourceHidden && p.sourceTrashed
	}
	return result
}

func (s *Store) ArticleQualityPolicy(ctx context.Context, site, content, actor uuid.UUID) (QualityPolicy, error) {
	var result QualityPolicy
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, err := s.qualityGrant(ctx, tx, site, actor)
		if err != nil {
			return err
		}
		policy, err := s.readQualityPolicy(ctx, tx, site, content)
		if err != nil {
			return err
		}
		if !grant.Access().Item(CapReadDraft, TargetFor(policy.gardenID, policy.locale, policy.typeID, policy.ownerID)) {
			return ErrQualityForbidden
		}
		result = policy.visible(grant)
		return nil
	})
	return result, err
}

// SetArticleQualityPolicy replaces the deadline. A source acknowledgment is
// optional and pins exactly the sibling revision the editor inspected.
func (s *Store) SetArticleQualityPolicy(ctx context.Context, in QualityPolicyChange) (QualityPolicy, error) {
	if in.SiteID == uuid.Nil || in.ContentID == uuid.Nil || in.ActorID == uuid.Nil || in.ExpectedVersion < 0 ||
		(in.SourceContentID == uuid.Nil) != (in.SourceRevision == 0) || in.SourceRevision < 0 || in.SourceContentID == in.ContentID {
		return QualityPolicy{}, ErrInvalid
	}
	if in.ReviewDueAt != nil {
		when := in.ReviewDueAt.UTC().Truncate(time.Microsecond)
		if when.Year() < 1001 || when.Year() > 9998 {
			return QualityPolicy{}, ErrInvalid
		}
		in.ReviewDueAt = &when
	}
	var result QualityPolicy
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, err := s.qualityGrant(ctx, tx, in.SiteID, in.ActorID)
		if err != nil {
			return err
		}
		target, err := s.lockPublicationVersion(ctx, tx, PublicationChange{SiteID: in.SiteID, ContentID: in.ContentID, ActorID: in.ActorID}, true)
		if err != nil {
			return err
		}
		if target.trashed || !grant.Access().Item(CapContent, target.target()) || !grant.Access().Item(CapReadDraft, target.target()) {
			return ErrQualityForbidden
		}
		prior, err := s.readQualityPolicy(ctx, tx, in.SiteID, in.ContentID)
		if err != nil {
			return err
		}
		if in.ExpectedVersion != prior.Version {
			return ErrQualityStale
		}
		sourceID, sourceRevision := prior.SourceContentID, prior.SourceRevision
		if in.SourceContentID != uuid.Nil {
			var locale string
			var srcGarden, srcType, srcOwner, group uuid.UUID
			var revision int64
			err := tx.QueryRowContext(ctx, s.bind(`SELECT garden_id,type_id,owner_id,locale,translation_group_id,draft_revision FROM content_items
				WHERE site_id=? AND content_id=? AND trashed=FALSE FOR UPDATE`), s.id(in.SiteID), s.id(in.SourceContentID)).Scan(&srcGarden, &srcType, &srcOwner, &locale, &group, &revision)
			if errors.Is(err, sql.ErrNoRows) || (err == nil && (group != prior.group || !grant.Access().Item(CapReadDraft, TargetFor(srcGarden, locale, srcType, srcOwner)))) {
				return ErrQualityForbidden
			}
			if err != nil {
				return err
			}
			if sourceID != nil && *sourceID != in.SourceContentID {
				if !grant.Access().Item(CapReadDraft, TargetFor(prior.sourceGardenID, prior.sourceLocale, prior.sourceTypeID, prior.sourceOwnerID)) {
					return ErrQualityForbidden
				}
				// A concurrent restore must not turn a replacement into an active source switch.
				var trashed bool
				if err := tx.QueryRowContext(ctx, s.bind(`SELECT trashed FROM content_items
                    WHERE site_id=? AND content_id=? FOR UPDATE`), s.id(in.SiteID), s.id(*sourceID)).Scan(&trashed); err != nil {
					return err
				}
				if !trashed {
					return ErrQualityStale
				}
			}
			if revision != in.SourceRevision {
				return ErrQualityStale
			}
			sourceID, sourceRevision = &in.SourceContentID, revision
		}
		var ref, rev any
		if sourceID != nil {
			ref, rev = s.id(*sourceID), sourceRevision
		}
		if prior.Version == 0 {
			_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO article_quality_policies
				(site_id,content_id,version,review_due_at,source_content_id,source_revision) VALUES (?,?,1,?,?,?)`),
				s.id(in.SiteID), s.id(in.ContentID), in.ReviewDueAt, ref, rev)
		} else {
			_, err = tx.ExecContext(ctx, s.bind(`UPDATE article_quality_policies SET version=version+1,review_due_at=?,source_content_id=?,source_revision=?
				WHERE site_id=? AND content_id=?`), in.ReviewDueAt, ref, rev, s.id(in.SiteID), s.id(in.ContentID))
		}
		if err != nil {
			return err
		}
		saved, err := s.readQualityPolicy(ctx, tx, in.SiteID, in.ContentID)
		if err != nil {
			return err
		}
		result = saved.visible(grant)
		report := QualityCheck{SiteID: in.SiteID, ContentID: in.ContentID, ActorID: in.ActorID, Revision: target.draftRevision}
		s.appendQualityPolicyFindings(saved, &report)
		return s.reconcileQualityReport(ctx, tx, report, &QualityCheckResult{})
	})
	return result, err
}

func (s *Store) appendQualityPolicyFindings(policy policyRecord, report *QualityCheck) {
	report.CompleteRules = append(report.CompleteRules, "overdue_review", "stale_translation")
	if policy.ReviewDueAt != nil && !s.now().Before(*policy.ReviewDueAt) {
		report.Findings = append(report.Findings, QualityCandidate{Rule: "overdue_review", Occurrence: "article"})
	}
	if policy.TranslationStale {
		report.Findings = append(report.Findings, QualityCandidate{Rule: "stale_translation", Occurrence: "translation"})
	}
}
