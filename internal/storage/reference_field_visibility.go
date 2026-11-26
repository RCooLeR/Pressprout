package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/google/uuid"
)

// referenceFieldVisibility builds a filter on the scoped item i and occurrence
// u. Resolve the immutable value ID in SQL so reports can filter before seeking
// a page, without transferring revision documents or using historical keys.
func (s *Store) referenceFieldVisibility(ctx context.Context, tx *sql.Tx, scope EditorialScope) (string, []any, error) {
	if scope.FieldRole == "" || scope.FieldRole == "admin" {
		return "", nil, nil
	}
	query := `SELECT t.type_id,v.definition FROM content_types t JOIN schema_versions v
		ON v.type_id=t.type_id AND v.schema_version=t.active_schema_version
		WHERE t.site_id=? AND t.provisioning_state='active' AND v.has_editorial_field_roles`
	args := []any{s.id(scope.SiteID)}
	if scope.TypeKey != "" {
		query += " AND t.api_key=?"
		args = append(args, scope.TypeKey)
	}
	rows, err := tx.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	hidden := make(map[string]map[uuid.UUID]bool)
	for rows.Next() {
		var typ uuid.UUID
		var raw []byte
		if err := rows.Scan(&typ, &raw); err != nil {
			return "", nil, err
		}
		fields, err := decodeSchemaDefinition(raw)
		if err != nil {
			return "", nil, err
		}
		denied := HiddenEditorialFields(fields, scope.FieldRole)
		if len(denied) == 0 {
			continue
		}
		key := typ.String()
		if s.engine != PostgreSQL {
			key = strings.ToUpper(strings.ReplaceAll(key, "-", ""))
		}
		hidden[key] = denied
	}
	if err := rows.Err(); err != nil || len(hidden) == 0 {
		return "", nil, err
	}
	policy, err := json.Marshal(hidden)
	if err != nil {
		return "", nil, err
	}
	if s.engine == PostgreSQL {
		return ` AND CASE
			WHEN u.field_key='' OR (?::jsonb->i.type_id::text) IS NULL THEN TRUE
			ELSE NOT EXISTS (
			SELECT 1 FROM article_revisions a
			CROSS JOIN LATERAL jsonb_array_elements(a.fields->'values') f(value)
			WHERE a.content_id=u.content_id AND a.revision=u.revision
			AND f.value->>'value_id'=RIGHT(u.occurrence_path,36)
			AND (?::jsonb->i.type_id::text->(f.value->>'field_id')) IS NOT NULL
		) END`, []any{string(policy), string(policy)}, nil
	}
	return ` AND CASE
		WHEN u.field_key='' OR NOT JSON_CONTAINS_PATH(?,'one',CONCAT('$."',HEX(i.type_id),'"')) THEN TRUE
		ELSE NOT EXISTS (
		SELECT 1 FROM article_revisions a
		CROSS JOIN JSON_TABLE(a.fields, '$.values[*]' COLUMNS (
			value_id CHAR(36) PATH '$.value_id',
			field_id CHAR(36) PATH '$.field_id'
		)) f
		WHERE a.content_id=u.content_id AND a.revision=u.revision
		AND f.value_id=RIGHT(u.occurrence_path,36)
		AND JSON_CONTAINS_PATH(?,'one',CONCAT('$."',HEX(i.type_id),'"."',f.field_id,'"'))
	) END`, []any{string(policy), string(policy)}, nil
}
