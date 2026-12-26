package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

// SiteFormSummary lists a configured public form for the visual Desk Form Builder.
type SiteFormSummary struct {
	Key        string         `json:"key"`
	Version    int64          `json:"version"`
	Definition FormDefinition `json:"definition"`
}

// FormEdit is shared by Desk and remote MCP. Older clients send blank
// addresses for pinned actions, so only an explicit clear removes delivery.
type FormEdit struct {
	ExpectedVersion   int64                `json:"expected_version"`
	Title             string               `json:"title"`
	Locale            string               `json:"locale"`
	TypeID            uuid.UUID            `json:"type_id"`
	FieldIDs          []uuid.UUID          `json:"field_ids"`
	Enabled           bool                 `json:"enabled"`
	GardenID          uuid.UUID            `json:"garden_id,omitzero"`
	AllGardens        bool                 `json:"all_gardens,omitempty"`
	NotifyFrom        string               `json:"notify_from"`
	NotifyTo          string               `json:"notify_to"`
	Notification      *FormNotificationRef `json:"notification_action"`
	ClearNotification bool                 `json:"clear_notification"`
}

func (s *Store) SaveFormEdit(ctx context.Context, site uuid.UUID, key string, in FormEdit) (SiteFormSummary, error) {
	def := FormDefinition{Key: key, Title: in.Title, Locale: in.Locale, TypeID: in.TypeID, FieldIDs: in.FieldIDs,
		Enabled: in.Enabled, GardenID: in.GardenID, AllGardens: in.AllGardens, NotifyFrom: in.NotifyFrom, NotifyTo: in.NotifyTo, Notification: in.Notification}
	if in.Notification != nil || in.NotifyFrom != "" || in.NotifyTo != "" {
		if in.ClearNotification {
			return SiteFormSummary{}, ErrInvalid
		}
	} else if in.ExpectedVersion > 0 && !in.ClearNotification {
		current, version, err := s.FormStatus(ctx, site, key)
		if err != nil {
			return SiteFormSummary{}, err
		}
		if version != in.ExpectedVersion {
			return SiteFormSummary{}, ErrConflict
		}
		def.Notification, def.NotifyFrom, def.NotifyTo = current.Notification, current.NotifyFrom, current.NotifyTo
		if def.GardenID == uuid.Nil {
			def.GardenID = current.GardenID
		}
	}
	version, err := s.SaveForm(ctx, site, in.ExpectedVersion, def)
	if err != nil {
		return SiteFormSummary{}, err
	}
	saved, _, err := s.FormStatus(ctx, site, key)
	if err != nil {
		return SiteFormSummary{Key: key, Version: version, Definition: def}, nil
	}
	return SiteFormSummary{Key: key, Version: version, Definition: saved}, nil
}

type SiteFormsPage struct {
	Items      []SiteFormSummary `json:"items"`
	NextCursor string            `json:"next_cursor,omitempty"`
}

// ListSiteForms applies the credential's locale before the page limit and cursor.
func (s *Store) ListSiteForms(ctx context.Context, scope EditorialScope, after string) (SiteFormsPage, error) {
	const limit = 200
	if scope.SiteID == uuid.Nil || after != "" && !formKeyPattern.MatchString(after) {
		return SiteFormsPage{}, ErrInvalid
	}
	reach := scope.effectiveReach()
	if reach.Empty() {
		if scope.GardenID != uuid.Nil {
			return SiteFormsPage{}, ErrNotFound
		}
		return SiteFormsPage{Items: []SiteFormSummary{}}, nil
	}
	if scope.GardenID != uuid.Nil && !reach.coversGarden(scope.GardenID) {
		return SiteFormsPage{}, ErrNotFound
	}
	query := "SELECT form_key,version,definition,garden_id,all_gardens FROM public_forms WHERE site_id=? AND form_key>?"
	args := []any{s.id(scope.SiteID), after}
	if scope.GardenID != uuid.Nil {
		query += " AND (garden_id=? OR all_gardens=TRUE)"
		args = append(args, s.id(scope.GardenID))
	} else if allGardens, gardens := reach.gardenFilter(); !allGardens {
		if len(gardens) == 0 {
			return SiteFormsPage{Items: []SiteFormSummary{}}, nil
		}
		query += " AND (garden_id IN (" + placeholders(len(gardens)) + ") OR all_gardens=TRUE)"
		for _, gid := range gardens {
			args = append(args, s.id(gid))
		}
	}
	if allLocales, locales := reach.localeFilter(); !allLocales {
		if len(locales) == 0 {
			return SiteFormsPage{Items: []SiteFormSummary{}}, nil
		}
		expr := "JSON_UNQUOTE(JSON_EXTRACT(definition,'$.locale'))"
		if s.engine == PostgreSQL {
			expr = "definition->>'locale'"
		}
		if len(locales) == 1 {
			query += " AND " + expr + "=?"
			args = append(args, locales[0])
		} else {
			query += " AND " + expr + " IN (" + placeholders(len(locales)) + ")"
			for _, loc := range locales {
				args = append(args, loc)
			}
		}
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query+" ORDER BY form_key ASC LIMIT ?"), append(args, limit+1)...)
	if err != nil {
		return SiteFormsPage{}, err
	}
	defer rows.Close()
	page := SiteFormsPage{Items: []SiteFormSummary{}}
	for rows.Next() {
		if len(page.Items) == limit {
			page.NextCursor = page.Items[limit-1].Key
			break
		}
		var item SiteFormSummary
		var raw []byte
		var gardenID uuid.UUID
		var allGardens bool
		if err := rows.Scan(&item.Key, &item.Version, &raw, &gardenID, &allGardens); err != nil {
			return SiteFormsPage{}, err
		}
		if err := json.Unmarshal(raw, &item.Definition); err != nil {
			return SiteFormsPage{}, err
		}
		item.Definition.GardenID = gardenID
		item.Definition.AllGardens = allGardens
		page.Items = append(page.Items, item)
	}
	return page, rows.Err()
}

var ErrFormHasSubmissions = errors.New("forms with retained submissions cannot be deleted")

// DisablePublicForm preserves the pinned schema even if its fields are no longer selectable.
func (s *Store) DisablePublicForm(ctx context.Context, site uuid.UUID, key string, expected int64) (SiteFormSummary, error) {
	var saved SiteFormSummary
	if site == uuid.Nil || !formKeyPattern.MatchString(key) || expected < 1 {
		return saved, ErrInvalid
	}
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.requireBuiltinModule(ctx, tx, builtinmodules.Forms); err != nil {
			return err
		}
		row, err := s.formRow(ctx, tx, site, key, true)
		if err != nil {
			return err
		}
		if row.version != expected {
			return ErrConflict
		}
		row.def.Enabled = false
		raw, err := json.Marshal(row.def)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind("UPDATE public_forms SET version=version+1,definition=? WHERE site_id=? AND form_key=?"), string(raw), s.id(site), key)
		saved = SiteFormSummary{Key: key, Version: expected + 1, Definition: row.def}
		return err
	})
	return saved, err
}

// DeletePublicForm retains only the revision needed to reject stale requests.
func (s *Store) DeletePublicForm(ctx context.Context, siteID uuid.UUID, key string, expected int64) error {
	if siteID == uuid.Nil || !formKeyPattern.MatchString(key) || expected < 1 {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.requireBuiltinModule(ctx, tx, builtinmodules.Forms); err != nil {
			return err
		}
		// Serialize with SubmitForm before checking retained receipts.
		row, err := s.formRow(ctx, tx, siteID, key, true)
		if err != nil {
			return err
		}
		if row.version != expected {
			return ErrConflict
		}
		var exists int
		err = tx.QueryRowContext(ctx, s.bind("SELECT 1 FROM form_submissions WHERE site_id=? AND form_key=? LIMIT 1"), s.id(siteID), key).Scan(&exists)
		if err == nil {
			return ErrFormHasSubmissions
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind("INSERT INTO deleted_form_versions(site_id,form_key,version) VALUES (?,?,?)"), s.id(siteID), key, row.version); err != nil {
			return err
		}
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
