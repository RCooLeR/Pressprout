package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"unicode"

	"github.com/google/uuid"
)

// WordPressEventFeedMapping limits the RSS extensions to reviewed scalar
// fields and ordered, site-owned taxonomy terms. Field keys are the output
// names, plus venue_enabled for the conditional venue block.
type WordPressEventFeedMapping struct {
	Fields                map[string]uuid.UUID `json:"fields,omitempty"`
	ProductTerms          []uuid.UUID          `json:"product_terms,omitempty"`
	TrainingCategoryTerms []uuid.UUID          `json:"training_category_terms,omitempty"`
}

type WordPressEventFeedDetails struct {
	StartDate, StartTime, Timezone, EndTime, Language, Product, TrainingCategory string
	Open                                                                         bool
	Venue                                                                        *WordPressEventVenue
}

type WordPressEventVenue struct {
	Name, Address, City, State, ZIP, Country string
}

func eventFieldKind(name string, field FieldDefinition) bool {
	if !field.Public || field.ParentID != uuid.Nil || field.EditRoles != "" || field.HideWhenRestricted || field.TextEditor == "html_source" {
		return false
	}
	switch name {
	case "start_date":
		return field.Kind == "text" || field.Kind == "date"
	case "venue_enabled":
		return field.Kind == "boolean"
	case "status":
		return field.Kind == "text" || field.Kind == "boolean"
	case "start_time", "timezone", "end_time", "language", "venue", "address", "city", "state", "zip", "country":
		return field.Kind == "text"
	default:
		return false
	}
}

func validEventFeedMapping(mapping WordPressEventFeedMapping) bool {
	if len(mapping.Fields) > 13 || len(mapping.ProductTerms) > 64 || len(mapping.TrainingCategoryTerms) > 64 {
		return false
	}
	for key, id := range mapping.Fields {
		// Supplying a reviewed text kind checks the key independently of the
		// active definition, which can become private after configuration.
		kind := "text"
		if key == "venue_enabled" {
			kind = "boolean"
		}
		if id == uuid.Nil || !eventFieldKind(key, FieldDefinition{Kind: kind, Public: true}) {
			return false
		}
		switch key {
		case "venue", "address", "city", "state", "zip", "country":
			if mapping.Fields["venue_enabled"] == uuid.Nil {
				return false
			}
		}
	}
	for _, terms := range [][]uuid.UUID{mapping.ProductTerms, mapping.TrainingCategoryTerms} {
		seen := make(map[uuid.UUID]bool, len(terms))
		for _, id := range terms {
			if id == uuid.Nil || seen[id] {
				return false
			}
			seen[id] = true
		}
	}
	return true
}

// DecodeWordPressEventFeedMapping parses the operator's bounded mapping.
func DecodeWordPressEventFeedMapping(raw []byte) (WordPressEventFeedMapping, error) {
	var mapping WordPressEventFeedMapping
	if len(raw) > 16<<10 {
		return WordPressEventFeedMapping{}, ErrInvalid
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' ||
		jsonv2.Unmarshal(raw, &mapping, jsonv2.RejectUnknownMembers(true)) != nil || !validEventFeedMapping(mapping) {
		return WordPressEventFeedMapping{}, ErrInvalid
	}
	return mapping, nil
}

// ImportWordPressEventFeed persists a separate Event binding and captured IDs.
// Repeated identical imports can extend the capture without replacing any ID.
func (s *Store) ImportWordPressEventFeed(ctx context.Context, in WordPressFeedImport, mapping WordPressEventFeedMapping) error {
	items, err := checkedWordPressFeedCapture(in)
	if err != nil {
		return err
	}
	if !validEventFeedMapping(mapping) || in.TypeID == SectionTypeID(in.SiteID) {
		return ErrInvalid
	}
	raw, err := json.Marshal(mapping)
	if err != nil {
		return err
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		site, host, kind := s.id(in.SiteID), s.id(in.HostID), s.id(in.TypeID)
		if err := s.requireWordPressFeedHost(ctx, tx, site, host); err != nil {
			return err
		}
		if err := s.lockWordPressFeedType(ctx, tx, in.SiteID, in.TypeID); err != nil {
			return err
		}
		var overlap bool
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM site_installation
			WHERE site_id=? AND (post_type_id=? OR page_type_id=?))
			OR EXISTS (SELECT 1 FROM wordpress_feed_imports WHERE site_id=? AND host_id=? AND type_id=?)`),
			site, kind, kind, site, host, kind).Scan(&overlap); err != nil {
			return err
		}
		if overlap {
			return fmt.Errorf("WordPress Event subscription requires a separate type: %w", ErrConflict)
		}
		_, fields, err := s.eventActiveSchema(ctx, tx, in.SiteID, in.TypeID)
		if err != nil {
			return err
		}
		for name, id := range mapping.Fields {
			if !slices.ContainsFunc(fields, func(f FieldDefinition) bool { return f.ID == id && eventFieldKind(name, f) }) {
				return fmt.Errorf("Event field %q must select a public root scalar of the correct kind: %w", name, ErrInvalid)
			}
		}
		if err := s.checkEventFeedTerms(ctx, tx, in.SiteID, mapping); err != nil {
			return err
		}
		if err := s.bindWordPressEventFeed(ctx, tx, in, raw); err != nil {
			return err
		}
		for _, item := range items {
			if _, err := s.saveWordPressFeedIdentity(ctx, tx, "wordpress_event_feed_identities", in, item); err != nil {
				return fmt.Errorf("WordPress Event %d feed identity: %w", item.ExternalID, err)
			}
		}
		return nil
	})
}

func (s *Store) bindWordPressEventFeed(ctx context.Context, tx *sql.Tx, in WordPressFeedImport, raw []byte) error {
	site, host := s.id(in.SiteID), s.id(in.HostID)
	insert := `INSERT INTO wordpress_event_feed_imports(site_id,host_id,type_id,source_key,atom_feed_id,field_map) VALUES (?,?,?,?,?,?)`
	if s.engine == PostgreSQL {
		insert += " ON CONFLICT (site_id,host_id) DO NOTHING"
	} else {
		insert += " ON DUPLICATE KEY UPDATE host_id=wordpress_event_feed_imports.host_id"
	}
	if _, err := tx.ExecContext(ctx, s.bind(insert), site, host, s.id(in.TypeID), in.SourceKey, in.AtomFeedID, string(raw)); err != nil {
		return err
	}
	var kind uuid.UUID
	var source, atomID string
	var existing []byte
	err := tx.QueryRowContext(ctx, s.bind(`SELECT type_id,source_key,atom_feed_id,field_map FROM wordpress_event_feed_imports
		WHERE site_id=? AND host_id=? FOR UPDATE`), site, host).Scan(&kind, &source, &atomID, &existing)
	if err != nil {
		return err
	}
	oldMap, err := DecodeWordPressEventFeedMapping(existing)
	if err != nil {
		return err
	}
	requested, err := DecodeWordPressEventFeedMapping(raw)
	if err != nil {
		return err
	}
	if kind != in.TypeID || source != in.SourceKey || atomID != in.AtomFeedID || !reflect.DeepEqual(oldMap, requested) {
		return fmt.Errorf("WordPress Event feed host already has a different binding: %w", ErrConflict)
	}
	return nil
}

func (s *Store) eventActiveSchema(ctx context.Context, tx *sql.Tx, site, kind uuid.UUID) (int64, []FieldDefinition, error) {
	var version int64
	err := tx.QueryRowContext(ctx, s.bind(`SELECT active_schema_version FROM content_types
		WHERE site_id=? AND type_id=? AND provisioning_state='active'`), s.id(site), s.id(kind)).Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil, ErrNotFound
	}
	if err != nil {
		return 0, nil, err
	}
	fields, err := s.retainedSchema(ctx, tx, kind, version)
	return version, fields, err
}

func (s *Store) checkEventFeedTerms(ctx context.Context, tx *sql.Tx, site uuid.UUID, mapping WordPressEventFeedMapping) error {
	seen := make(map[uuid.UUID]bool)
	args := []any{s.id(site)}
	for _, terms := range [][]uuid.UUID{mapping.ProductTerms, mapping.TrainingCategoryTerms} {
		for _, id := range terms {
			if !seen[id] {
				seen[id] = true
				args = append(args, s.id(id))
			}
		}
	}
	if len(seen) == 0 {
		return nil
	}
	var count int
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM taxonomy_terms WHERE site_id=? AND term_id IN (`+
		strings.Repeat("?,", len(seen)-1)+"?)"), args...).Scan(&count); err != nil {
		return err
	}
	if count != len(seen) {
		return fmt.Errorf("Event feed taxonomy terms must belong to the destination site: %w", ErrInvalid)
	}
	return nil
}

func eventFeedText(value string) string {
	if !fileText(value, 255) || strings.ContainsAny(value, "<>") {
		return ""
	}
	return value
}

func eventFeedLanguage(value string) string {
	for _, r := range value {
		return string(unicode.ToUpper(r)) + value[len(string(r)):]
	}
	return ""
}
