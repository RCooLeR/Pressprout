package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"

	"github.com/google/uuid"
)

// EditorPreferences are one desk user's edit screen layout, kept on the server so it follows
// the user between browsers: the postbox order, collapsed, opened and hidden boxes per content
// type ("default" applies to types without their own layout), and the classic or block editor
// the user last chose per article, newest first. They never change content or public output.
type EditorPreferences struct {
	Boxes   map[string]PostBoxLayout `json:"boxes,omitempty"`
	Editors []ArticleEditorChoice    `json:"editors,omitempty"`
}

// PostBoxLayout is the reader's arrangement of edit screen boxes. Opened lists boxes that
// start collapsed (a tool box, a collapsed field group) which the reader opened; Shown lists
// boxes that start hidden (the raw field values) which the reader turned on.
type PostBoxLayout struct {
	Order     []string `json:"order,omitempty"`
	Collapsed []string `json:"collapsed,omitempty"`
	Opened    []string `json:"opened,omitempty"`
	Hidden    []string `json:"hidden,omitempty"`
	Shown     []string `json:"shown,omitempty"`
}

// ArticleEditorChoice remembers the body editor a user switched one article to.
type ArticleEditorChoice struct {
	ContentID uuid.UUID `json:"content_id"`
	Editor    string    `json:"editor"`
}

// UserPreferencesStatus is a versioned preference document. Version zero means the user
// never saved one and every value is the default.
type UserPreferencesStatus[T any] struct {
	Version     int64 `json:"version"`
	Preferences T     `json:"preferences"`
}

const (
	EditorPreferencesKey      = "editor"
	MaxEditorLayouts          = 256
	MaxEditorBoxIDs           = 128
	MaxEditorChoices          = 200
	maxUserPreferencesBytes   = 64 << 10
	editorLayoutDefaultKey    = "default"
	retainedPreferenceFactor  = retainedJSONExpansion
	userPreferenceKeyMaxBytes = 32
)

var editorBoxID = regexp.MustCompile(`^[a-z0-9][a-z0-9:_-]{0,127}$`)

// ValidateEditorPreferences bounds the document so a desk bug cannot grow it without limit.
func ValidateEditorPreferences(p EditorPreferences) error {
	if len(p.Boxes) > MaxEditorLayouts || len(p.Editors) > MaxEditorChoices {
		return fmt.Errorf("%w: too many editor preferences", ErrInvalid)
	}
	for key, layout := range p.Boxes {
		if key != editorLayoutDefaultKey {
			id, err := uuid.Parse(key)
			if err != nil || id == uuid.Nil || id.String() != key {
				return fmt.Errorf("%w: editor layouts are keyed by content type ID or default", ErrInvalid)
			}
		}
		for _, list := range [][]string{layout.Order, layout.Collapsed, layout.Opened, layout.Hidden, layout.Shown} {
			if len(list) > MaxEditorBoxIDs {
				return fmt.Errorf("%w: too many editor boxes", ErrInvalid)
			}
			seen := make(map[string]bool, len(list))
			for _, box := range list {
				if !editorBoxID.MatchString(box) || seen[box] {
					return fmt.Errorf("%w: invalid or repeated editor box", ErrInvalid)
				}
				seen[box] = true
			}
		}
	}
	seen := make(map[uuid.UUID]bool, len(p.Editors))
	for _, choice := range p.Editors {
		if choice.ContentID == uuid.Nil || seen[choice.ContentID] || (choice.Editor != "classic" && choice.Editor != "block") {
			return fmt.Errorf("%w: invalid editor choice", ErrInvalid)
		}
		seen[choice.ContentID] = true
	}
	return nil
}

func decodeEditorPreferences(raw []byte) (EditorPreferences, error) {
	var p EditorPreferences
	if len(raw) > retainedPreferenceFactor*maxUserPreferencesBytes || json.Unmarshal(raw, &p) != nil {
		return EditorPreferences{}, fmt.Errorf("%w: malformed retained editor preferences", ErrInvalid)
	}
	return p, ValidateEditorPreferences(p)
}

// EditorPreferencesOf reads one user's editor preferences.
func (s *Store) EditorPreferencesOf(ctx context.Context, site, user uuid.UUID) (UserPreferencesStatus[EditorPreferences], error) {
	version, raw, err := s.userPreferences(ctx, site, user, EditorPreferencesKey)
	if err != nil || version == 0 {
		return UserPreferencesStatus[EditorPreferences]{}, err
	}
	p, err := decodeEditorPreferences(raw)
	return UserPreferencesStatus[EditorPreferences]{Version: version, Preferences: p}, err
}

// SaveEditorPreferences replaces one user's editor preferences when expected is the stored
// version (zero before the first save). An unchanged document keeps its version.
func (s *Store) SaveEditorPreferences(ctx context.Context, site, user uuid.UUID, expected int64, p EditorPreferences) (UserPreferencesStatus[EditorPreferences], error) {
	if err := ValidateEditorPreferences(p); err != nil {
		return UserPreferencesStatus[EditorPreferences]{}, err
	}
	raw, err := json.Marshal(p)
	if err != nil || len(raw) > maxUserPreferencesBytes {
		return UserPreferencesStatus[EditorPreferences]{}, fmt.Errorf("%w: editor preferences exceed their size limit", ErrInvalid)
	}
	version, err := s.saveUserPreferences(ctx, site, user, EditorPreferencesKey, expected, raw, func(stored []byte) ([]byte, error) {
		current, err := decodeEditorPreferences(stored)
		if err != nil {
			return nil, err
		}
		return json.Marshal(current)
	})
	if err != nil {
		return UserPreferencesStatus[EditorPreferences]{}, err
	}
	return UserPreferencesStatus[EditorPreferences]{Version: version, Preferences: p}, nil
}

func (s *Store) userPreferences(ctx context.Context, site, user uuid.UUID, key string) (int64, []byte, error) {
	if site == uuid.Nil || user == uuid.Nil || key == "" || len(key) > userPreferenceKeyMaxBytes {
		return 0, nil, ErrInvalid
	}
	var version int64
	var raw []byte
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT version,preferences FROM site_user_preferences
		WHERE site_id=? AND user_id=? AND preference_key=?`), s.id(site), s.id(user), key).Scan(&version, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil, s.siteUserExists(ctx, s.db, site, user)
	}
	return version, raw, err
}

func (s *Store) siteUserExists(ctx context.Context, q rowQueryer, site, user uuid.UUID) error {
	var found int
	err := q.QueryRowContext(ctx, s.bind(`SELECT 1 FROM site_users WHERE site_id=? AND user_id=?`), s.id(site), s.id(user)).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// saveUserPreferences stores raw under the expected version. canonical re-encodes the stored
// document so an unchanged save keeps its version.
func (s *Store) saveUserPreferences(ctx context.Context, site, user uuid.UUID, key string, expected int64, raw []byte,
	canonical func([]byte) ([]byte, error)) (int64, error) {
	if site == uuid.Nil || user == uuid.Nil || key == "" || len(key) > userPreferenceKeyMaxBytes || expected < 0 || expected == math.MaxInt64 {
		return 0, ErrInvalid
	}
	saved := expected + 1
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var version int64
		var stored []byte
		err := tx.QueryRowContext(ctx, s.bind(`SELECT version,preferences FROM site_user_preferences
			WHERE site_id=? AND user_id=? AND preference_key=? FOR UPDATE`), s.id(site), s.id(user), key).Scan(&version, &stored)
		if errors.Is(err, sql.ErrNoRows) {
			if err := s.siteUserExists(ctx, tx, site, user); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		if version != expected {
			return ErrConflict
		}
		if expected == 0 {
			_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO site_user_preferences(site_id,user_id,preference_key,version,preferences)
				VALUES (?,?,?,?,?)`), s.id(site), s.id(user), key, saved, string(raw))
			if uniqueViolation(err) {
				return ErrConflict
			}
			return err
		}
		old, err := canonical(stored)
		if err != nil {
			return err
		}
		if string(old) == string(raw) {
			saved = expected
			return nil
		}
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE site_user_preferences SET version=?,preferences=?
			WHERE site_id=? AND user_id=? AND preference_key=? AND version=?`), saved, string(raw), s.id(site), s.id(user), key, expected)
		return err
	})
	return saved, err
}
