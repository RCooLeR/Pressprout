package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"

	"github.com/google/uuid"
)

// ApproveEditorialMCPArtwork uses the held brief and reserves a single job
// slot in the same transaction as the operator's decision.
func (s *Store) ApproveEditorialMCPArtwork(ctx context.Context, b EditorialMCPBinding, connectionID uuid.UUID, input ImageJobInput) (ImageJob, bool, error) {
	if input.SiteID != b.SiteID || input.ActorID != b.ActorID || input.RequestID != connectionID || input.Prompt != "" {
		return ImageJob{}, false, ErrInvalid
	}
	var job ImageJob
	var created bool
	err := s.withEditorialArtwork(ctx, b, connectionID, func(tx *sql.Tx, record editorialMCPRecord) error {
		created = false
		switch record.ArtworkDecision {
		case "dismissed":
			return ErrConflict
		case "approved":
			prior, err := s.lockImageJob(ctx, tx, b.SiteID, connectionID)
			if err != nil {
				return err
			}
			if prior.ActorID != b.ActorID {
				return ErrConflict
			}
			job = prior.ImageJob
			return nil
		}
		request := input
		request.Prompt = record.Proposal.ArtworkBrief.Brief
		fingerprint, err := imageJobFingerprint(request)
		if err != nil {
			return err
		}
		// Generic image creation uses a different idempotence domain even
		// if its actor, request ID, provider and prompt would otherwise match.
		digest := sha256.Sum256([]byte("editorial-artwork:" + fingerprint))
		job, created, err = s.createImageJobLocked(ctx, tx, request, hex.EncodeToString(digest[:]))
		if err != nil {
			return err
		}
		if !created {
			return ErrConflict
		}
		_, err = tx.ExecContext(ctx, s.bind("UPDATE editorial_mcp_connections SET artwork_decision='approved' WHERE connection_id=?"), s.id(connectionID))
		return err
	})
	if err != nil {
		return ImageJob{}, false, err
	}
	return job, created, nil
}

// DismissEditorialMCPArtwork records a dismissal without creating a job.
func (s *Store) DismissEditorialMCPArtwork(ctx context.Context, b EditorialMCPBinding, connectionID uuid.UUID) error {
	return s.withEditorialArtwork(ctx, b, connectionID, func(tx *sql.Tx, record editorialMCPRecord) error {
		switch record.ArtworkDecision {
		case "approved":
			return ErrConflict
		case "dismissed":
			return nil
		}
		_, err := tx.ExecContext(ctx, s.bind("UPDATE editorial_mcp_connections SET artwork_decision='dismissed' WHERE connection_id=?"), s.id(connectionID))
		return err
	})
}

func (s *Store) withEditorialArtwork(ctx context.Context, b EditorialMCPBinding, connectionID uuid.UUID, use func(*sql.Tx, editorialMCPRecord) error) error {
	if !b.valid() || b.Version < 1 || b.DraftRevision < 1 || connectionID == uuid.Nil {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, reviewExpires, err := s.lockSessionGrant(ctx, tx, b.SiteID, b.ActorID, b.SessionDigest)
		if err != nil {
			return err
		}
		if !grant.Allows("site.operate", "", uuid.Nil) {
			return ErrForbidden
		}
		item, err := s.lockEditorialMCPArticle(ctx, tx, b)
		if err != nil {
			return err
		}
		if !item.allowed(grant, b.ContentID) {
			return ErrNotFound
		}
		record, err := scanEditorialMCP(tx.QueryRowContext(ctx, s.bind(editorialMCPSelect+
			" AND actor_id=? AND content_id=? AND connection_id=? FOR UPDATE"),
			s.id(b.SiteID), s.id(b.ActorID), s.id(b.ContentID), s.id(connectionID)))
		if err != nil {
			return err
		}
		_, issueExpires, err := s.lockSessionGrant(ctx, tx, b.SiteID, b.ActorID, record.sessionDigest)
		if err != nil {
			return err
		}
		now := s.now()
		if !now.Before(record.ExpiresAt) || !now.Before(reviewExpires) || !now.Before(issueExpires) {
			return ErrNotFound
		}
		if !item.matches(record.EditorialMCPConnection) || b.Version != record.Version || b.DraftRevision != record.DraftRevision {
			return ErrConflict
		}
		if !record.Scope.ShareArtwork || record.Proposal == nil || record.Proposal.ArtworkBrief == nil {
			return ErrEditorialMCPScope
		}
		return use(tx, record)
	})
}
