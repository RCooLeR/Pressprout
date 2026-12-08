package storage

import (
	"context"
	"database/sql"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

// EditorialModuleField describes an editable integer override in the current
// type and installation. Values themselves live on immutable article revisions.
type EditorialModuleField struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type projectionCatalog map[string]*projectionType

type projectionType struct {
	fields   []extension.ProjectionFieldBinding
	stateSQL string
	args     []any
}

// UseModuleRegistry binds the release identities and their validated public
// field declarations before a server or content-writing CLI starts accepting work.
func (s *Store) UseModuleRegistry(registry *extension.Registry) error {
	if registry == nil {
		return ErrInvalid
	}
	catalog := projectionCatalog{}
	for _, field := range registry.ProjectionFields() {
		plan := catalog[field.ContentType]
		if plan == nil {
			plan = &projectionType{}
			catalog[field.ContentType] = plan
		}
		plan.fields = append(plan.fields, field)
	}
	for _, plan := range catalog {
		owners := map[string]ModulePackage{}
		for _, field := range plan.fields {
			owners[field.Package.ID] = field.Package
		}
		var predicates []string
		for _, id := range slices.Sorted(maps.Keys(owners)) {
			pkg := owners[id]
			predicates = append(predicates, "(module_id=? AND package_version=? AND package_digest=?)")
			plan.args = append(plan.args, id, pkg.Version, pkg.Digest)
		}
		plan.stateSQL = "SELECT module_id,generation FROM module_states WHERE enabled=TRUE AND (" + strings.Join(predicates, " OR ") + ")"
	}
	if err := s.ExpectModulePackages(registry.Packages()); err != nil {
		return err
	}
	s.projectionFields.Store(&catalog)
	s.referenceBlocks.Store(registry)
	return nil
}

func (s *Store) projectionType(typeKey string) *projectionType {
	if catalog := s.projectionFields.Load(); catalog != nil {
		return (*catalog)[typeKey]
	}
	return nil
}

type moduleStateReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func (s *Store) eligibleFieldOwners(ctx context.Context, db moduleStateReader, plan *projectionType) (map[string]bool, error) {
	if plan == nil {
		return nil, nil
	}
	rows, err := db.QueryContext(ctx, s.bind(plan.stateSQL), plan.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	owners := map[string]bool{}
	for rows.Next() {
		var id string
		var generation int64
		if err := rows.Scan(&id, &generation); err != nil {
			return nil, err
		}
		owners[id] = true
	}
	return owners, rows.Err()
}

// EditorialModuleFields lists fields backed by the exact active release.
// The calling editorial service authorizes the requested content type.
func (s *Store) EditorialModuleFields(ctx context.Context, siteID, typeID uuid.UUID) ([]EditorialModuleField, error) {
	typeKey, err := s.ActiveTypeKey(ctx, siteID, typeID)
	if err != nil {
		return nil, err
	}
	fields := []EditorialModuleField{}
	plan := s.projectionType(typeKey)
	if plan == nil {
		return fields, nil
	}
	active, err := s.eligibleFieldOwners(ctx, s.db, plan)
	if err != nil {
		return nil, err
	}
	for _, f := range plan.fields {
		if active[f.Package.ID] {
			fields = append(fields, EditorialModuleField{ID: f.Field.ID, Label: f.Field.Label})
		}
	}
	return fields, nil
}

func (s *Store) validateModuleOverrides(ctx context.Context, tx *sql.Tx, typeKey string, patch map[string]*int64) error {
	if len(patch) == 0 {
		return nil
	}
	plan := s.projectionType(typeKey)
	if plan == nil {
		return fmt.Errorf("%w: this type has no editable module fields", ErrInvalid)
	}
	owners := map[string]ModulePackage{}
	found := 0
	for _, field := range plan.fields {
		if _, supplied := patch[field.Field.ID]; supplied {
			found++
			owners[field.Package.ID] = field.Package
		}
	}
	if found != len(patch) {
		return fmt.Errorf("%w: unknown module override for this content type", ErrInvalid)
	}
	// Lock only touched packages, in stable order. A concurrent deactivate
	// either wins before the save or waits until the new revision commits.
	for _, owner := range slices.Sorted(maps.Keys(owners)) {
		expected := s.modulePackages.Load()
		if expected == nil || (*expected)[owner] != owners[owner] {
			return ErrModuleDisabled
		}
		if _, err := s.requireModuleEnabled(ctx, tx, owner, moduleActivation{}); err != nil {
			return err
		}
	}
	return nil
}

// moduleFieldValues runs inside the same snapshot that authorized the article
// or preview grant. Only manifest-selected integers reach a template. An
// explicit override belongs to that revision even before its first publication.
func (s *Store) moduleFieldValues(ctx context.Context, tx *sql.Tx, item PublishedItem, plan *projectionType, active map[string]bool, raw sql.NullString) (map[string]int64, error) {
	if len(active) == 0 {
		return nil, nil
	}
	overrides, err := decodeModuleOverrides(raw)
	if err != nil {
		return nil, err
	}
	values := map[string]int64{}
	var queries []string
	var args []any
	for i, f := range plan.fields {
		if !active[f.Package.ID] {
			continue
		}
		if value, ok := overrides[f.Field.ID]; ok {
			values[f.Field.ID] = value
			continue
		}
		table := moduleProjectionTable(f.Package.ID, f.Owned)
		// The table and ordinal come only from the frozen registry. Matching
		// the current generation also excludes old projections after republish.
		queries = append(queries, "SELECT "+strconv.Itoa(i)+",m.projection_data FROM "+table+` m
			JOIN published_items p ON p.site_id=m.site_id AND p.content_id=m.content_id
				AND p.publication_generation=m.publication_generation AND p.revision=m.revision
			WHERE m.site_id=? AND m.content_id=? AND m.consumer=? AND m.projection_version=?
				AND m.revision=? AND p.host_id=? AND p.locale=? AND p.visibility='public'
				AND EXISTS (SELECT 1 FROM routes c WHERE c.site_id=p.site_id AND c.host_id=p.host_id
					AND c.normalized_path=p.canonical_path AND c.content_id=p.content_id AND c.kind='canonical')`)
		args = append(args, s.id(item.SiteID), s.id(item.ContentID), f.ConsumerID, f.ProjectionVersion, item.Revision, s.id(item.HostID), item.Locale)
	}
	if len(queries) == 0 {
		return values, nil
	}
	query := strings.Join(queries, " UNION ALL ")
	defer diagnostics.SQL(ctx, "module_projection_fields", query, time.Now())
	rows, err := tx.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var index int
		var data []byte
		if err := rows.Scan(&index, &data); err != nil {
			return nil, err
		}
		field := plan.fields[index].Field
		if value, ok := projectedInteger(data, field.Property); ok {
			values[field.ID] = value
		}
	}
	return values, rows.Err()
}

// The full consumer payload stays private. A malformed or unfamiliar payload
// contributes no field, leaving the article and unrelated modules renderable.
func projectedInteger(data []byte, property string) (int64, bool) {
	if len(data) > maxModuleProjectionBytes {
		return 0, false
	}
	var object map[string]jsontext.Value
	if err := jsonv2.Unmarshal(data, &object); err != nil {
		return 0, false
	}
	value, err := strconv.ParseInt(string(object[property]), 10, 64)
	return value, err == nil && value >= extension.MinProjectionFieldValue && value <= extension.MaxProjectionFieldValue
}
