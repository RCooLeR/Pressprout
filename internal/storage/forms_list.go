package storage

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/google/uuid"
)

// SiteFormSummary lists a configured public form for the visual Desk Form Builder.
type SiteFormSummary struct {
	Key        string         `json:"key"`
	Version    int64          `json:"version"`
	Definition FormDefinition `json:"definition"`
}

// ListSiteForms lists all operator-configured public forms on siteID.
func (s *Store) ListSiteForms(ctx context.Context, siteID uuid.UUID) ([]SiteFormSummary, error) {
	if siteID == uuid.Nil {
		return nil, ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT form_key,version,definition
		FROM public_forms WHERE site_id=? ORDER BY form_key ASC LIMIT 200`), s.id(siteID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SiteFormSummary{}
	for rows.Next() {
		var item SiteFormSummary
		var raw []byte
		if err := rows.Scan(&item.Key, &item.Version, &raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &item.Definition); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// DeletePublicForm deletes one public form definition by key.
func (s *Store) DeletePublicForm(ctx context.Context, siteID uuid.UUID, key string) error {
	if siteID == uuid.Nil || !formKeyPattern.MatchString(key) {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, s.bind(`DELETE FROM public_forms WHERE site_id=? AND form_key=?`),
			s.id(siteID), key)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
}
