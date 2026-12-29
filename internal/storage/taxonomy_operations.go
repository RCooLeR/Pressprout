package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"github.com/google/uuid"
)

// TaxonomyTermSnapshot covers all editable localization fields and the shared hierarchy.
type TaxonomyTermSnapshot struct {
	Label       string    `json:"label"`
	Slug        string    `json:"slug"`
	Description string    `json:"description"`
	ParentID    uuid.UUID `json:"parent_id"`
}

// UnmarshalJSON requires a complete snapshot, including empty description and root parent.
func (s *TaxonomyTermSnapshot) UnmarshalJSON(raw []byte) error {
	var fields map[string]json.RawMessage
	if err := jsonv2.Unmarshal(raw, &fields); err != nil || len(fields) != 4 {
		return ErrInvalid
	}
	for _, key := range []string{"label", "slug", "description", "parent_id"} {
		v, ok := fields[key]
		if !ok || bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			return ErrInvalid
		}
	}
	type plain TaxonomyTermSnapshot
	var v plain
	if err := jsonv2.Unmarshal(raw, &v, jsonv2.RejectUnknownMembers(true)); err != nil {
		return ErrInvalid
	}
	*s = TaxonomyTermSnapshot(v)
	return nil
}

type OperationTaxonomyResult struct {
	Term    TaxonomyTerm
	Current *TaxonomyTermSnapshot
	Release OperationRelease
}

// WriteOperationTaxonomyTerm holds the operation authority through the native write.
func (s *Store) WriteOperationTaxonomyTerm(ctx context.Context, a OperationAuthority, in TaxonomyTermInput, expected *TaxonomyTermSnapshot) (OperationTaxonomyResult, error) {
	operation := "createTaxonomyTerm"
	if in.TermID != uuid.Nil {
		operation = "updateTaxonomyTerm"
	}
	in.SiteID = a.SiteID
	term, legacy, description, err := s.prepareTaxonomyTerm(in)
	if err != nil {
		return OperationTaxonomyResult{}, err
	}
	var result OperationTaxonomyResult
	err = s.runWriteWithoutCommitRetry(ctx, func(tx *sql.Tx) error {
		result = OperationTaxonomyResult{}
		grant, expiry, key, oauth, err := s.lockSiteOperation(ctx, tx, a, operation)
		if err != nil {
			return err
		}
		result.Release = OperationRelease{store: s, authority: a, operation: operation, access: grant, key: key, oauth: oauth, correlation: uuid.New()}
		if in.TermID == uuid.Nil {
			if err := s.checkNewTermGarden(ctx, tx, grant, a.SiteID, in.GardenID); err != nil {
				return err
			}
		} else {
			_, garden, err := s.lockTaxonomyTermWithGarden(ctx, tx, a.SiteID, in.TermID)
			if err != nil {
				return err
			}
			if err := s.managesTerms(ctx, tx, grant, a.SiteID, garden); err != nil {
				return err
			}
		}
		if expected != nil {
			if in.TermID == uuid.Nil {
				return ErrInvalid
			}
			kind, err := s.lockTaxonomyTerm(ctx, tx, a.SiteID, in.TermID)
			if err != nil {
				return err
			}
			if kind != in.Kind {
				return ErrConflict
			}
			var current TaxonomyTermSnapshot
			var parent uuid.NullUUID
			err = tx.QueryRowContext(ctx, s.bind(`SELECT l.label,l.normalized_slug,l.description,t.parent_id FROM taxonomy_localizations l JOIN taxonomy_terms t ON t.site_id=l.site_id AND t.term_id=l.term_id WHERE l.site_id=? AND l.term_id=? AND l.locale=? FOR UPDATE`), s.id(a.SiteID), s.id(in.TermID), term.Locale).Scan(&current.Label, &current.Slug, &current.Description, &parent)
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
			if parent.Valid {
				current.ParentID = parent.UUID
			}
			if current != *expected {
				result.Current = &current
				if !s.now().Before(expiry) {
					return ErrEditorialCredentials
				}
				return nil
			}
		}
		if err := s.registerTaxonomyTermTx(ctx, tx, in, &term, legacy, description); err != nil {
			return err
		}
		result.Term = term
		result.Release.committed = true
		if err := s.siteOperationEvent(ctx, tx, result.Release, "operation_committed", "committed"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrWriteOutcomeUnknown) {
			return OperationTaxonomyResult{}, err
		}
		if result.Release.store == s {
			if hookErr := s.provisionPoint("taxonomy-write:before-error-fence"); hookErr != nil {
				return OperationTaxonomyResult{}, hookErr
			}
			if fenceErr := s.FenceOperationRelease(ctx, result.Release); fenceErr != nil {
				return OperationTaxonomyResult{}, fenceErr
			}
		}
		return OperationTaxonomyResult{}, err
	}
	return result, nil
}
