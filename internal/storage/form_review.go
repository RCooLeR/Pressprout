package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

type FormReceiptCursor struct {
	FormKey string
	ID      uuid.UUID
}

type ReviewFormReceipt struct {
	FormReceipt
	FormKey       string     `json:"form_key"`
	FormVersion   int64      `json:"form_version"`
	TypeID        uuid.UUID  `json:"type_id"`
	SchemaVersion int64      `json:"schema_version"`
	Locale        string     `json:"locale"`
	ContentID     *uuid.UUID `json:"content_id,omitempty"`
}

type FormReceiptDetail struct {
	ReviewFormReceipt
	Fields []FieldDefinition `json:"fields"`
	Values []FieldValue      `json:"values"`
}

type PromoteFormSubmissionInput struct {
	Title  string `json:"title"`
	Slug   string `json:"slug"`
	Locale string `json:"locale,omitempty"`
}

const reviewFormReceiptColumns = "form_key,submission_id,created_at,form_version,type_id,schema_version,submission_locale,promoted_content_id"

func scanReviewFormReceipt(row interface{ Scan(...any) error }, extra ...any) (ReviewFormReceipt, error) {
	var rec ReviewFormReceipt
	var link uuid.NullUUID
	err := row.Scan(append([]any{&rec.FormKey, &rec.ID, &rec.CreatedAt, &rec.FormVersion, &rec.TypeID,
		&rec.SchemaVersion, &rec.Locale, &link}, extra...)...)
	if link.Valid {
		rec.ContentID = &link.UUID
	}
	return rec, err
}

func (s *Store) formReviewGrant(ctx context.Context, tx *sql.Tx, site, actor uuid.UUID) (UserGrant, error) {
	grant, err := s.lockSiteUserGrant(ctx, tx, site, actor)
	switch {
	case errors.Is(err, ErrNotFound):
		return UserGrant{}, ErrForbidden
	case err != nil:
		return UserGrant{}, err
	case !grant.Allows("forms.review", grant.Locale, uuid.Nil):
		return UserGrant{}, ErrForbidden
	}
	return grant, nil
}

// ListFormReceipts uses the site and locale indexes to seek only visible receipts.
func (s *Store) ListFormReceipts(ctx context.Context, site, actor uuid.UUID, after *FormReceiptCursor, limit int) ([]ReviewFormReceipt, error) {
	// The desk can request one lookahead row past its 100-row page.
	if limit < 1 || limit > 101 || (after != nil && (!formKeyPattern.MatchString(after.FormKey) || after.ID == uuid.Nil)) {
		return nil, ErrInvalid
	}
	var result []ReviewFormReceipt
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, err := s.formReviewGrant(ctx, tx, site, actor)
		if err != nil {
			return err
		}
		result, err = s.listFormReceipts(ctx, tx, site, grant.Locale, uuid.Nil, after, limit)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Store) listFormReceipts(ctx context.Context, tx *sql.Tx, site uuid.UUID, locale string, typ uuid.UUID, after *FormReceiptCursor, limit int) ([]ReviewFormReceipt, error) {
	q := "SELECT " + reviewFormReceiptColumns + " FROM form_submissions WHERE site_id=?"
	args := []any{s.id(site)}
	if locale != "" {
		q += " AND submission_locale=?"
		args = append(args, locale)
	}
	if typ != uuid.Nil {
		q += " AND type_id=?"
		args = append(args, s.id(typ))
	}
	if after != nil {
		if s.engine == PostgreSQL {
			q += " AND (form_key,submission_id)>(?,?)"
			args = append(args, after.FormKey, s.id(after.ID))
		} else {
			q += " AND (form_key>? OR (form_key=? AND submission_id>?))"
			args = append(args, after.FormKey, after.FormKey, s.id(after.ID))
		}
	}
	rows, err := tx.QueryContext(ctx, s.bind(q+" ORDER BY form_key,submission_id LIMIT ?"), append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]ReviewFormReceipt, 0, limit)
	for rows.Next() {
		rec, err := scanReviewFormReceipt(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, rec)
	}
	return result, rows.Err()
}

func (s *Store) reviewFormSubmission(ctx context.Context, tx *sql.Tx, site uuid.UUID, key string, id uuid.UUID, scope string, lock bool) (ReviewFormReceipt, []byte, error) {
	q := "SELECT " + reviewFormReceiptColumns + ",fields FROM form_submissions WHERE site_id=? AND form_key=? AND submission_id=?"
	args := []any{s.id(site), key, s.id(id)}
	if scope != "" {
		q += " AND submission_locale=?"
		args = append(args, scope)
	}
	if lock {
		q += " FOR UPDATE"
	}
	var raw []byte
	rec, err := scanReviewFormReceipt(tx.QueryRowContext(ctx, s.bind(q), args...), &raw)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return rec, raw, err
}

func (s *Store) ReviewFormSubmission(ctx context.Context, site, actor uuid.UUID, key string, id uuid.UUID) (FormReceiptDetail, error) {
	var detail FormReceiptDetail
	if !formKeyPattern.MatchString(key) || id == uuid.Nil {
		return detail, ErrInvalid
	}
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, err := s.formReviewGrant(ctx, tx, site, actor)
		if err != nil {
			return err
		}
		rec, raw, err := s.reviewFormSubmission(ctx, tx, site, key, id, grant.Locale, false)
		if err != nil {
			return err
		}
		detail, err = s.formReceiptDetail(ctx, tx, rec, raw)
		return err
	})
	if err != nil {
		return FormReceiptDetail{}, err
	}
	return detail, nil
}

func (s *Store) formReceiptDetail(ctx context.Context, tx *sql.Tx, rec ReviewFormReceipt, raw []byte) (FormReceiptDetail, error) {
	values, err := decodeFieldValues(raw)
	if err != nil {
		return FormReceiptDetail{}, err
	}
	allFields, err := s.retainedSchema(ctx, tx, rec.TypeID, rec.SchemaVersion)
	if err != nil {
		return FormReceiptDetail{}, err
	}
	// The receipt records occurrences, so only include definitions of
	// submitted fields. Current form settings cannot describe old inputs.
	submitted := make(map[uuid.UUID]bool, len(values))
	for _, value := range values {
		submitted[value.FieldID] = true
	}
	fields := make([]FieldDefinition, 0, len(submitted))
	for _, field := range allFields {
		if submitted[field.ID] {
			fields = append(fields, field)
		}
	}
	detail := FormReceiptDetail{ReviewFormReceipt: rec, Fields: fields, Values: values}
	return detail, nil
}

// PromoteFormSubmission serializes on the receipt so the first revision and
// receipt link commit together. A replay never rewrites linked content.
// Permanent content purge clears the link and permits a new promotion.
func (s *Store) PromoteFormSubmission(ctx context.Context, site, actor uuid.UUID, key string, id uuid.UUID, in PromoteFormSubmissionInput) (uuid.UUID, bool, error) {
	if !formKeyPattern.MatchString(key) || id == uuid.Nil {
		return uuid.Nil, false, ErrInvalid
	}
	if in.Locale != "" {
		locale, err := CanonicalLocale(in.Locale)
		if err != nil {
			return uuid.Nil, false, err
		}
		in.Locale = locale
	}
	var contentID uuid.UUID
	var created bool
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, err := s.formReviewGrant(ctx, tx, site, actor)
		if err != nil {
			return err
		}
		return s.promoteFormSubmissionTx(ctx, tx, site, actor, key, id, in, grant, uuid.Nil, &contentID, &created)
	})
	if err != nil {
		return uuid.Nil, false, err
	}
	return contentID, created, nil
}

func (s *Store) promoteFormSubmissionTx(ctx context.Context, tx *sql.Tx, site, actor uuid.UUID, key string, id uuid.UUID, in PromoteFormSubmissionInput, grant UserGrant, typ uuid.UUID, contentID *uuid.UUID, created *bool) error {
	*contentID, *created = uuid.Nil, false
	if !grant.Allows("content.edit", grant.Locale, uuid.Nil) {
		return ErrForbidden
	}
	rec, raw, err := s.reviewFormSubmission(ctx, tx, site, key, id, grant.Locale, true)
	if err != nil {
		return err
	}
	if typ != uuid.Nil && rec.TypeID != typ {
		return ErrNotFound
	}
	if rec.ContentID != nil {
		var locale string
		err := tx.QueryRowContext(ctx, s.bind("SELECT locale FROM content_items WHERE site_id=? AND type_id=? AND content_id=?"),
			s.id(site), s.id(rec.TypeID), s.id(*rec.ContentID)).Scan(&locale)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && !grant.Allows("content.edit", locale, *rec.ContentID)) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if (rec.Locale != "" && rec.Locale != locale) || (in.Locale != "" && in.Locale != locale) {
			return fmt.Errorf("%w: destination locale does not match the linked draft", ErrConflict)
		}
		*contentID, *created = *rec.ContentID, false
		return nil
	}
	locale := rec.Locale
	if locale == "" {
		if in.Locale == "" {
			return fmt.Errorf("%w: destination locale is required for a legacy receipt", ErrInvalid)
		}
		locale = in.Locale
	} else if in.Locale != "" && in.Locale != locale {
		return fmt.Errorf("%w: destination locale does not match the receipt", ErrInvalid)
	}
	if !grant.Allows("content.edit", locale, uuid.Nil) {
		return ErrForbidden
	}
	if strings.TrimSpace(in.Title) == "" || strings.TrimSpace(in.Slug) == "" {
		return fmt.Errorf("%w: draft title and slug are required", ErrInvalid)
	}
	version, err := s.lockFormReceiptType(ctx, tx, site, rec.TypeID)
	if err != nil {
		return err
	}
	values, err := decodeFieldValues(raw)
	if err != nil {
		return err
	}
	if err := s.validateFormReceiptDraft(ctx, tx, rec, version, values); err != nil {
		return err
	}
	body, err := prepareRevisionBody([]byte(`{"format":"pressprout.blocks","version":1,"blocks":[]}`))
	if err != nil {
		return err
	}
	snap, err := s.createDraftFrom(ctx, tx, CreateDraftInput{
		SiteID: site, TypeID: rec.TypeID, OwnerID: actor, EditorID: actor, FieldEditRole: grant.Role,
		Locale: locale, Title: in.Title, Slug: in.Slug, Values: values,
	}, body, nil)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, s.bind("UPDATE form_submissions SET promoted_content_id=? WHERE site_id=? AND form_key=? AND submission_id=?"),
		s.id(snap.ContentID), s.id(site), key, s.id(id)); err != nil {
		return err
	}
	*contentID, *created = snap.ContentID, true
	return nil
}

func (s *Store) validateFormReceiptDraft(ctx context.Context, tx *sql.Tx, rec ReviewFormReceipt, version int64, values []FieldValue) error {
	active, err := s.retainedSchema(ctx, tx, rec.TypeID, version)
	if err != nil {
		return err
	}
	if version != rec.SchemaVersion {
		retained, err := s.retainedSchema(ctx, tx, rec.TypeID, rec.SchemaVersion)
		if err != nil {
			return err
		}
		if !compatibleFormReceiptSchema(retained, active) {
			return fmt.Errorf("%w: this receipt's schema changed; review its values before creating a draft manually", ErrConflict)
		}
	}
	if _, err := validateValues(active, values); err != nil {
		return fmt.Errorf("%w: the receipt cannot fill the current draft schema; review its values before creating a draft manually", ErrConflict)
	}
	return nil
}

// Promotion may use the active schema after label edits and optional additions.
// Keep the previous field definitions intact so no existing control, choice,
// condition, or translation policy can reinterpret a submitted occurrence.
func compatibleFormReceiptSchema(retained, active []FieldDefinition) bool {
	prior := make(map[uuid.UUID]FieldDefinition, len(retained))
	for _, field := range retained {
		prior[field.ID] = field
	}
	for _, field := range active {
		old, existed := prior[field.ID]
		if !existed {
			if field.Required || field.MinRows > 0 || field.LayoutMinRows > 0 {
				return false
			}
			continue
		}
		field.Label = old.Label
		if field != old {
			return false
		}
		delete(prior, field.ID)
	}
	return len(prior) == 0
}

func (s *Store) lockFormReceiptType(ctx context.Context, tx *sql.Tx, site, typeID uuid.UUID) (int64, error) {
	lock := " FOR SHARE"
	if s.engine != PostgreSQL {
		lock = " LOCK IN SHARE MODE"
	}
	var version int64
	err := tx.QueryRowContext(ctx, s.bind("SELECT active_schema_version FROM content_types WHERE site_id=? AND type_id=? AND provisioning_state='active'"+lock),
		s.id(site), s.id(typeID)).Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("%w: the form receipt type is unavailable", ErrConflict)
	}
	return version, err
}
