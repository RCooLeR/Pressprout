package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

// TypeSettings describe how the desk presents a content type: its plural and menu labels,
// a description for other operators, its own admin menu section, the editor boxes the
// type supports and the editor its articles open in, and the permalink template that
// suggests article paths. Those never change public output, so saving them advances no
// publication generation. ArchiveDisabled and ArchiveSlug are the exception: they move the
// type's public archive (see SaveTypeSettings). The registered label, namespace and key stay
// the type's identity and its default archive address.
type TypeSettings struct {
	SingularLabel string `json:"singular_label,omitempty"`
	PluralLabel   string `json:"plural_label,omitempty"`
	MenuLabel     string `json:"menu_label,omitempty"`
	AllItemsLabel string `json:"all_items_label,omitempty"`
	AddNewLabel   string `json:"add_new_label,omitempty"`
	Description   string `json:"description,omitempty"`
	// HideFromMenu keeps the type out of the admin menu; its articles stay in All articles.
	HideFromMenu bool `json:"hide_from_menu,omitempty"`
	// MenuPosition orders the type's menu section among the others, 1 to 99; zero keeps the
	// desk's default place below Media.
	MenuPosition int    `json:"menu_position,omitempty"`
	MenuIcon     string `json:"menu_icon,omitempty"`
	// Supports lists the editor boxes the type offers. Absent means every box; an empty list
	// leaves only the title and the type's fields.
	Supports []string `json:"supports,omitzero"`
	// Editor is the body editor articles of the type open in: "classic" (the default when
	// empty) or "block". Authors can still switch an article whose content allows it.
	Editor string `json:"editor,omitempty"`
	// PathTemplate suggests the path of a new article in the Publish box and in imports,
	// for example "/{locale}/{base}/{slug}" (see ExpandPathTemplate). Empty means
	// "/{locale}/{slug}". A suggestion never moves a published article.
	PathTemplate string `json:"path_template,omitempty"`
	// ArchiveDisabled turns the type's public archive off.
	ArchiveDisabled bool `json:"archive_disabled,omitempty"`
	// ArchiveSlug moves the archive from /_pressprout/{locale}/archive/{namespace}/{key} to
	// /{locale}/{slug}; it is also the {base} of path templates.
	ArchiveSlug string `json:"archive_slug,omitempty"`
}

// TypeSettingsStatus is the versioned settings of one type. Version zero means the settings
// were never saved and every value is the default.
type TypeSettingsStatus struct {
	TypeID   uuid.UUID    `json:"type_id"`
	Version  int64        `json:"version"`
	Settings TypeSettings `json:"settings"`
}

// TypeSupports are the editor boxes a type can switch off, in the order the desk lists them.
var TypeSupports = []string{"editor", "featured_image", "categories", "tags", "seo", "discussion"}

// TypeEditors are the body editors a type can open its articles in.
var TypeEditors = []string{"classic", "block"}

const (
	maxTypeLabelRunes       = 160
	maxTypeMenuLabelRunes   = 64
	maxTypeDescriptionRunes = 1000
	maxTypeSettingsBytes    = 8 << 10
)

var typeMenuIcon = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

func validTypeLabel(value string, limit int, multiline bool) bool {
	if value == "" {
		return true
	}
	return portableText(value) && strings.TrimSpace(value) == value && utf8.RuneCountInString(value) <= limit &&
		strings.IndexFunc(value, func(r rune) bool { return unicode.IsControl(r) && !(multiline && r == '\n') }) < 0
}

// ValidateTypeSettings checks the limits the desk and the API share.
func ValidateTypeSettings(settings TypeSettings) error {
	for _, label := range []string{settings.SingularLabel, settings.PluralLabel, settings.AllItemsLabel, settings.AddNewLabel} {
		if !validTypeLabel(label, maxTypeLabelRunes, false) {
			return fmt.Errorf("%w: type labels are trimmed text of at most %d characters", ErrInvalid, maxTypeLabelRunes)
		}
	}
	if !validTypeLabel(settings.MenuLabel, maxTypeMenuLabelRunes, false) {
		return fmt.Errorf("%w: the menu label is trimmed text of at most %d characters", ErrInvalid, maxTypeMenuLabelRunes)
	}
	if !validTypeLabel(settings.Description, maxTypeDescriptionRunes, true) {
		return fmt.Errorf("%w: the description is trimmed text of at most %d characters", ErrInvalid, maxTypeDescriptionRunes)
	}
	if settings.MenuPosition < 0 || settings.MenuPosition > 99 {
		return fmt.Errorf("%w: the menu position is from 1 to 99", ErrInvalid)
	}
	if settings.MenuIcon != "" && !typeMenuIcon.MatchString(settings.MenuIcon) {
		return fmt.Errorf("%w: the menu icon is a lowercase icon name", ErrInvalid)
	}
	seen := make(map[string]bool, len(settings.Supports))
	for _, box := range settings.Supports {
		if !slices.Contains(TypeSupports, box) || seen[box] {
			return fmt.Errorf("%w: supports lists distinct editor boxes", ErrInvalid)
		}
		seen[box] = true
	}
	if settings.Editor != "" && !slices.Contains(TypeEditors, settings.Editor) {
		return fmt.Errorf("%w: the editor is classic or block", ErrInvalid)
	}
	if err := ValidatePathTemplate(settings.PathTemplate); err != nil {
		return err
	}
	if err := validateArchiveSlug(settings.ArchiveSlug); err != nil {
		return err
	}
	if settings.ArchiveDisabled && settings.ArchiveSlug != "" {
		return fmt.Errorf("%w: a type without an archive has no archive slug", ErrInvalid)
	}
	return nil
}

func decodeTypeSettings(raw []byte) (TypeSettings, error) {
	var settings TypeSettings
	if err := json.Unmarshal(raw, &settings); err != nil {
		return TypeSettings{}, fmt.Errorf("%w: stored type settings are unreadable", ErrInvalid)
	}
	return settings, ValidateTypeSettings(settings)
}

const readTypeSettings = `SELECT t.provisioning_state,s.version,s.settings FROM content_types t
	LEFT JOIN content_type_settings s ON s.site_id=t.site_id AND s.type_id=t.type_id
	WHERE t.site_id=? AND t.type_id=?`

func scanTypeSettings(typeID uuid.UUID, row *sql.Row) (TypeSettingsStatus, error) {
	status := TypeSettingsStatus{TypeID: typeID}
	var state string
	var version sql.NullInt64
	var raw []byte
	err := row.Scan(&state, &version, &raw)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && state != "active") {
		return TypeSettingsStatus{}, ErrNotFound
	}
	if err != nil {
		return TypeSettingsStatus{}, err
	}
	if version.Valid {
		status.Version = version.Int64
		status.Settings, err = decodeTypeSettings(raw)
	}
	return status, err
}

// TypeSettings reads the settings of one active type.
func (s *Store) TypeSettings(ctx context.Context, site, typeID uuid.UUID) (TypeSettingsStatus, error) {
	if site == uuid.Nil || typeID == uuid.Nil {
		return TypeSettingsStatus{}, ErrInvalid
	}
	return scanTypeSettings(typeID, s.db.QueryRowContext(ctx, s.bind(readTypeSettings), s.id(site), s.id(typeID)))
}

// SaveTypeSettings replaces the settings of an active type when expected names the current
// version (zero before the first save). Saving the same settings keeps the version. A changed
// archive state moves the public archive in the same transaction (moveTypeArchive): the old
// slug redirects, and cached pages and listings stop matching.
func (s *Store) SaveTypeSettings(ctx context.Context, site, typeID uuid.UUID, expected int64, settings TypeSettings) (TypeSettingsStatus, error) {
	if site == uuid.Nil || typeID == uuid.Nil || expected < 0 || expected == math.MaxInt64 {
		return TypeSettingsStatus{}, ErrInvalid
	}
	if err := ValidateTypeSettings(settings); err != nil {
		return TypeSettingsStatus{}, err
	}
	raw, err := json.Marshal(settings)
	if err != nil || len(raw) > maxTypeSettingsBytes {
		return TypeSettingsStatus{}, fmt.Errorf("%w: type settings exceed their size limit", ErrInvalid)
	}
	var saved TypeSettingsStatus
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		// Only the settings row is locked: the type row is the schema and publication lock.
		var state string
		err := tx.QueryRowContext(ctx, s.bind(`SELECT provisioning_state FROM content_types WHERE site_id=? AND type_id=?`),
			s.id(site), s.id(typeID)).Scan(&state)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && state != "active") {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		var version int64
		var stored []byte
		err = tx.QueryRowContext(ctx, s.bind(`SELECT version,settings FROM content_type_settings WHERE site_id=? AND type_id=? FOR UPDATE`),
			s.id(site), s.id(typeID)).Scan(&version, &stored)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if version != expected {
			return ErrConflict
		}
		saved = TypeSettingsStatus{TypeID: typeID, Version: expected + 1, Settings: settings}
		if expected == 0 {
			_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO content_type_settings(site_id,type_id,version,settings) VALUES (?,?,?,?)`),
				s.id(site), s.id(typeID), saved.Version, string(raw))
			if uniqueViolation(err) {
				return ErrConflict
			}
			if err != nil {
				return err
			}
			return s.moveTypeArchive(ctx, tx, site, typeID, TypeSettings{}, settings)
		}
		current, err := decodeTypeSettings(stored)
		if err != nil {
			return err
		}
		old, err := json.Marshal(current)
		if err != nil {
			return err
		}
		if string(old) == string(raw) {
			saved.Version = expected
			return nil
		}
		if err := s.moveTypeArchive(ctx, tx, site, typeID, current, settings); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE content_type_settings SET version=?,settings=? WHERE site_id=? AND type_id=? AND version=?`),
			saved.Version, string(raw), s.id(site), s.id(typeID), expected)
		return err
	})
	if err != nil {
		return TypeSettingsStatus{}, err
	}
	return saved, nil
}
