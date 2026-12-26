package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

type FormReceiptCursor struct {
	FormKey string
	ID      uuid.UUID
}

// FormReceiptFilter narrows receipts to one form and to a period from Start up to, but not
// including, End. Zero values leave a side open.
type FormReceiptFilter struct {
	FormKey    string
	Start, End time.Time
}

func (f FormReceiptFilter) valid() bool {
	return (f.FormKey == "" || formKeyPattern.MatchString(f.FormKey)) && (f.Start.IsZero() || f.End.IsZero() || f.Start.Before(f.End))
}

func (c *FormReceiptCursor) valid() bool {
	return c == nil || formKeyPattern.MatchString(c.FormKey) && c.ID != uuid.Nil
}

// FormReceiptPeriod resolves a filter whose dates are days in the site time zone.
func (s *Store) FormReceiptPeriod(ctx context.Context, site uuid.UUID, form, start, end string) (FormReceiptFilter, error) {
	from, before, err := s.sitePeriod(ctx, site, start, end)
	return FormReceiptFilter{FormKey: form, Start: from, End: before}, err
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

const reviewFormReceiptColumns = "fs.form_key,fs.submission_id,fs.created_at,fs.form_version,fs.type_id,fs.schema_version,fs.submission_locale,fs.promoted_content_id"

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
	case !grant.Access().Anywhere(CapForms):
		return UserGrant{}, ErrForbidden
	}
	return grant, nil
}

// ListFormReceipts uses the site and locale indexes to seek only visible receipts.
func (s *Store) ListFormReceipts(ctx context.Context, site, actor uuid.UUID, after *FormReceiptCursor, limit int) ([]ReviewFormReceipt, error) {
	// The desk can request one lookahead row past its 100-row page.
	if limit < 1 || limit > 101 || !after.valid() {
		return nil, ErrInvalid
	}
	var result []ReviewFormReceipt
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, err := s.formReviewGrant(ctx, tx, site, actor)
		if err != nil {
			return err
		}
		result, err = s.listFormReceipts(ctx, tx, site, grant.Access().Reach(CapForms), uuid.Nil, FormReceiptFilter{}, after, limit)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// queryFormReceipts seeks one page in form and submission order. That order never changes for a
// stored receipt, so pages neither repeat nor skip one while new receipts arrive.
func (s *Store) queryFormReceipts(ctx context.Context, tx *sql.Tx, columns string, site uuid.UUID, reach Reach, typ uuid.UUID, filter FormReceiptFilter, after *FormReceiptCursor, limit int) (*sql.Rows, error) {
	q := "SELECT " + columns + " FROM form_submissions fs JOIN public_forms pf ON pf.site_id=fs.site_id AND pf.form_key=fs.form_key WHERE fs.site_id=?"
	args := []any{s.id(site)}
	if clause, rArgs := s.reachFormSubmissionWhere(reach, "pf", "fs"); clause != "" {
		q += " AND " + clause
		args = append(args, rArgs...)
	}
	if typ != uuid.Nil {
		q += " AND fs.type_id=?"
		args = append(args, s.id(typ))
	}
	if filter.FormKey != "" {
		q += " AND fs.form_key=?"
		args = append(args, filter.FormKey)
	}
	if !filter.Start.IsZero() {
		q += " AND fs.created_at>=?"
		args = append(args, filter.Start)
	}
	if !filter.End.IsZero() {
		q += " AND fs.created_at<?"
		args = append(args, filter.End)
	}
	if after != nil {
		if s.engine == PostgreSQL {
			q += " AND (fs.form_key,fs.submission_id)>(?,?)"
			args = append(args, after.FormKey, s.id(after.ID))
		} else {
			q += " AND (fs.form_key>? OR (fs.form_key=? AND fs.submission_id>?))"
			args = append(args, after.FormKey, after.FormKey, s.id(after.ID))
		}
	}
	return tx.QueryContext(ctx, s.bind(q+" ORDER BY fs.form_key,fs.submission_id LIMIT ?"), append(args, limit)...)
}

func (s *Store) listFormReceipts(ctx context.Context, tx *sql.Tx, site uuid.UUID, reach Reach, typ uuid.UUID, filter FormReceiptFilter, after *FormReceiptCursor, limit int) ([]ReviewFormReceipt, error) {
	rows, err := s.queryFormReceipts(ctx, tx, reviewFormReceiptColumns, site, reach, typ, filter, after, limit)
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

// listFormReceiptDetails reads the submitted fields of one page of receipts.
func (s *Store) listFormReceiptDetails(ctx context.Context, tx *sql.Tx, site uuid.UUID, reach Reach, typ uuid.UUID, filter FormReceiptFilter, after *FormReceiptCursor, limit int) ([]FormReceiptDetail, error) {
	rows, err := s.queryFormReceipts(ctx, tx, reviewFormReceiptColumns+",fs.fields", site, reach, typ, filter, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var receipts []ReviewFormReceipt
	var documents [][]byte
	for rows.Next() {
		var raw []byte
		rec, err := scanReviewFormReceipt(rows, &raw)
		if err != nil {
			return nil, err
		}
		receipts, documents = append(receipts, rec), append(documents, raw)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	type schemaKey struct {
		typ     uuid.UUID
		version int64
	}
	schemas := map[schemaKey][]FieldDefinition{}
	result := make([]FormReceiptDetail, 0, len(receipts))
	for i, rec := range receipts {
		key := schemaKey{rec.TypeID, rec.SchemaVersion}
		schema, ok := schemas[key]
		if !ok {
			if schema, err = s.retainedSchema(ctx, tx, rec.TypeID, rec.SchemaVersion); err != nil {
				return nil, err
			}
			schemas[key] = schema
		}
		detail, err := formReceiptFields(rec, documents[i], schema)
		if err != nil {
			return nil, err
		}
		result = append(result, detail)
	}
	return result, nil
}

func (s *Store) reviewFormSubmission(ctx context.Context, tx *sql.Tx, site uuid.UUID, key string, id uuid.UUID, reach Reach, lock bool) (ReviewFormReceipt, []byte, error) {
	q := "SELECT " + reviewFormReceiptColumns + ",fs.fields FROM form_submissions fs JOIN public_forms pf ON pf.site_id=fs.site_id AND pf.form_key=fs.form_key WHERE fs.site_id=? AND fs.form_key=? AND fs.submission_id=?"
	args := []any{s.id(site), key, s.id(id)}
	if clause, rArgs := s.reachFormSubmissionWhere(reach, "pf", "fs"); clause != "" {
		q += " AND " + clause
		args = append(args, rArgs...)
	}
	if lock {
		if s.engine == PostgreSQL {
			q += " FOR UPDATE OF fs"
		} else {
			q += " FOR UPDATE"
		}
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
		rec, raw, err := s.reviewFormSubmission(ctx, tx, site, key, id, grant.Access().Reach(CapForms), false)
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
	schema, err := s.retainedSchema(ctx, tx, rec.TypeID, rec.SchemaVersion)
	if err != nil {
		return FormReceiptDetail{}, err
	}
	return formReceiptFields(rec, raw, schema)
}

func formReceiptFields(rec ReviewFormReceipt, raw []byte, schema []FieldDefinition) (FormReceiptDetail, error) {
	values, err := decodeFieldValues(raw)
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
	for _, field := range schema {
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
		return s.promoteFormSubmissionTx(ctx, tx, site, actor, key, id, in, grant.Access(), grant.Access().Reach(CapForms), "", uuid.Nil, &contentID, &created)
	})
	if err != nil {
		return uuid.Nil, false, err
	}
	return contentID, created, nil
}

func (s *Store) promoteFormSubmissionTx(ctx context.Context, tx *sql.Tx, site, actor uuid.UUID, key string, id uuid.UUID, in PromoteFormSubmissionInput, acc Access, formsReach Reach, localeLimit string, typ uuid.UUID, contentID *uuid.UUID, created *bool) error {
	*contentID, *created = uuid.Nil, false
	if !acc.Anywhere(CapContent) {
		return ErrForbidden
	}
	rec, raw, err := s.reviewFormSubmission(ctx, tx, site, key, id, formsReach, true)
	if err != nil {
		return err
	}
	if typ != uuid.Nil && rec.TypeID != typ {
		return ErrNotFound
	}
	if rec.ContentID != nil {
		var gardenID, ownerID uuid.UUID
		var locale string
		err := tx.QueryRowContext(ctx, s.bind("SELECT garden_id,owner_id,locale FROM content_items WHERE site_id=? AND type_id=? AND content_id=?"),
			s.id(site), s.id(rec.TypeID), s.id(*rec.ContentID)).Scan(&gardenID, &ownerID, &locale)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && !acc.Item(CapContent, TargetFor(gardenID, locale, rec.TypeID, ownerID))) {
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
	var formGarden uuid.UUID
	err = tx.QueryRowContext(ctx, s.bind("SELECT garden_id FROM public_forms WHERE site_id=? AND form_key=?"),
		s.id(site), key).Scan(&formGarden)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	destGarden, err := s.resolveMediaGardenTx(ctx, tx, site, formGarden)
	if err != nil {
		return err
	}
	if !acc.Item(CapContent, TargetFor(destGarden, locale, rec.TypeID, actor)) || (localeLimit != "" && localeLimit != locale) {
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
		SiteID: site, GardenID: destGarden, TypeID: rec.TypeID, OwnerID: actor, EditorID: actor,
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
