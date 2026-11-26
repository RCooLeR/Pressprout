package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"

	"github.com/google/uuid"
)

// TaxonomyFieldGroupSummary identifies an operator-defined field group.
type TaxonomyFieldGroupSummary struct {
	Kind    string `json:"kind"`
	Key     string `json:"key"`
	Title   string `json:"title"`
	Version int64  `json:"version"`
}

// TaxonomyFieldGroupDefinition is shared by all editions of the group.
type TaxonomyFieldGroupDefinition struct {
	TaxonomyFieldGroupSummary
	Fields []FieldDefinition `json:"fields"`
}

// TaxonomyFieldEdition contains private values for one exact term localization.
// Version zero identifies an edition that has never been saved.
type TaxonomyFieldEdition struct {
	Group   TaxonomyFieldGroupDefinition `json:"group"`
	TermID  uuid.UUID                    `json:"term_id"`
	Locale  string                       `json:"locale"`
	Version int64                        `json:"version"`
	Values  []FieldValue                 `json:"values"`
}

const readTaxonomyFieldGroup = `SELECT title,version,definition FROM taxonomy_field_groups WHERE site_id=? AND kind=? AND group_key=?`

func taxonomyFieldGroup(kind, key string) TaxonomyFieldGroupDefinition {
	return TaxonomyFieldGroupDefinition{TaxonomyFieldGroupSummary: TaxonomyFieldGroupSummary{Kind: kind, Key: key}}
}

func scanTaxonomyFieldGroup(kind, key string, row *sql.Row) (TaxonomyFieldGroupDefinition, error) {
	group := taxonomyFieldGroup(kind, key)
	var raw []byte
	err := row.Scan(&group.Title, &group.Version, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return TaxonomyFieldGroupDefinition{}, ErrNotFound
	}
	if err != nil {
		return TaxonomyFieldGroupDefinition{}, err
	}
	group.Fields, err = decodePrivateFieldDefinition(raw)
	return group, err
}

// DefineTaxonomyFieldGroup creates or updates an operator-owned definition.
// All saved editions must remain valid without rewriting field identities.
func (s *Store) DefineTaxonomyFieldGroup(ctx context.Context, site uuid.UUID, kind string, expected int64,
	def TaxonomyFieldGroupDefinition) (TaxonomyFieldGroupDefinition, error) {
	if site == uuid.Nil || !taxonomyKind(kind) || (def.Kind != "" && def.Kind != kind) ||
		!ValidOptionPageKey(def.Key) || !validOptionPageTitle(def.Title) || expected < 0 || expected == math.MaxInt64 {
		return TaxonomyFieldGroupDefinition{}, ErrInvalid
	}
	if def.Fields == nil {
		def.Fields = []FieldDefinition{}
	}
	raw, err := encodePrivateFieldDefinition(def.Fields)
	if err != nil {
		return TaxonomyFieldGroupDefinition{}, err
	}
	def.Kind = kind
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		def.Version = expected + 1
		if expected == 0 {
			_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO taxonomy_field_groups(site_id,kind,group_key,title,version,definition)
				VALUES (?,?,?,?,?,?)`), s.id(site), kind, def.Key, def.Title, def.Version, string(raw))
			if uniqueViolation(err) {
				return ErrConflict
			}
			return err
		}
		current, err := scanTaxonomyFieldGroup(kind, def.Key,
			tx.QueryRowContext(ctx, s.bind(readTaxonomyFieldGroup+` FOR UPDATE`), s.id(site), kind, def.Key))
		if errors.Is(err, ErrNotFound) || (err == nil && current.Version != expected) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		old, err := json.Marshal(current.Fields)
		if err != nil {
			return err
		}
		if !bytes.Equal(old, raw) {
			if err := s.verifyCompatibleTaxonomyEditions(ctx, tx, site, def); err != nil {
				return err
			}
		} else if current.Title == def.Title {
			def.Version = expected
			return nil
		}
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE taxonomy_field_groups SET title=?,version=?,definition=?
			WHERE site_id=? AND kind=? AND group_key=?`), def.Title, def.Version, string(raw), s.id(site), kind, def.Key)
		return err
	})
	if err != nil {
		return TaxonomyFieldGroupDefinition{}, err
	}
	return def, nil
}

func (s *Store) verifyCompatibleTaxonomyEditions(ctx context.Context, tx *sql.Tx, site uuid.UUID, def TaxonomyFieldGroupDefinition) error {
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT term_id,locale,fields FROM taxonomy_field_editions
		WHERE site_id=? AND kind=? AND group_key=? ORDER BY term_id,locale`), s.id(site), def.Kind, def.Key)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var term uuid.UUID
		var locale string
		var raw []byte
		if err := rows.Scan(&term, &locale, &raw); err != nil {
			return err
		}
		if _, err := decodePrivateFieldValues(def.Fields, raw); err != nil {
			return fmt.Errorf("%w: field group %q is incompatible with term %s (%s): %v", ErrConflict, def.Key, term, locale, err)
		}
	}
	return rows.Err()
}

// ListTaxonomyFieldGroups pages over definitions for one taxonomy kind.
func (s *Store) ListTaxonomyFieldGroups(ctx context.Context, site uuid.UUID, kind, after string, limit int) ([]TaxonomyFieldGroupSummary, error) {
	if site == uuid.Nil || !taxonomyKind(kind) || (after != "" && !ValidOptionPageKey(after)) || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT group_key,title,version FROM taxonomy_field_groups
		WHERE site_id=? AND kind=? AND group_key>? ORDER BY group_key LIMIT ?`), s.id(site), kind, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := make([]TaxonomyFieldGroupSummary, 0, limit)
	for rows.Next() {
		group := TaxonomyFieldGroupSummary{Kind: kind}
		if err := rows.Scan(&group.Key, &group.Title, &group.Version); err != nil {
			return nil, err
		}
		groups = append(groups, group)
	}
	return groups, rows.Err()
}

// TaxonomyFieldEdition reads the definition, localization and edition together.
func (s *Store) TaxonomyFieldEdition(ctx context.Context, site uuid.UUID, kind string, termID uuid.UUID, key, locale string) (TaxonomyFieldEdition, error) {
	locale, err := normalizeLocale(locale)
	if site == uuid.Nil || termID == uuid.Nil || !taxonomyKind(kind) || !ValidOptionPageKey(key) || err != nil {
		return TaxonomyFieldEdition{}, ErrInvalid
	}
	edition := TaxonomyFieldEdition{Group: taxonomyFieldGroup(kind, key), TermID: termID, Locale: locale, Values: []FieldValue{}}
	var definition, values []byte
	var version sql.NullInt64
	err = s.db.QueryRowContext(ctx, s.bind(`SELECT g.title,g.version,g.definition,e.version,e.fields FROM taxonomy_field_groups g
		JOIN taxonomy_localizations l ON l.site_id=g.site_id AND l.kind=g.kind AND l.term_id=? AND l.locale=?
		LEFT JOIN taxonomy_field_editions e ON e.site_id=g.site_id AND e.kind=g.kind AND e.group_key=g.group_key
			AND e.term_id=l.term_id AND e.locale=l.locale
		WHERE g.site_id=? AND g.kind=? AND g.group_key=?`), s.id(termID), locale, s.id(site), kind, key).
		Scan(&edition.Group.Title, &edition.Group.Version, &definition, &version, &values)
	if errors.Is(err, sql.ErrNoRows) {
		return TaxonomyFieldEdition{}, ErrNotFound
	}
	if err != nil {
		return TaxonomyFieldEdition{}, err
	}
	edition.Group.Fields, err = decodePrivateFieldDefinition(definition)
	if err == nil && version.Valid {
		edition.Version = version.Int64
		edition.Values, err = decodePrivateFieldValues(edition.Group.Fields, values)
	}
	if err != nil {
		return TaxonomyFieldEdition{}, err
	}
	return edition, nil
}

// SaveTaxonomyFieldEdition replaces one exact localization's private values
// while holding the live operator session and both optimistic versions.
func (s *Store) SaveTaxonomyFieldEdition(ctx context.Context, site, actor uuid.UUID, digest [32]byte, kind string,
	termID uuid.UUID, key, locale string, expected, schemaVersion int64, values []FieldValue) (TaxonomyFieldEdition, error) {
	locale, err := normalizeLocale(locale)
	if site == uuid.Nil || actor == uuid.Nil || termID == uuid.Nil || digest == [32]byte{} || !taxonomyKind(kind) ||
		!ValidOptionPageKey(key) || err != nil || expected < 0 || expected == math.MaxInt64 || schemaVersion < 1 {
		return TaxonomyFieldEdition{}, ErrInvalid
	}
	share := " FOR SHARE"
	if s.engine != PostgreSQL {
		share = " LOCK IN SHARE MODE"
	}
	edition := TaxonomyFieldEdition{TermID: termID, Locale: locale, Version: expected + 1}
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, _, err := s.lockSessionGrant(ctx, tx, site, actor, digest)
		if errors.Is(err, ErrNotFound) || (err == nil && !grant.Allows("site.operate", "", uuid.Nil)) {
			return ErrForbidden
		}
		if err != nil {
			return err
		}
		group, err := scanTaxonomyFieldGroup(kind, key,
			tx.QueryRowContext(ctx, s.bind(readTaxonomyFieldGroup+share), s.id(site), kind, key))
		if err != nil {
			return err
		}
		if group.Version != schemaVersion {
			return ErrConflict
		}
		// The exact localization row exists even before the first edition.
		// Different term localizations can save under the shared group lock.
		var found int
		// Taxonomy mutations lock the logical term before its locale rows.
		err = tx.QueryRowContext(ctx, s.bind(`SELECT 1 FROM taxonomy_terms WHERE site_id=? AND term_id=? AND kind=?`+share),
			s.id(site), s.id(termID), kind).Scan(&found)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		err = tx.QueryRowContext(ctx, s.bind(`SELECT 1 FROM taxonomy_localizations WHERE site_id=? AND locale=? AND term_id=? AND kind=? FOR UPDATE`),
			s.id(site), locale, s.id(termID), kind).Scan(&found)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		const keyWhere = ` WHERE site_id=? AND kind=? AND group_key=? AND term_id=? AND locale=?`
		edition.Group = group
		edition.Values, err = s.savePrivateFieldValues(ctx, tx, privateFieldEditionStatements{
			version: `SELECT version FROM taxonomy_field_editions` + keyWhere,
			insert:  `INSERT INTO taxonomy_field_editions(site_id,kind,group_key,term_id,locale,version,fields) VALUES (?,?,?,?,?,?,?)`,
			update:  `UPDATE taxonomy_field_editions SET version=?,fields=?` + keyWhere,
		}, []any{s.id(site), kind, key, s.id(termID), locale}, expected, group.Fields, values)
		return err
	})
	if err != nil {
		return TaxonomyFieldEdition{}, err
	}
	return edition, nil
}

// VerifyTaxonomyFields checks the scope, schema and typed values before a
// native restore can release maintenance.
func (s *Store) VerifyTaxonomyFields(ctx context.Context) error {
	var orphan bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM taxonomy_field_editions e
		LEFT JOIN taxonomy_field_groups g ON g.site_id=e.site_id AND g.kind=e.kind AND g.group_key=e.group_key
		LEFT JOIN taxonomy_localizations l ON l.site_id=e.site_id AND l.locale=e.locale AND l.term_id=e.term_id AND l.kind=e.kind
		LEFT JOIN taxonomy_terms t ON t.site_id=e.site_id AND t.term_id=e.term_id AND t.kind=e.kind
		WHERE g.site_id IS NULL OR l.site_id IS NULL OR t.site_id IS NULL)`).Scan(&orphan); err != nil {
		return err
	}
	if orphan {
		return errors.New("retained taxonomy field edition has no matching group or term localization")
	}
	rows, err := s.db.QueryContext(ctx, `SELECT g.site_id,g.kind,g.group_key,g.title,g.version,g.definition,e.locale,e.version,e.fields
		FROM taxonomy_field_groups g LEFT JOIN taxonomy_field_editions e
			ON e.site_id=g.site_id AND e.kind=g.kind AND e.group_key=g.group_key
		ORDER BY g.site_id,g.kind,g.group_key,e.term_id,e.locale`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var lastSite uuid.UUID
	var lastKind, lastKey string
	var fields []FieldDefinition
	for rows.Next() {
		var site uuid.UUID
		var kind, key, title string
		var groupVersion int64
		var locale sql.NullString
		var editionVersion sql.NullInt64
		var definition, values []byte
		if err := rows.Scan(&site, &kind, &key, &title, &groupVersion, &definition, &locale, &editionVersion, &values); err != nil {
			return err
		}
		if site != lastSite || key != lastKey || kind != lastKind {
			if site == uuid.Nil || !taxonomyKind(kind) || !ValidOptionPageKey(key) || !validOptionPageTitle(title) || groupVersion < 1 {
				return errors.New("invalid retained taxonomy field group identity or version")
			}
			fields, err = decodePrivateFieldDefinition(definition)
			if err != nil {
				return fmt.Errorf("invalid retained taxonomy field group definition: %w", err)
			}
			lastSite, lastKind, lastKey = site, kind, key
		}
		if locale.Valid {
			canonical, err := normalizeLocale(locale.String)
			if err != nil || canonical != locale.String || editionVersion.Int64 < 1 {
				return errors.New("invalid retained taxonomy field edition locale or version")
			}
			if _, err := decodePrivateFieldValues(fields, values); err != nil {
				return fmt.Errorf("invalid retained taxonomy field values: %w", err)
			}
		}
	}
	return rows.Err()
}
