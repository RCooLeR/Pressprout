package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"

	"pressprout/pkg/extension"
)

type ModulePublication struct {
	SiteID, EventID, ContentID    uuid.UUID
	Name, TypeKey, Locale         string
	Version, Revision, Generation int64
	Public                        bool
	Body                          json.RawMessage
	activation                    moduleActivation
}

type ModuleProjection struct {
	SiteID                uuid.UUID       `json:"site_id"`
	Consumer              string          `json:"consumer"`
	ContentID             uuid.UUID       `json:"content_id"`
	ProjectionVersion     int64           `json:"projection_version"`
	Revision              int64           `json:"revision"`
	PublicationGeneration int64           `json:"publication_generation"`
	Data                  json.RawMessage `json:"data"`
}

const modulePublicEligibility = `p.site_id=? AND p.content_id=? AND p.visibility='public' AND t.api_key=?`

// ModulePublicationEvent reads the immutable transition. The consumer sees
// article bytes only if that exact transition still owns the public route.
func (s *Store) ModulePublicationEvent(ctx context.Context, claim OutboxDelivery, contentType string) (ModulePublication, error) {
	return s.modulePublicationEvent(ctx, s.db, claim, contentType)
}

// OwnedModulePublicationEvent reads article bytes under the claim's active phase.
func (s *Store) OwnedModulePublicationEvent(ctx context.Context, owner string, claim OutboxDelivery, contentType string) (ModulePublication, error) {
	if !validInstalledModuleID(owner) || claim.activation.owner != owner {
		return ModulePublication{}, ErrModuleDisabled
	}
	return withModuleAuthority(ctx, s, owner, claim.activation, func(tx *sql.Tx, actual moduleActivation) (ModulePublication, error) {
		event, err := s.modulePublicationEvent(ctx, tx, claim, contentType)
		event.activation = actual
		return event, err
	})
}

func (s *Store) modulePublicationEvent(ctx context.Context, db rowQueryer, claim OutboxDelivery, contentType string) (ModulePublication, error) {
	const query = `SELECT e.content_id,e.event_name,e.event_version,e.revision,e.publication_generation,t.api_key,i.locale,(
		SELECT a.body FROM published_items p` + canonicalPublicationJoins + `
		WHERE p.site_id=e.site_id AND p.content_id=e.content_id AND p.revision=e.revision
			AND p.publication_generation=e.publication_generation AND p.visibility='public'
			AND t.api_key=? AND e.event_name='content.published'
		)
		FROM outbox e JOIN content_items i ON i.site_id=e.site_id AND i.content_id=e.content_id
		JOIN content_types t ON t.site_id=i.site_id AND t.type_id=i.type_id
		WHERE e.site_id=? AND e.event_id=? AND e.event_version=1
			AND e.event_name IN ('content.published','content.unpublished')`
	event := ModulePublication{SiteID: claim.SiteID, EventID: claim.EventID}
	var body sql.NullString
	err := db.QueryRowContext(ctx, s.bind(query), contentType, s.id(claim.SiteID), s.id(claim.EventID)).
		Scan(&event.ContentID, &event.Name, &event.Version, &event.Revision, &event.Generation, &event.TypeKey, &event.Locale, &body)
	if errors.Is(err, sql.ErrNoRows) {
		return ModulePublication{}, ErrNotFound
	}
	if err != nil {
		return ModulePublication{}, err
	}
	event.Public = body.Valid
	if event.Public {
		event.Body = json.RawMessage(body.String)
	}
	return event, nil
}

const maxModuleProjectionBytes = 64 << 10

func validModuleProjection(consumer string, version int64, data json.RawMessage) bool {
	if len(consumer) > 64 || !moduleActionID.MatchString(consumer) || version < 1 || len(data) > maxModuleProjectionBytes {
		return false
	}
	body := bytes.TrimSpace(data)
	return len(data) == 0 || (len(body) > 0 && body[0] == '{' && json.Valid(body))
}

// CompleteModuleProjection advances the projection and marks the durable
// delivery completed in one transaction. Duplicate event attempts get no write.
func (s *Store) CompleteModuleProjection(ctx context.Context, claim OutboxDelivery, event ModulePublication, contentType string, version int64, data json.RawMessage) (OutboxDelivery, error) {
	return s.completeModuleProjection(ctx, "", false, claim, event, contentType, version, data)
}

// CompleteOwnedModuleProjection fences completion against a later activation.
func (s *Store) CompleteOwnedModuleProjection(ctx context.Context, owner string, useOwnedTable bool, claim OutboxDelivery, event ModulePublication, contentType string, version int64, data json.RawMessage) (OutboxDelivery, error) {
	if !validInstalledModuleID(owner) || claim.activation.owner != owner || event.activation != claim.activation {
		return OutboxDelivery{}, ErrModuleDisabled
	}
	return s.completeModuleProjection(ctx, owner, useOwnedTable, claim, event, contentType, version, data)
}

func (s *Store) completeModuleProjection(ctx context.Context, owner string, useOwnedTable bool, claim OutboxDelivery, event ModulePublication, contentType string, version int64, data json.RawMessage) (OutboxDelivery, error) {
	if event.SiteID != claim.SiteID || event.EventID != claim.EventID || event.ContentID == uuid.Nil ||
		event.Generation < 1 || !validModuleProjection(claim.Consumer, version, data) {
		return OutboxDelivery{}, ErrInvalid
	}
	return s.finishOwnedOutboxDelivery(ctx, owner, claim, func(tx *sql.Tx, d *OutboxDelivery, now time.Time) error {
		if event.TypeKey == contentType {
			// A publication can change while the pure module code is running.
			// Recheck before writing a value and still advance the watermark
			// for a withdrawal or a now-superseded event.
			payload := data
			if !event.Public {
				payload = nil
			}
			if len(payload) != 0 {
				current, err := s.modulePublicationCurrent(ctx, tx, event, contentType)
				if err != nil {
					return err
				}
				if !current {
					payload = nil
				}
			}
			if err := s.writeModuleProjection(ctx, tx, moduleProjectionTable(owner, useOwnedTable), claim.Consumer, version, event, payload, false); err != nil {
				return err
			}
		}
		d.State, d.FailureReason, d.AvailableAt = "completed", "", now
		return nil
	})
}

func (s *Store) modulePublicationCurrent(ctx context.Context, tx *sql.Tx, event ModulePublication, contentType string) (bool, error) {
	const query = `SELECT EXISTS(SELECT 1 FROM published_items p` + canonicalPublicationJoins +
		` WHERE ` + modulePublicEligibility + ` AND p.revision=? AND p.publication_generation=?)`
	var current bool
	err := tx.QueryRowContext(ctx, s.bind(query), s.id(event.SiteID), s.id(event.ContentID), contentType, event.Revision, event.Generation).Scan(&current)
	return current, err
}

func moduleProjectionTable(owner string, useOwnedTable bool) string {
	if !useOwnedTable {
		return "module_projections"
	}
	return extension.ModuleStoragePrefix(owner) + "projections"
}

func (s *Store) writeModuleProjection(ctx context.Context, tx *sql.Tx, table, consumer string, version int64, event ModulePublication, data json.RawMessage, rebuild bool) error {
	revision := event.Revision
	if len(data) == 0 {
		revision = 0 // Retain a generation tombstone while withholding data.
		data = json.RawMessage(`{}`)
	}
	insert := `INSERT INTO ` + table + `(site_id,consumer,content_id,projection_version,publication_generation,revision,projection_data)
		VALUES (?,?,?,?,?,?,?)`
	args := []any{s.id(event.SiteID), consumer, s.id(event.ContentID), version, event.Generation, revision, string(data)}
	operator := "<"
	if rebuild {
		operator = "<=" // A rebuild can repair data at an unchanged live generation.
	}
	if s.engine == PostgreSQL {
		insert += ` ON CONFLICT(site_id,consumer,content_id,projection_version) DO UPDATE SET
			publication_generation=EXCLUDED.publication_generation,revision=EXCLUDED.revision,projection_data=EXCLUDED.projection_data
			WHERE ` + table + `.publication_generation` + operator + `EXCLUDED.publication_generation`
		if rebuild {
			insert += " AND (" + table + ".publication_generation," + table + ".revision," + table +
				".projection_data) IS DISTINCT FROM (EXCLUDED.publication_generation,EXCLUDED.revision,EXCLUDED.projection_data)"
		}
	} else {
		// InnoDB applies assignments from left to right. Compare both data
		// values against the old generation before advancing it.
		check := "publication_generation" + operator + "?"
		insert += ` ON DUPLICATE KEY UPDATE revision=IF(` + check + `,?,revision),
			projection_data=IF(` + check + `,?,projection_data),
			publication_generation=GREATEST(publication_generation,?)`
		args = append(args, event.Generation, revision, event.Generation, string(data), event.Generation)
	}
	result, err := tx.ExecContext(ctx, s.bind(insert), args...)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil || changed == 0 {
		return err
	}
	// Invalidate only this article. Delivery and the new cache dependency
	// commit together, including a same-generation repair by the rebuild CLI.
	return s.advanceDependency(ctx, tx, event.SiteID, "module-projection", event.ContentID.String())
}

// ReadModuleProjection gates stored data on the live revision and generation.
func (s *Store) ReadModuleProjection(ctx context.Context, siteID, contentID uuid.UUID, consumer, contentType string, version int64) (ModuleProjection, error) {
	return s.readModuleProjection(ctx, s.db, moduleProjectionTable("", false), siteID, contentID, consumer, contentType, version)
}

// ReadOwnedModuleProjection exposes live projection data only to an active module.
func (s *Store) ReadOwnedModuleProjection(ctx context.Context, owner string, useOwnedTable bool, siteID, contentID uuid.UUID, consumer, contentType string, version int64) (ModuleProjection, error) {
	return withModuleAuthority(ctx, s, owner, moduleActivation{}, func(tx *sql.Tx, _ moduleActivation) (ModuleProjection, error) {
		return s.readModuleProjection(ctx, tx, moduleProjectionTable(owner, useOwnedTable), siteID, contentID, consumer, contentType, version)
	})
}

func (s *Store) readModuleProjection(ctx context.Context, db rowQueryer, table string, siteID, contentID uuid.UUID, consumer, contentType string, version int64) (ModuleProjection, error) {
	if siteID == uuid.Nil || contentID == uuid.Nil || !validModuleProjection(consumer, version, nil) {
		return ModuleProjection{}, ErrInvalid
	}
	query := `SELECT m.revision,m.publication_generation,m.projection_data FROM ` + table + ` m
		JOIN published_items p ON p.site_id=m.site_id AND p.content_id=m.content_id
			AND p.revision=m.revision AND p.publication_generation=m.publication_generation` + canonicalPublicationJoins +
		` WHERE ` + modulePublicEligibility + ` AND m.consumer=? AND m.projection_version=?`
	record := ModuleProjection{SiteID: siteID, ContentID: contentID, Consumer: consumer, ProjectionVersion: version}
	var data []byte
	err := db.QueryRowContext(ctx, s.bind(query), s.id(siteID), s.id(contentID), contentType, consumer, version).
		Scan(&record.Revision, &record.PublicationGeneration, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return ModuleProjection{}, ErrNotFound
	}
	if err != nil {
		return ModuleProjection{}, err
	}
	record.Data = data
	return record, nil
}

// ModuleProjectionCandidates returns only IDs, keeping article body memory
// bounded independently of the rebuild page size.
func (s *Store) ModuleProjectionCandidates(ctx context.Context, siteID, after uuid.UUID, contentType string, limit int) ([]uuid.UUID, error) {
	return s.moduleProjectionCandidates(ctx, s.db, siteID, after, contentType, limit)
}

// OwnedModuleProjectionCandidates starts a rebuild page for an active owner.
func (s *Store) OwnedModuleProjectionCandidates(ctx context.Context, owner string, siteID, after uuid.UUID, contentType string, limit int) ([]uuid.UUID, error) {
	return withModuleAuthority(ctx, s, owner, moduleActivation{}, func(tx *sql.Tx, _ moduleActivation) ([]uuid.UUID, error) {
		return s.moduleProjectionCandidates(ctx, tx, siteID, after, contentType, limit)
	})
}

func (s *Store) moduleProjectionCandidates(ctx context.Context, db interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, siteID, after uuid.UUID, contentType string, limit int) ([]uuid.UUID, error) {
	if siteID == uuid.Nil || contentType == "" || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	rows, err := db.QueryContext(ctx, s.bind(`SELECT p.content_id FROM published_items p
		JOIN content_types t ON t.site_id=p.site_id AND t.type_id=p.type_id AND t.provisioning_state='active'
		WHERE p.site_id=? AND p.content_id>? AND p.visibility='public' AND t.api_key=?
		ORDER BY p.content_id LIMIT ?`), s.id(siteID), s.id(after), contentType, limit)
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

func (s *Store) CurrentModulePublication(ctx context.Context, siteID, contentID uuid.UUID, contentType string) (ModulePublication, error) {
	return s.currentModulePublication(ctx, s.db, siteID, contentID, contentType)
}

// CurrentOwnedModulePublication returns input tied to a specific activation.
func (s *Store) CurrentOwnedModulePublication(ctx context.Context, owner string, siteID, contentID uuid.UUID, contentType string) (ModulePublication, error) {
	return withModuleAuthority(ctx, s, owner, moduleActivation{}, func(tx *sql.Tx, actual moduleActivation) (ModulePublication, error) {
		event, err := s.currentModulePublication(ctx, tx, siteID, contentID, contentType)
		event.activation = actual
		return event, err
	})
}

func (s *Store) currentModulePublication(ctx context.Context, db rowQueryer, siteID, contentID uuid.UUID, contentType string) (ModulePublication, error) {
	const query = `SELECT p.revision,p.publication_generation,p.locale,a.body FROM published_items p` + canonicalPublicationJoins +
		` WHERE ` + modulePublicEligibility
	event := ModulePublication{SiteID: siteID, ContentID: contentID, TypeKey: contentType, Name: "content.published", Version: 1, Public: true}
	var body []byte
	err := db.QueryRowContext(ctx, s.bind(query), s.id(siteID), s.id(contentID), contentType).
		Scan(&event.Revision, &event.Generation, &event.Locale, &body)
	if errors.Is(err, sql.ErrNoRows) {
		return ModulePublication{}, ErrNotFound
	}
	event.Body = body
	return event, err
}

func (s *Store) RebuildModuleProjection(ctx context.Context, consumer, contentType string, version int64, event ModulePublication, data json.RawMessage) error {
	return s.rebuildModuleProjection(ctx, "", false, consumer, contentType, version, event, data)
}

// RebuildOwnedModuleProjection accepts data only in the phase that read its input.
func (s *Store) RebuildOwnedModuleProjection(ctx context.Context, owner string, useOwnedTable bool, consumer, contentType string, version int64, event ModulePublication, data json.RawMessage) error {
	if !validInstalledModuleID(owner) || event.activation.owner != owner {
		return ErrModuleDisabled
	}
	return s.rebuildModuleProjection(ctx, owner, useOwnedTable, consumer, contentType, version, event, data)
}

func (s *Store) rebuildModuleProjection(ctx context.Context, owner string, useOwnedTable bool, consumer, contentType string, version int64, event ModulePublication, data json.RawMessage) error {
	if event.SiteID == uuid.Nil || event.ContentID == uuid.Nil || event.Generation < 1 || !event.Public ||
		!validModuleProjection(consumer, version, data) {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		if owner != "" {
			if _, err := s.requireModuleEnabled(ctx, tx, owner, event.activation); err != nil {
				return err
			}
		}
		current, err := s.modulePublicationCurrent(ctx, tx, event, contentType)
		if err != nil {
			return err
		}
		if !current {
			return ErrConflict
		}
		return s.writeModuleProjection(ctx, tx, moduleProjectionTable(owner, useOwnedTable), consumer, version, event, data, true)
	})
}
