package storage

import (
	"context"
	"database/sql"
	"errors"

	"github.com/google/uuid"
)

type TypeSchemaStatus struct {
	Version    int64             `json:"version"`
	Definition TypeDefinition    `json:"definition"`
	Update     *TypeSchemaUpdate `json:"update,omitempty"`
}

type TypeSchemaUpdate struct {
	BaseVersion   int64          `json:"base_version"`
	TargetVersion int64          `json:"target_version"`
	Phase         string         `json:"phase"`
	LastContentID *uuid.UUID     `json:"last_content_id,omitempty"`
	Definition    TypeDefinition `json:"definition"`
}

// TypeSchemaStatus reads the active definition and any resumable update at the
// same database snapshot. The cursor is the last committed item in this phase.
func (s *Store) TypeSchemaStatus(ctx context.Context, siteID, typeID uuid.UUID) (TypeSchemaStatus, error) {
	if siteID == uuid.Nil || typeID == uuid.Nil {
		return TypeSchemaStatus{}, ErrInvalid
	}
	if err := s.CheckSchema(ctx); err != nil {
		return TypeSchemaStatus{}, err
	}
	const query = `SELECT t.namespace,t.api_key,t.label,t.active_schema_version,a.definition,a.field_groups,
		u.base_version,u.target_version,u.phase,u.cursor_content_id,p.definition,p.field_groups
		FROM content_types t
		JOIN schema_versions a ON a.type_id=t.type_id AND a.schema_version=t.active_schema_version
		LEFT JOIN type_schema_updates u ON u.type_id=t.type_id
		LEFT JOIN schema_versions p ON p.type_id=u.type_id AND p.schema_version=u.target_version
		WHERE t.site_id=? AND t.type_id=? AND t.provisioning_state='active'`
	status := TypeSchemaStatus{Definition: TypeDefinition{SiteID: siteID, TypeID: typeID}}
	var active, pending, activeGroups, pendingGroups []byte
	var base, target sql.NullInt64
	var phase sql.NullString
	var cursor uuid.NullUUID
	err := s.db.QueryRowContext(ctx, s.bind(query), s.id(siteID), s.id(typeID)).Scan(
		&status.Definition.Namespace, &status.Definition.Key, &status.Definition.Label, &status.Version,
		&active, &activeGroups, &base, &target, &phase, &cursor, &pending, &pendingGroups)
	if errors.Is(err, sql.ErrNoRows) {
		return TypeSchemaStatus{}, ErrNotFound
	}
	if err != nil {
		return TypeSchemaStatus{}, err
	}
	status.Definition.Fields, err = decodeSchemaDefinition(active)
	if err != nil {
		return TypeSchemaStatus{}, err
	}
	status.Definition.Groups, err = decodeFieldGroups(activeGroups, status.Definition.Fields)
	if err != nil {
		return TypeSchemaStatus{}, err
	}
	if target.Valid {
		update := &TypeSchemaUpdate{BaseVersion: base.Int64, TargetVersion: target.Int64,
			Phase: phase.String, LastContentID: uuidPointer(cursor), Definition: status.Definition}
		update.Definition.Fields, err = decodeSchemaDefinition(pending)
		if err != nil {
			return TypeSchemaStatus{}, err
		}
		update.Definition.Groups, err = decodeFieldGroups(pendingGroups, update.Definition.Fields)
		if err != nil {
			return TypeSchemaStatus{}, err
		}
		status.Update = update
	}
	return status, nil
}
