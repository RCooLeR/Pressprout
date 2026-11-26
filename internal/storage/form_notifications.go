package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"

	"github.com/google/uuid"
)

// FormNotificationRef pins an operator-approved recipient and subject. A new
// revision of the shared action takes effect only after a form adopts it.
type FormNotificationRef struct {
	Key     string `json:"key"`
	Version int64  `json:"version"`
}

type FormNotification struct {
	FormNotificationRef
	From    string `json:"from"`
	To      string `json:"to"`
	Subject string `json:"subject"`
}

func (n FormNotification) valid() bool {
	return formKeyPattern.MatchString(n.Key) && n.Version > 0 &&
		ValidMailAddress(n.From) && ValidMailAddress(n.To) && mailLine(n.Subject, 512)
}

// DefineFormNotification appends a revision. The unique key also arbitrates
// two writers that both observed the same current version.
func (s *Store) DefineFormNotification(ctx context.Context, site uuid.UUID, expected int64, next FormNotification) (FormNotification, error) {
	if site == uuid.Nil || expected < 0 || expected == math.MaxInt64 {
		return FormNotification{}, ErrInvalid
	}
	next.Version = expected + 1
	if !next.valid() {
		return FormNotification{}, ErrInvalid
	}
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		// For create-only, the insertion itself checks the initial version.
		if expected > 0 {
			current, err := s.readFormNotification(ctx, tx, site, next.Key, 0)
			if errors.Is(err, ErrNotFound) || (err == nil && current.Version != expected) {
				return ErrConflict
			}
			if err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO form_notification_actions
			(site_id,action_key,version,sender,recipient,subject) VALUES (?,?,?,?,?,?)`),
			s.id(site), next.Key, next.Version, next.From, next.To, next.Subject)
		if uniqueViolation(err) {
			return ErrConflict
		}
		return err
	})
	if err != nil {
		return FormNotification{}, err
	}
	return next, nil
}

// FormNotification reads an exact retained version or the latest when version
// is zero. Only trusted operator workflows may disclose these addresses.
func (s *Store) FormNotification(ctx context.Context, site uuid.UUID, key string, version int64) (FormNotification, error) {
	return s.readFormNotification(ctx, s.db, site, key, version)
}

// ListFormNotifications returns one current revision per key. Routing addresses
// stay out of the catalog and are available through the operator's show command.
func (s *Store) ListFormNotifications(ctx context.Context, site uuid.UUID, after string, limit int) ([]FormNotificationRef, error) {
	if site == uuid.Nil || (after != "" && !formKeyPattern.MatchString(after)) || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT action_key,MAX(version) FROM form_notification_actions
		WHERE site_id=? AND action_key>? GROUP BY action_key ORDER BY action_key LIMIT ?`), s.id(site), after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	page := make([]FormNotificationRef, 0, limit)
	for rows.Next() {
		var ref FormNotificationRef
		if err := rows.Scan(&ref.Key, &ref.Version); err != nil {
			return nil, err
		}
		page = append(page, ref)
	}
	return page, rows.Err()
}

func (s *Store) readFormNotification(ctx context.Context, db rowQueryer, site uuid.UUID, key string, version int64) (FormNotification, error) {
	if site == uuid.Nil || !formKeyPattern.MatchString(key) || version < 0 {
		return FormNotification{}, ErrInvalid
	}
	q := `SELECT version,sender,recipient,subject FROM form_notification_actions WHERE site_id=? AND action_key=?`
	args := []any{s.id(site), key}
	if version > 0 {
		q += " AND version=?"
		args = append(args, version)
	} else {
		q += " ORDER BY version DESC LIMIT 1"
	}
	action := FormNotification{FormNotificationRef: FormNotificationRef{Key: key}}
	err := db.QueryRowContext(ctx, s.bind(q), args...).Scan(&action.Version, &action.From, &action.To, &action.Subject)
	if errors.Is(err, sql.ErrNoRows) {
		return FormNotification{}, ErrNotFound
	}
	if err != nil {
		return FormNotification{}, err
	}
	return action, nil
}

// VerifyFormNotifications checks the immutable history and every retained
// binding during recovery. Both scans stream rows, and the binding scan joins
// on the full action key so it does not need one lookup per form.
func (s *Store) VerifyFormNotifications(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT site_id,action_key,version,sender,recipient,subject FROM form_notification_actions
		ORDER BY site_id,action_key,version`)
	if err != nil {
		return err
	}
	var lastSite uuid.UUID
	var last FormNotificationRef
	for rows.Next() {
		var site uuid.UUID
		var action FormNotification
		if err := rows.Scan(&site, &action.Key, &action.Version, &action.From, &action.To, &action.Subject); err != nil {
			rows.Close()
			return err
		}
		want := int64(1)
		if site == lastSite && action.Key == last.Key {
			want = last.Version + 1
		}
		if site == uuid.Nil || action.Version != want || !action.valid() {
			rows.Close()
			return errors.New("invalid retained form notification action")
		}
		lastSite, last = site, action.FormNotificationRef
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	key := "JSON_UNQUOTE(JSON_EXTRACT(f.definition,'$.notification_action.key'))"
	version := "CAST(JSON_UNQUOTE(JSON_EXTRACT(f.definition,'$.notification_action.version')) AS SIGNED)"
	present := "JSON_EXTRACT(f.definition,'$.notification_action') IS NOT NULL"
	if s.engine == PostgreSQL {
		key = "f.definition->'notification_action'->>'key'"
		version = "(f.definition->'notification_action'->>'version')::bigint"
		present = "f.definition->'notification_action' IS NOT NULL"
	}
	rows, err = s.db.QueryContext(ctx, `SELECT f.definition,n.version FROM public_forms f LEFT JOIN form_notification_actions n
		ON n.site_id=f.site_id AND n.action_key=`+key+" AND n.version="+version+" WHERE "+present)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		var resolved sql.NullInt64
		if err := rows.Scan(&raw, &resolved); err != nil {
			return err
		}
		var def FormDefinition
		if err := json.Unmarshal(raw, &def); err != nil || !resolved.Valid || def.Notification == nil ||
			def.Notification.Version != resolved.Int64 || !formKeyPattern.MatchString(def.Notification.Key) || def.NotifyFrom != "" || def.NotifyTo != "" {
			return errors.New("public form refers to an invalid notification action")
		}
	}
	return rows.Err()
}
