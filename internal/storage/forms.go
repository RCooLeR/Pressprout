package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

var formKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
var ErrFormRateLimit = errors.New("public form submission limit reached")

// FormDefinition is operator-owned. Field IDs pin its writable surface to a
// retained type schema. Notification addresses never come from a submission.
type FormDefinition struct {
	Key          string               `json:"key"`
	Title        string               `json:"title"`
	Locale       string               `json:"locale"`
	TypeID       uuid.UUID            `json:"type_id"`
	FieldIDs     []uuid.UUID          `json:"field_ids"`
	Enabled      bool                 `json:"enabled"`
	GardenID     uuid.UUID            `json:"garden_id,omitzero"`
	AllGardens   bool                 `json:"all_gardens,omitempty"`
	NotifyFrom   string               `json:"notify_from,omitempty"`
	NotifyTo     string               `json:"notify_to,omitempty"`
	Notification *FormNotificationRef `json:"notification_action,omitempty"`
}

// PublicForm exposes only the active form's presentation and writable fields.
// Delivery settings are available through the operator-only FormStatus path.
type PublicForm struct {
	Key, Title, Locale string
	Version            int64
	Fields             []FieldDefinition
	GardenID           uuid.UUID
	AllGardens         bool
}

type formRow struct {
	version, schema, minute int64
	count                   int
	def                     FormDefinition
	fields                  []FieldDefinition
}

const maxFormFieldsCeiling = 200

func formFields(all []FieldDefinition, ids []uuid.UUID) ([]FieldDefinition, error) {
	return formFieldsWithLimit(all, ids, maxFormFieldsCeiling)
}

func formFieldsWithLimit(all []FieldDefinition, ids []uuid.UUID, maxFields int) ([]FieldDefinition, error) {
	if maxFields < 1 {
		maxFields = 32
	}
	if len(ids) == 0 || len(ids) > maxFields {
		return nil, ErrInvalid
	}
	byID := make(map[uuid.UUID]FieldDefinition, len(all))
	for _, f := range all {
		byID[f.ID] = f
	}
	result := make([]FieldDefinition, 0, len(ids))
	selected := make(map[uuid.UUID]FieldDefinition, len(ids))
	for _, id := range ids {
		f, ok := byID[id]
		if !ok || f.ParentID != uuid.Nil {
			return nil, ErrInvalid
		}
		switch f.Kind {
		case "text", "integer", "decimal", "date", "boolean":
		case "json":
			if !f.ChoiceList || f.Choices == "" {
				return nil, fmt.Errorf("%w: public choice lists require static options", ErrInvalid)
			}
		default:
			return nil, fmt.Errorf("%w: unsupported public input kind", ErrInvalid)
		}
		options, err := f.Choices.Options()
		if err != nil {
			return nil, err
		}
		for _, option := range options {
			// Native form encoding normalizes line breaks in option values.
			if strings.ContainsAny(option.Value, "\r\n") {
				return nil, fmt.Errorf("%w: public choice tokens cannot contain line breaks", ErrInvalid)
			}
		}
		// Desk insertion rules may mention controllers outside the public form.
		// They do not participate in validating a visitor's submitted values.
		f.ConditionalDefaults = ""
		result = append(result, f)
		selected[id] = f
		delete(byID, id)
	}
	// Validate every directly exposed rule against only the form's writable
	// fields. This also covers dependencies of selected controller fields.
	if _, err := compileFieldConditions(result, selected); err != nil {
		return nil, fmt.Errorf("%w: include every conditional controller in the public form", err)
	}
	return result, nil
}

// SaveForm pins the active type schema at this edit. An expected version of
// zero is create-only, so replaying setup cannot overwrite an operator change.
func (s *Store) SaveForm(ctx context.Context, site uuid.UUID, expected int64, def FormDefinition) (int64, error) {
	if site == uuid.Nil || expected < 0 || !formKeyPattern.MatchString(def.Key) || def.TypeID == uuid.Nil ||
		def.Title == "" || len(def.Title) > 200 || !portableText(def.Title) {
		return 0, ErrInvalid
	}
	locale, err := CanonicalLocale(def.Locale)
	if err != nil {
		return 0, err
	}
	def.Locale = locale
	if ref := def.Notification; ref != nil && (!formKeyPattern.MatchString(ref.Key) || ref.Version < 1 || def.NotifyFrom != "" || def.NotifyTo != "") {
		return 0, fmt.Errorf("%w: choose an exact notification action or inline delivery addresses", ErrInvalid)
	}
	if def.NotifyFrom != "" || def.NotifyTo != "" {
		if err = ValidateMailIntent(formMail(site, def, uuid.NewSHA1(site, []byte("validation")))); err != nil {
			return 0, err
		}
	}
	version := expected + 1
	raw, err := json.Marshal(def)
	if err != nil {
		return 0, err
	}
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.requireBuiltinModule(ctx, tx, builtinmodules.Forms); err != nil {
			return err
		}
		var schema int64
		var blob []byte
		err := tx.QueryRowContext(ctx, s.bind(`SELECT sv.schema_version,sv.definition FROM content_types t JOIN schema_versions sv ON
			sv.type_id=t.type_id AND sv.schema_version=t.active_schema_version WHERE t.site_id=? AND t.type_id=? AND t.provisioning_state='active'`),
			s.id(site), s.id(def.TypeID)).Scan(&schema, &blob)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		all, err := decodeSchemaDefinition(blob)
		if err != nil {
			return err
		}
		if _, err = formFieldsWithLimit(all, def.FieldIDs, s.Limits().MaxFormFields); err != nil {
			return err
		}
		if ref := def.Notification; ref != nil {
			if _, err := s.readFormNotification(ctx, tx, site, ref.Key, ref.Version); err != nil {
				return err
			}
		}
		if expected == 0 {
			gardenID, err := s.resolveMediaGardenTx(ctx, tx, site, def.GardenID)
			if err != nil {
				return err
			}
			def.GardenID = gardenID
			raw, err = json.Marshal(def)
			if err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO public_forms(site_id,form_key,version,type_id,schema_version,definition,window_minute,window_count,garden_id,all_gardens)
				VALUES (?,?,1,?,?,?,-1,0,?,?)`), s.id(site), def.Key, s.id(def.TypeID), schema, string(raw), s.id(gardenID), def.AllGardens)
			if uniqueViolation(err) {
				return ErrConflict
			}
			if err != nil {
				return err
			}
			// Claim the live key before reading its last revision. A concurrent
			// delete must have committed before the insert can succeed.
			var previous int64
			err = tx.QueryRowContext(ctx, s.bind("SELECT version FROM deleted_form_versions WHERE site_id=? AND form_key=?"), s.id(site), def.Key).Scan(&previous)
			if errors.Is(err, sql.ErrNoRows) {
				version = 1
				return nil
			}
			if err != nil {
				return err
			}
			version = previous + 1
			if _, err = tx.ExecContext(ctx, s.bind("UPDATE public_forms SET version=? WHERE site_id=? AND form_key=?"), version, s.id(site), def.Key); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, s.bind("DELETE FROM deleted_form_versions WHERE site_id=? AND form_key=?"), s.id(site), def.Key)
			return err
		}
		var existingGarden uuid.UUID
		var existingVersion int64
		err = tx.QueryRowContext(ctx, s.bind(`SELECT version,garden_id FROM public_forms WHERE site_id=? AND form_key=? FOR UPDATE`),
			s.id(site), def.Key).Scan(&existingVersion, &existingGarden)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && existingVersion != expected) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		gardenID := existingGarden
		if def.GardenID != uuid.Nil {
			gardenID, err = s.resolveMediaGardenTx(ctx, tx, site, def.GardenID)
			if err != nil {
				return err
			}
		}
		def.GardenID = gardenID
		raw, err = json.Marshal(def)
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, s.bind(`UPDATE public_forms SET version=version+1,type_id=?,schema_version=?,definition=?,garden_id=?,all_gardens=?
			WHERE site_id=? AND form_key=? AND version=?`), s.id(def.TypeID), schema, string(raw), s.id(gardenID), def.AllGardens, s.id(site), def.Key, expected)
		if err != nil {
			return err
		}
		count, err := res.RowsAffected()
		if err == nil && count == 0 {
			return ErrConflict
		}
		return err
	})
	if err != nil {
		return 0, err
	}
	return version, nil
}

func (s *Store) formRow(ctx context.Context, db rowQueryer, site uuid.UUID, key string, lock bool) (formRow, error) {
	var row formRow
	if site == uuid.Nil || !formKeyPattern.MatchString(key) {
		return row, ErrNotFound
	}
	var raw, schema []byte
	var gardenID uuid.UUID
	var allGardens bool
	q := `SELECT f.version,f.schema_version,f.window_minute,f.window_count,f.definition,f.garden_id,f.all_gardens,sv.definition
		FROM public_forms f JOIN schema_versions sv ON sv.type_id=f.type_id AND sv.schema_version=f.schema_version
		WHERE f.site_id=? AND f.form_key=?`
	if lock {
		// Lock only the mutable form row on PostgreSQL. A shared type schema
		// can serve many unrelated forms concurrently.
		if s.engine == PostgreSQL {
			q += " FOR UPDATE OF f"
		} else {
			// InnoDB supports a lock on the primary form row without locking
			// the immutable schema record joined by the following read.
			var version int64
			if err := db.QueryRowContext(ctx, s.bind("SELECT version FROM public_forms WHERE site_id=? AND form_key=? FOR UPDATE"), s.id(site), key).Scan(&version); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return row, ErrNotFound
				}
				return row, err
			}
		}
	}
	err := db.QueryRowContext(ctx, s.bind(q), s.id(site), key).Scan(&row.version, &row.schema, &row.minute, &row.count, &raw, &gardenID, &allGardens, &schema)
	if errors.Is(err, sql.ErrNoRows) {
		return row, ErrNotFound
	}
	if err != nil {
		return row, err
	}
	if err = json.Unmarshal(raw, &row.def); err != nil {
		return row, err
	}
	row.def.GardenID = gardenID
	row.def.AllGardens = allGardens
	fields, err := decodeSchemaDefinition(schema)
	if err == nil {
		row.fields, err = formFields(fields, row.def.FieldIDs)
	}
	return row, err
}

func (s *Store) PublicForm(ctx context.Context, site uuid.UUID, key string) (PublicForm, error) {
	return s.PublicFormForGarden(ctx, site, uuid.Nil, key)
}

// PublicFormForGarden returns the active public form when it belongs to gardenID
// or is shared with all gardens (when gardenID == uuid.Nil, any enabled form matches).
func (s *Store) PublicFormForGarden(ctx context.Context, site, gardenID uuid.UUID, key string) (PublicForm, error) {
	row, err := s.formRow(ctx, s.db, site, key, false)
	if err != nil {
		return PublicForm{}, err
	}
	if !row.def.Enabled {
		return PublicForm{}, ErrNotFound
	}
	if gardenID != uuid.Nil && !row.def.AllGardens && row.def.GardenID != gardenID {
		return PublicForm{}, ErrNotFound
	}
	return PublicForm{Key: key, Title: row.def.Title, Locale: row.def.Locale, Version: row.version, Fields: row.fields, GardenID: row.def.GardenID, AllGardens: row.def.AllGardens}, nil
}

// formMail builds a form's notification with the built-in text.
func formMail(site uuid.UUID, def FormDefinition, id uuid.UUID) MailIntent {
	return renderFormMail(site, def, id, nil)
}

// formValues translates the public controls into the same typed values the
// editor validates. An unlisted field, even if valid for the type, is denied.
func formValues(fields []FieldDefinition, input map[uuid.UUID]string, submission uuid.UUID) ([]byte, error) {
	seen := 0
	values := make([]FieldValue, 0, len(fields))
	for _, f := range fields {
		raw, ok := input[f.ID]
		if !ok {
			continue
		}
		seen++
		if len(raw) > 16384 {
			return nil, ErrInvalid
		}
		v := FieldValue{FieldID: f.ID, ID: uuid.NewSHA1(submission, f.ID[:]), Kind: f.Kind, State: "scalar", Ordinal: int64(len(values))}
		switch f.Kind {
		case "text":
			v.Text = &raw
		case "integer":
			i, err := strconv.ParseInt(raw, 10, 64)
			if err != nil {
				return nil, ErrInvalid
			}
			v.Integer = &i
		case "decimal":
			v.Decimal = &raw
		case "date":
			v.Date = &raw
		case "boolean":
			if raw != "true" && raw != "false" {
				return nil, ErrInvalid
			}
			b := raw == "true"
			v.Boolean = &b
		case "json":
			if !f.ChoiceList || f.Choices == "" {
				return nil, ErrInvalid
			}
			v.JSON = json.RawMessage(raw)
		default:
			return nil, ErrInvalid
		}
		values = append(values, v)
	}
	if seen != len(input) {
		return nil, ErrInvalid
	}
	return encodeFieldValues(fields, values)
}

type FormReceipt struct {
	ID        uuid.UUID `json:"submission_id"`
	CreatedAt time.Time `json:"created_at"`
}

// FormStatus includes delivery configuration and is for trusted operators.
func (s *Store) FormStatus(ctx context.Context, site uuid.UUID, key string) (FormDefinition, int64, error) {
	row, err := s.formRow(ctx, s.db, site, key, false)
	return row.def, row.version, err
}

// FormReceipts reads metadata only. The primary-key cursor bounds both the
// query and the output even when submissions have large field documents.
func (s *Store) FormReceipts(ctx context.Context, site uuid.UUID, key string, after uuid.UUID, limit int) ([]FormReceipt, error) {
	if site == uuid.Nil || !formKeyPattern.MatchString(key) || limit < 1 || limit > 100 {
		return nil, ErrInvalid
	}
	q := "SELECT submission_id,created_at FROM form_submissions WHERE site_id=? AND form_key=?"
	args := []any{s.id(site), key}
	if after != uuid.Nil {
		q += " AND submission_id>?"
		args = append(args, s.id(after))
	}
	rows, err := s.db.QueryContext(ctx, s.bind(q+" ORDER BY submission_id LIMIT ?"), append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]FormReceipt, 0, limit)
	for rows.Next() {
		var entry FormReceipt
		if err = rows.Scan(&entry.ID, &entry.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, entry)
	}
	return result, rows.Err()
}

func (s *Store) FormSubmission(ctx context.Context, site uuid.UUID, key string, id uuid.UUID) ([]FieldValue, error) {
	if site == uuid.Nil || id == uuid.Nil || !formKeyPattern.MatchString(key) {
		return nil, ErrInvalid
	}
	var raw []byte
	err := s.db.QueryRowContext(ctx, s.bind("SELECT fields FROM form_submissions WHERE site_id=? AND form_key=? AND submission_id=?"),
		s.id(site), key, s.id(id)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return decodeFieldValues(raw)
}

// SubmitForm atomically validates input, reserves admission and enqueues any
// operator-configured notification. A client retry recovers the same receipt.
func (s *Store) SubmitForm(ctx context.Context, site uuid.UUID, key string, version int64, id uuid.UUID, fields map[uuid.UUID]string) (FormReceipt, error) {
	var receipt FormReceipt
	if version < 1 || id == uuid.Nil || len(fields) > max(maxFormFieldsCeiling, s.Limits().MaxFormFields) {
		return receipt, ErrInvalid
	}
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		row, err := s.formRow(ctx, tx, site, key, true)
		if err != nil {
			return err
		}
		if !row.def.Enabled {
			return ErrNotFound
		}
		if row.version != version {
			return ErrConflict
		}
		encoded, err := formValues(row.fields, fields, id)
		if err != nil {
			return err
		}
		hash := sha256.Sum256(encoded)
		fingerprint := hex.EncodeToString(hash[:])
		var prior string
		var priorVersion int64
		err = tx.QueryRowContext(ctx, s.bind("SELECT form_version,fingerprint,created_at FROM form_submissions WHERE site_id=? AND form_key=? AND submission_id=?"),
			s.id(site), key, s.id(id)).Scan(&priorVersion, &prior, &receipt.CreatedAt)
		if err == nil {
			if priorVersion != version || prior != fingerprint {
				return ErrConflict
			}
			receipt.ID = id
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		// Count only committed, distinct submissions. This durable per-form
		// cap is shared by all instances and has constant storage per form.
		// A backward clock adjustment must not reopen the last full window.
		minute := max(now.Unix()/60, row.minute)
		if minute != row.minute {
			row.count = 0
		}
		if row.count >= s.Limits().FormSubmissionsPerMinute {
			return ErrFormRateLimit
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO form_submissions(site_id,form_key,submission_id,form_version,type_id,schema_version,fields,fingerprint,created_at,submission_locale)
			VALUES (?,?,?,?,?,?,?,?,?,?)`), s.id(site), key, s.id(id), version, s.id(row.def.TypeID), row.schema, string(encoded), fingerprint, now, row.def.Locale)
		if err != nil {
			return err
		}
		if row.def.NotifyTo != "" || row.def.Notification != nil {
			message, err := s.formNotificationMail(ctx, tx, site, row.def, id)
			if err != nil {
				return err
			}
			if ref := row.def.Notification; ref != nil {
				// Only a new receipt needs its private action. Replays return above
				// without another lookup or a second dispatch.
				action, err := s.readFormNotification(ctx, tx, site, ref.Key, ref.Version)
				if err != nil {
					return err
				}
				message.From, message.To, message.Subject = action.From, action.To, action.Subject
			}
			if _, err = s.enqueueMailTx(ctx, tx, message); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, s.bind("UPDATE public_forms SET window_minute=?,window_count=? WHERE site_id=? AND form_key=?"), minute, row.count+1, s.id(site), key)
		if err != nil {
			return err
		}
		if err := s.EnqueueWebhookEventTx(ctx, tx, site, "form.submitted", id.String(), map[string]any{
			"form_key":      key,
			"form_version":  version,
			"submission_id": id,
			"locale":        row.def.Locale,
			"submitted_at":  now.Format(time.RFC3339),
		}); err != nil {
			return err
		}
		receipt = FormReceipt{ID: id, CreatedAt: now}
		return nil
	})
	return receipt, err
}
