package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

// OptionPageSummary describes an operator-defined site options page.
type OptionPageSummary struct {
	Key     string `json:"key"`
	Title   string `json:"title"`
	Version int64  `json:"version"`
}

// OptionPageDefinition is shared by all editions of the page.
type OptionPageDefinition struct {
	OptionPageSummary
	Fields []FieldDefinition `json:"fields"`
}

// OptionPageEdition contains the editable values in one exact garden and locale.
// Version zero identifies an edition that has never been saved in this garden
// (Values may still be populated from an ancestor garden when Inherited is true).
type OptionPageEdition struct {
	Page                  OptionPageDefinition `json:"page"`
	GardenID              uuid.UUID            `json:"garden_id,omitzero"`
	Locale                string               `json:"locale"`
	Version               int64                `json:"version"`
	Inherited             bool                 `json:"inherited,omitempty"`
	InheritedFromGardenID uuid.UUID            `json:"inherited_from_garden_id,omitzero"`
	Values                []FieldValue         `json:"values"`
}

var optionPageKey = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)

// ValidOptionPageKey reports whether a path or cursor names an options page.
func ValidOptionPageKey(key string) bool { return optionPageKey.MatchString(key) }

func validOptionPageTitle(title string) bool {
	return portableText(title) && title != "" && strings.TrimSpace(title) == title &&
		utf8.RuneCountInString(title) <= 160 && strings.IndexFunc(title, unicode.IsControl) < 0
}

func validatePrivateFieldPolicies(fields []FieldDefinition) error {
	for _, f := range fields {
		if f.Kind == "reference" || f.ReferenceEditor != "" || f.ReferenceList ||
			f.VisibleInTheme() || f.Filterable || f.Group != "" ||
			(f.TranslationPolicy != "" && f.TranslationPolicy != TranslationTranslated) {
			return fmt.Errorf("%w: field %q uses a policy unsupported in private field definitions", ErrInvalid, f.Key)
		}
	}
	return nil
}

func encodePrivateFieldDefinition(fields []FieldDefinition) ([]byte, error) {
	if err := validateNewFields(fields); err != nil {
		return nil, err
	}
	if err := validatePrivateFieldPolicies(fields); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(fields)
	if err != nil || len(raw) > MaxJSONBytes {
		return nil, fmt.Errorf("%w: private field definition exceeds its encoding limits", ErrInvalid)
	}
	return raw, nil
}

func decodePrivateFieldDefinition(raw []byte) ([]FieldDefinition, error) {
	fields, err := decodeSchemaDefinition(raw)
	if err != nil {
		return nil, err
	}
	if fields == nil {
		return nil, fmt.Errorf("%w: private field definitions must be an array", ErrInvalid)
	}
	return fields, validatePrivateFieldPolicies(fields)
}

func decodePrivateFieldValues(fields []FieldDefinition, raw []byte) ([]FieldValue, error) {
	values, err := decodeFieldValues(raw)
	if err != nil {
		return nil, err
	}
	values, err = validateValues(fields, values)
	if err == nil && values == nil {
		values = []FieldValue{}
	}
	return values, err
}

const readOptionPage = `SELECT title,version,definition FROM site_option_pages WHERE site_id=? AND page_key=?`

func scanOptionPage(key string, row *sql.Row) (OptionPageDefinition, error) {
	page := OptionPageDefinition{OptionPageSummary: OptionPageSummary{Key: key}}
	var raw []byte
	err := row.Scan(&page.Title, &page.Version, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return OptionPageDefinition{}, ErrNotFound
	}
	if err != nil {
		return OptionPageDefinition{}, err
	}
	page.Fields, err = decodePrivateFieldDefinition(raw)
	return page, err
}

// DefineOptionPage creates or updates an operator-owned definition. Existing
// editions must remain valid against the proposed schema without rewriting IDs.
func (s *Store) DefineOptionPage(ctx context.Context, site uuid.UUID, expected int64, def OptionPageDefinition) (OptionPageDefinition, error) {
	if site == uuid.Nil || !ValidOptionPageKey(def.Key) || !validOptionPageTitle(def.Title) ||
		expected < 0 || expected == math.MaxInt64 {
		return OptionPageDefinition{}, ErrInvalid
	}
	if def.Fields == nil {
		def.Fields = []FieldDefinition{}
	}
	raw, err := encodePrivateFieldDefinition(def.Fields)
	if err != nil {
		return OptionPageDefinition{}, err
	}
	def.Version = expected + 1
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		if expected == 0 {
			_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO site_option_pages(site_id,page_key,title,version,definition)
				VALUES (?,?,?,?,?)`), s.id(site), def.Key, def.Title, def.Version, string(raw))
			if uniqueViolation(err) {
				return ErrConflict
			}
			return err
		}
		current, err := scanOptionPage(def.Key, tx.QueryRowContext(ctx, s.bind(readOptionPage+` FOR UPDATE`), s.id(site), def.Key))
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
			if err := s.verifyCompatibleOptionEditions(ctx, tx, site, def); err != nil {
				return err
			}
		} else if current.Title == def.Title {
			def.Version = expected
			return nil
		}
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE site_option_pages SET title=?,version=?,definition=? WHERE site_id=? AND page_key=?`),
			def.Title, def.Version, string(raw), s.id(site), def.Key)
		return err
	})
	if err != nil {
		return OptionPageDefinition{}, err
	}
	return def, nil
}

func (s *Store) verifyCompatibleOptionEditions(ctx context.Context, tx *sql.Tx, site uuid.UUID, def OptionPageDefinition) error {
	// No edition can change while this transaction owns the page row.
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT garden_id,locale,fields FROM site_option_editions WHERE site_id=? AND page_key=? ORDER BY garden_id,locale`),
		s.id(site), def.Key)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var gardenID uuid.UUID
		var locale string
		var raw []byte
		if err := rows.Scan(&gardenID, &locale, &raw); err != nil {
			return err
		}
		if _, err := decodePrivateFieldValues(def.Fields, raw); err != nil {
			return fmt.Errorf("%w: option page %q edition %q is incompatible with the proposed schema: %v", ErrConflict, def.Key, locale, err)
		}
	}
	return rows.Err()
}

// ListOptionPages pages over the site's definitions in key order.
func (s *Store) ListOptionPages(ctx context.Context, site uuid.UUID, after string, limit int) ([]OptionPageSummary, error) {
	if site == uuid.Nil || (after != "" && !ValidOptionPageKey(after)) || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT page_key,title,version FROM site_option_pages
		WHERE site_id=? AND page_key>? ORDER BY page_key LIMIT ?`), s.id(site), after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	pages := make([]OptionPageSummary, 0, limit)
	for rows.Next() {
		var page OptionPageSummary
		if err := rows.Scan(&page.Key, &page.Title, &page.Version); err != nil {
			return nil, err
		}
		pages = append(pages, page)
	}
	return pages, rows.Err()
}

// OptionEdition reads the shared definition and main-garden localized values from one snapshot.
func (s *Store) OptionEdition(ctx context.Context, site uuid.UUID, key, locale string) (OptionPageEdition, error) {
	return s.OptionEditionInGarden(ctx, site, uuid.Nil, key, locale)
}

// OptionEditionInGarden reads the shared definition and localized values for gardenID
// (uuid.Nil selects main), falling back through parent garden -> main garden when this
// garden has no saved override. Inherited editions return Version 0 with Inherited=true.
func (s *Store) OptionEditionInGarden(ctx context.Context, site, gardenID uuid.UUID, key, locale string) (OptionPageEdition, error) {
	locale, err := normalizeLocale(locale)
	if site == uuid.Nil || !ValidOptionPageKey(key) || err != nil {
		return OptionPageEdition{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return OptionPageEdition{}, err
	}
	defer tx.Rollback()
	if gardenID != uuid.Nil {
		if _, err := s.taxonomyGardenSlot(ctx, tx, site, gardenID, true); err != nil {
			return OptionPageEdition{}, err
		}
	}
	edition, err := s.readOptionEditionInChain(ctx, tx, site, gardenID, key, locale)
	if err != nil {
		return OptionPageEdition{}, err
	}
	return edition, tx.Commit()
}

// ResolveOptionEditionForHost resolves an option page's effective values for a public host
// (own garden -> parent garden -> main garden) in one snapshot.
func (s *Store) ResolveOptionEditionForHost(ctx context.Context, site, host uuid.UUID, key, locale string) (OptionPageEdition, error) {
	locale, err := normalizeLocale(locale)
	if site == uuid.Nil || !ValidOptionPageKey(key) || err != nil {
		return OptionPageEdition{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return OptionPageEdition{}, err
	}
	defer tx.Rollback()
	edition, err := s.readOptionEditionInChain(ctx, tx, site, host, key, locale)
	if err != nil {
		return OptionPageEdition{}, err
	}
	return edition, tx.Commit()
}

func (s *Store) readOptionEditionInChain(ctx context.Context, tx *sql.Tx, site, gardenID uuid.UUID, key, locale string) (OptionPageEdition, error) {
	page, err := scanOptionPage(key, tx.QueryRowContext(ctx, s.bind(readOptionPage), s.id(site), key))
	if err != nil {
		return OptionPageEdition{}, err
	}
	slots, realIDs, err := s.gardenFallbackSlots(ctx, tx, site, gardenID)
	if err != nil {
		return OptionPageEdition{}, err
	}
	edition := OptionPageEdition{Page: page, GardenID: slots[0], Locale: locale, Values: []FieldValue{}}
	for i, slot := range slots {
		var version int64
		var raw []byte
		err := tx.QueryRowContext(ctx, s.bind(`SELECT version,fields FROM site_option_editions WHERE site_id=? AND page_key=? AND garden_id=? AND locale=?`),
			s.id(site), key, s.id(slot), locale).Scan(&version, &raw)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return OptionPageEdition{}, err
		}
		values, err := decodePrivateFieldValues(page.Fields, raw)
		if err != nil {
			return OptionPageEdition{}, err
		}
		edition.Values = values
		if i == 0 {
			edition.Version = version
		} else {
			edition.Inherited = true
			edition.InheritedFromGardenID = realIDs[i]
		}
		return edition, nil
	}
	return edition, nil
}

// SaveOptionEdition replaces one main-garden edition after authorizing the live session.
func (s *Store) SaveOptionEdition(ctx context.Context, site, actor uuid.UUID, digest [32]byte, key, locale string,
	expected, schemaVersion int64, values []FieldValue) (OptionPageEdition, error) {
	return s.SaveOptionEditionInGarden(ctx, site, uuid.Nil, actor, digest, key, locale, expected, schemaVersion, values)
}

// SaveOptionEditionInGarden replaces one garden's edition after authorizing the live session
// (Place(CapSettings, Place{GardenID}) for a sub-garden, Site(CapSettings) for main).
func (s *Store) SaveOptionEditionInGarden(ctx context.Context, site, gardenID, actor uuid.UUID, digest [32]byte, key, locale string,
	expected, schemaVersion int64, values []FieldValue) (OptionPageEdition, error) {
	locale, err := normalizeLocale(locale)
	if site == uuid.Nil || actor == uuid.Nil || digest == [32]byte{} || !ValidOptionPageKey(key) || err != nil ||
		expected < 0 || expected == math.MaxInt64 || schemaVersion < 1 {
		return OptionPageEdition{}, ErrInvalid
	}
	edition := OptionPageEdition{Locale: locale, Version: expected + 1}
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, _, err := s.lockSessionGrant(ctx, tx, site, actor, digest)
		if errors.Is(err, ErrNotFound) {
			return ErrForbidden
		}
		if err != nil {
			return err
		}
		slot, err := s.taxonomyGardenSlot(ctx, tx, site, gardenID, gardenID != uuid.Nil)
		if err != nil {
			return err
		}
		if slot == uuid.Nil {
			if !grant.Access().Site(CapSettings) {
				return ErrForbidden
			}
		} else if !grant.Access().Place(CapSettings, Place{GardenID: gardenID}) {
			return ErrForbidden
		}
		page, err := scanOptionPage(key, tx.QueryRowContext(ctx, s.bind(readOptionPage+` FOR UPDATE`), s.id(site), key))
		if err != nil {
			return err
		}
		if page.Version != schemaVersion {
			return ErrConflict
		}
		edition.Page = page
		edition.GardenID = slot
		edition.Values, err = s.savePrivateFieldValues(ctx, tx, privateFieldEditionStatements{
			version: `SELECT version FROM site_option_editions WHERE site_id=? AND page_key=? AND garden_id=? AND locale=?`,
			insert:  `INSERT INTO site_option_editions(site_id,page_key,garden_id,locale,version,fields) VALUES (?,?,?,?,?,?)`,
			update:  `UPDATE site_option_editions SET version=?,fields=? WHERE site_id=? AND page_key=? AND garden_id=? AND locale=?`,
		}, []any{s.id(site), key, s.id(slot), locale}, expected, page.Fields, values)
		return err
	})
	if err != nil {
		return OptionPageEdition{}, err
	}
	return edition, nil
}

// DeleteOptionEditionInGarden removes a sub-garden's override so it inherits from its
// parent or the main garden again. Refuses on the main garden.
func (s *Store) DeleteOptionEditionInGarden(ctx context.Context, site, gardenID, actor uuid.UUID, digest [32]byte, key, locale string, expected int64) (OptionPageEdition, error) {
	locale, err := normalizeLocale(locale)
	if site == uuid.Nil || gardenID == uuid.Nil || actor == uuid.Nil || digest == [32]byte{} || !ValidOptionPageKey(key) || err != nil || expected < 1 {
		return OptionPageEdition{}, ErrInvalid
	}
	var after OptionPageEdition
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, _, err := s.lockSessionGrant(ctx, tx, site, actor, digest)
		if errors.Is(err, ErrNotFound) {
			return ErrForbidden
		}
		if err != nil {
			return err
		}
		slot, err := s.taxonomyGardenSlot(ctx, tx, site, gardenID, true)
		if err != nil {
			return err
		}
		if slot == uuid.Nil {
			return fmt.Errorf("%w: main garden option values cannot be reset to inherited", ErrInvalid)
		}
		if !grant.Access().Place(CapSettings, Place{GardenID: gardenID}) {
			return ErrForbidden
		}
		if _, err := scanOptionPage(key, tx.QueryRowContext(ctx, s.bind(readOptionPage+` FOR UPDATE`), s.id(site), key)); err != nil {
			return err
		}
		var current int64
		err = tx.QueryRowContext(ctx, s.bind(`SELECT version FROM site_option_editions WHERE site_id=? AND page_key=? AND garden_id=? AND locale=? FOR UPDATE`),
			s.id(site), key, s.id(slot), locale).Scan(&current)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if current != expected {
			return ErrConflict
		}
		if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM site_option_editions WHERE site_id=? AND page_key=? AND garden_id=? AND locale=?`),
			s.id(site), key, s.id(slot), locale); err != nil {
			return err
		}
		after, err = s.readOptionEditionInChain(ctx, tx, site, gardenID, key, locale)
		return err
	})
	if err != nil {
		return OptionPageEdition{}, err
	}
	return after, nil
}

// SaveOptionEditionForAgent updates one language edition of a main-garden site option page
// on behalf of a live Remote MCP agent connection holding the site-wide settings capability.
func (s *Store) SaveOptionEditionForAgent(ctx context.Context, a RemoteMCPAuthority, key, locale string,
	expected, schemaVersion int64, values []FieldValue) (OptionPageEdition, error) {
	return s.SaveOptionEditionForAgentInGarden(ctx, a, uuid.Nil, key, locale, expected, schemaVersion, values)
}

// SaveOptionEditionForAgentInGarden updates one garden's language edition of a site option page
// on behalf of a live Remote MCP agent connection.
func (s *Store) SaveOptionEditionForAgentInGarden(ctx context.Context, a RemoteMCPAuthority, gardenID uuid.UUID, key, locale string,
	expected, schemaVersion int64, values []FieldValue) (OptionPageEdition, error) {
	locale, err := normalizeLocale(locale)
	if a.SiteID == uuid.Nil || !ValidOptionPageKey(key) || err != nil ||
		expected < 0 || expected == math.MaxInt64 || schemaVersion < 1 {
		return OptionPageEdition{}, ErrInvalid
	}
	edition := OptionPageEdition{Locale: locale, Version: expected + 1}
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		acc, deadline, _, err := s.lockAgentConnection(ctx, tx, a)
		if err != nil {
			return remoteMCPEditorialError(err)
		}
		slot, err := s.taxonomyGardenSlot(ctx, tx, a.SiteID, gardenID, gardenID != uuid.Nil)
		if err != nil {
			return err
		}
		if slot == uuid.Nil {
			if !acc.Site(CapSettings) {
				return ErrForbidden
			}
		} else if !acc.Place(CapSettings, Place{GardenID: gardenID}) {
			return ErrForbidden
		}
		page, err := scanOptionPage(key, tx.QueryRowContext(ctx, s.bind(readOptionPage+` FOR UPDATE`), s.id(a.SiteID), key))
		if err != nil {
			return err
		}
		if page.Version != schemaVersion {
			return ErrConflict
		}
		edition.Page = page
		edition.GardenID = slot
		edition.Values, err = s.savePrivateFieldValues(ctx, tx, privateFieldEditionStatements{
			version: `SELECT version FROM site_option_editions WHERE site_id=? AND page_key=? AND garden_id=? AND locale=?`,
			insert:  `INSERT INTO site_option_editions(site_id,page_key,garden_id,locale,version,fields) VALUES (?,?,?,?,?,?)`,
			update:  `UPDATE site_option_editions SET version=?,fields=? WHERE site_id=? AND page_key=? AND garden_id=? AND locale=?`,
		}, []any{s.id(a.SiteID), key, s.id(slot), locale}, expected, page.Fields, values)
		if err != nil {
			return err
		}
		if !s.now().Before(deadline) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		return OptionPageEdition{}, err
	}
	return edition, nil
}

// VerifySiteOptionPages validates restored definitions and each stored edition
// without collecting the site's fields or editions in memory.
func (s *Store) VerifySiteOptionPages(ctx context.Context) error {
	var orphan bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM site_option_editions e LEFT JOIN site_option_pages p
		ON p.site_id=e.site_id AND p.page_key=e.page_key WHERE p.site_id IS NULL)`).Scan(&orphan); err != nil {
		return err
	}
	if orphan {
		return errors.New("retained site option edition has no page")
	}
	rows, err := s.db.QueryContext(ctx, `SELECT p.site_id,p.page_key,p.title,p.version,p.definition,e.garden_id,e.locale,e.version,e.fields
		FROM site_option_pages p LEFT JOIN site_option_editions e ON e.site_id=p.site_id AND e.page_key=p.page_key
		ORDER BY p.site_id,p.page_key,e.garden_id,e.locale`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var lastSite uuid.UUID
	var lastKey string
	var fields []FieldDefinition
	for rows.Next() {
		var site uuid.UUID
		var key, title string
		var pageVersion int64
		var gardenID uuid.NullUUID
		var locale sql.NullString
		var editionVersion sql.NullInt64
		var definition, values []byte
		if err := rows.Scan(&site, &key, &title, &pageVersion, &definition, &gardenID, &locale, &editionVersion, &values); err != nil {
			return err
		}
		if site != lastSite || key != lastKey {
			if site == uuid.Nil || !ValidOptionPageKey(key) || !validOptionPageTitle(title) || pageVersion < 1 {
				return errors.New("invalid retained site option page identity or version")
			}
			fields, err = decodePrivateFieldDefinition(definition)
			if err != nil {
				return fmt.Errorf("invalid retained site option page definition: %w", err)
			}
			lastSite, lastKey = site, key
		}
		if locale.Valid {
			canonical, err := normalizeLocale(locale.String)
			if err != nil || canonical != locale.String || editionVersion.Int64 < 1 {
				return errors.New("invalid retained site option edition locale or version")
			}
			if _, err := decodePrivateFieldValues(fields, values); err != nil {
				return fmt.Errorf("invalid retained site option edition values: %w", err)
			}
		}
	}
	return rows.Err()
}
