package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

func validateScheduleAction(in *ScheduleInput) (string, error) {
	// A schedule publishes at its due time, so it has no original date to set.
	if !in.PublishedAt.IsZero() {
		return "", ErrInvalid
	}
	if in.Action == "" {
		in.implicitAction = !in.campaignLaunch && in.EndAt == nil
		in.Action = "publish"
	}
	switch in.Action {
	case "publish":
		if in.ExpectedPublicRevision != 0 || in.ExpectedPublicationGeneration < 0 ||
			(!in.campaignLaunch && in.ExpectedPublicationGeneration != 0) {
			return "", ErrInvalid
		}
	case "replace", "withdraw":
		if in.ExpectedPublicRevision < 1 || in.ExpectedPublicationGeneration < 1 {
			return "", ErrInvalid
		}
	default:
		return "", ErrInvalid
	}
	if in.Action != "withdraw" {
		return normalizedPublishPath(in.PublishInput)
	}
	if in.HostID == uuid.Nil || in.EndAt != nil || in.Path != "" || in.Visibility != "" ||
		(in.Revision != 0 && in.Revision != in.ExpectedPublicRevision) {
		return "", ErrInvalid
	}
	in.Revision = in.ExpectedPublicRevision
	return "", nil
}

// The item is locked by the caller, so a newer publication cannot appear
// between this check and applying the guarded route transition. The current
// generation precedes the generation reserved by lockPublicationVersion.
func (s *Store) checkScheduledEdition(ctx context.Context, tx *sql.Tx, currentGeneration int64, p *PublicationSchedule, implicitAction bool) error {
	if p.Action == "publish" && currentGeneration != p.ExpectedPublicationGeneration {
		return ErrConflict
	}
	var host uuid.UUID
	var revision, generation int64
	var path, visibility string
	err := tx.QueryRowContext(ctx, s.bind(`SELECT host_id,revision,publication_generation,canonical_path,visibility
		FROM published_items WHERE site_id=? AND content_id=?`), s.id(p.SiteID), s.id(p.ContentID)).
		Scan(&host, &revision, &generation, &path, &visibility)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if p.Action == "publish" {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		// Earlier clients omitted action for both launches and replacements.
		// Resolve that intent once, while the supplied item version is locked.
		// A worker must never infer permission to replace a newer edition.
		if implicitAction && host == p.HostID && generation == currentGeneration {
			p.Action, p.ExpectedPublicRevision = "replace", revision
			return nil
		}
		return ErrConflict
	}
	if err != nil || host != p.HostID || revision != p.ExpectedPublicRevision || generation != p.ExpectedPublicationGeneration {
		return ErrConflict
	}
	if p.Action == "withdraw" {
		p.Path, p.Visibility = path, visibility
	}
	return nil
}

func (s *Store) checkScheduleRevision(ctx context.Context, tx *sql.Tx, t transition, revision int64) error {
	activeFields, err := s.retainedSchema(ctx, tx, t.typeID, t.schemaVersion)
	if err != nil {
		return err
	}
	checkRequiredText := hasRequiredTextField(activeFields)
	var title string
	var schemaVersion int64
	var rawValues []byte
	var blocked bool
	columns := "a.title,a.schema_version," + editorialReviewBlocked
	dest := []any{&title, &schemaVersion, &blocked}
	if checkRequiredText {
		columns += ",a.fields"
		dest = append(dest, &rawValues)
	}
	err = tx.QueryRowContext(ctx, s.bind("SELECT "+columns+` FROM article_revisions a
		WHERE a.content_id=? AND a.revision=? AND a.type_id=?`),
		s.id(t.SiteID), s.id(t.SiteID), s.id(t.ContentID), revision, s.id(t.typeID)).Scan(dest...)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if blocked {
		return ErrReviewRequired
	}
	if strings.TrimSpace(title) == "" {
		return fmt.Errorf("%w: title is required", ErrInvalid)
	}
	if checkRequiredText {
		fields := activeFields
		if schemaVersion != t.schemaVersion {
			fields, err = s.retainedSchema(ctx, tx, t.typeID, schemaVersion)
			if err != nil {
				return err
			}
		}
		values, err := decodeFieldValues(rawValues)
		if err != nil {
			return err
		}
		if err = validatePublicationValues(fields, values); err != nil {
			return err
		}
	}
	return nil
}
