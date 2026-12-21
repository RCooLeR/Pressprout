package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/pkg/extension"
	"github.com/google/uuid"
)

const (
	MaxPublicAggregateReferences    = 16
	MaxPublicAggregateInstances     = 32
	MaxPublicAggregatePreparedBytes = 256 << 10
)

type publicAggregateReference struct {
	aggregate string
	id        uuid.UUID
}
type publicAggregateModule struct {
	Package    ModulePackage
	Generation int64
	Enabled    bool
}
type publicAggregateStamp struct {
	Exists, Purged bool
	Version, Bytes int64
	Digest         [32]byte
}
type publicAggregateSource struct {
	binding extension.AggregateBinding
	input   extension.PublicAggregateInput
	stamp   publicAggregateStamp
}
type publicAggregateOccurrence struct {
	binding   extension.PublicAggregateBinding
	reference publicAggregateReference
	valid     bool
}

// PublicAggregatePage is an opaque host-prepared snapshot. Only Input exposes
// callback data; freshness never includes a private payload and stays internal.
type PublicAggregatePage struct {
	registry    *extension.Registry
	gate        PublicRenderGate
	recovery    recoveryState
	occurrences map[uuid.UUID]publicAggregateOccurrence
	sources     map[publicAggregateReference]publicAggregateSource
	modules     map[string]publicAggregateModule
	limited     bool
}

// Input returns a copy of only public bytes prepared in the article snapshot.
// Missing or malformed targets deliberately have the same unavailable result.
func (page *PublicAggregatePage) Input(block uuid.UUID) (extension.PublicAggregateBinding, extension.PublicAggregateInput, bool) {
	if page == nil || page.limited {
		return extension.PublicAggregateBinding{}, extension.PublicAggregateInput{}, false
	}
	occurrence, ok := page.occurrences[block]
	if !ok || !occurrence.valid {
		return extension.PublicAggregateBinding{}, extension.PublicAggregateInput{}, false
	}
	source, ok := page.sources[occurrence.reference]
	if !ok || len(source.input.PublicData) == 0 || source.stamp.Purged {
		return extension.PublicAggregateBinding{}, extension.PublicAggregateInput{}, false
	}
	module := page.modules[occurrence.binding.Owner]
	if !module.Enabled || module.Generation < 1 || module.Package != occurrence.binding.Aggregate.Package {
		return extension.PublicAggregateBinding{}, extension.PublicAggregateInput{}, false
	}
	input := source.input
	input.PublicData = bytes.Clone(input.PublicData)
	binding := occurrence.binding
	// Registry lookups return fresh declaration copies.
	binding, _ = page.registry.PublicAggregateBlock(binding.Spec.ID, binding.Spec.Version)
	return binding, input, true
}
func (page *PublicAggregatePage) Recognizes(block content.ModuleBlock) bool {
	if page == nil || page.registry == nil {
		return false
	}
	_, ok := page.registry.PublicAggregateBlock(block.Type, block.Version)
	return ok
}

func aggregateReference(attributes json.RawMessage, attribute string) (uuid.UUID, bool) {
	var object map[string]json.RawMessage
	if jsonv2.Unmarshal(attributes, &object) != nil || len(object) != 1 {
		return uuid.Nil, false
	}
	var text string
	if jsonv2.Unmarshal(object[attribute], &text) != nil {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(text)
	return id, err == nil && id != uuid.Nil && id.String() == text
}

func (s *Store) preparePublicAggregates(ctx context.Context, tx *sql.Tx, gate PublicRenderGate, page *PublicPage) error {
	registry := s.referenceBlocks.Load()
	if registry == nil || gate.Redirect || page.IsPostsPage {
		return nil
	}
	prepared := &PublicAggregatePage{registry: registry, gate: gate, occurrences: map[uuid.UUID]publicAggregateOccurrence{}, sources: map[publicAggregateReference]publicAggregateSource{}, modules: map[string]publicAggregateModule{}}
	count := 0
	content.PublicBlocksWithModules(page.Body, func(block content.ModuleBlock) bool {
		binding, ok := registry.PublicAggregateBlock(block.Type, block.Version)
		if !ok {
			return false
		}
		count++
		if _, duplicate := prepared.occurrences[block.ID]; duplicate {
			prepared.limited = true
			return false
		}
		if count > MaxPublicAggregateInstances {
			prepared.limited = true
			return false
		}
		id, valid := uuid.Nil, false
		if block.Leaf && len(block.Attributes) <= extension.MaxBlockAttributesBytes {
			id, valid = aggregateReference(block.Attributes, binding.Spec.PublicAggregate.Attribute)
		}
		reference := publicAggregateReference{aggregate: binding.Aggregate.Spec.ID, id: id}
		prepared.occurrences[block.ID] = publicAggregateOccurrence{binding: binding, reference: reference, valid: valid}
		prepared.modules[binding.Owner] = publicAggregateModule{}
		if valid {
			if _, exists := prepared.sources[reference]; !exists {
				if len(prepared.sources) >= MaxPublicAggregateReferences {
					prepared.limited = true
					return false
				}
				prepared.sources[reference] = publicAggregateSource{binding: binding.Aggregate, input: extension.PublicAggregateInput{RecordID: id, Locale: page.Locale}}
			}
		}
		return false
	})
	if count == 0 {
		return nil
	}
	page.PublicAggregates = prepared
	recovery, err := s.publicAggregateRecovery(ctx, tx)
	if err != nil {
		return err
	}
	prepared.recovery = recovery
	if prepared.limited {
		prepared.occurrences = nil
		prepared.sources = nil
		prepared.modules = nil
		return nil
	}
	owners := slices.Sorted(maps.Keys(prepared.modules))
	prepared.modules, err = s.readPublicAggregateModules(ctx, tx, owners)
	if err != nil {
		return err
	}
	return s.readPublicAggregateSources(ctx, tx, gate.Item.SiteID, prepared)
}

func (s *Store) publicAggregateRecovery(ctx context.Context, tx *sql.Tx) (recoveryState, error) {
	var state recoveryState
	started := time.Now()
	defer diagnostics.SQL(ctx, "public_aggregate_restore", "SELECT site_id,cache_epoch,phase,runtime_digest FROM "+s.restoreTable()+" WHERE singleton=1", started)
	err := tx.QueryRowContext(ctx, "SELECT site_id,cache_epoch,phase,runtime_digest FROM "+s.restoreTable()+" WHERE singleton=1").Scan(&state.site, &state.epoch, &state.phase, &state.runtimeDigest)
	if errors.Is(err, sql.ErrNoRows) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	if state.phase == "" && state.site == uuid.Nil && state.epoch == uuid.Nil {
		return state, nil
	}
	if state.phase != "ready" || state.site == uuid.Nil || state.epoch == uuid.Nil {
		return state, ErrRestoreMaintenance
	}
	return state, nil
}
func (s *Store) readPublicAggregateModules(ctx context.Context, tx *sql.Tx, owners []string) (map[string]publicAggregateModule, error) {
	result := make(map[string]publicAggregateModule, len(owners))
	if len(owners) == 0 {
		return result, nil
	}
	query := "SELECT module_id,COALESCE(package_version,''),COALESCE(package_digest,''),generation,enabled FROM module_states WHERE module_id IN (" + strings.Repeat("?,", len(owners)-1) + "?)"
	args := make([]any, len(owners))
	for index, owner := range owners {
		args[index] = owner
		result[owner] = publicAggregateModule{}
	}
	defer diagnostics.SQL(ctx, "public_aggregate_modules", query, time.Now())
	rows, err := tx.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var owner string
		var state publicAggregateModule
		if err := rows.Scan(&owner, &state.Package.Version, &state.Package.Digest, &state.Generation, &state.Enabled); err != nil {
			return nil, err
		}
		state.Package.ID = owner
		result[owner] = state
	}
	return result, rows.Err()
}

// A corrupt oversized stored projection never enters process memory. The
// selected record version is an internal fence, not public presentation data.
func publicAggregateSourceSQL(table string, count int) string {
	return "SELECT record_id,version,purged,OCTET_LENGTH(public_data),CASE WHEN OCTET_LENGTH(public_data)<=? THEN public_data ELSE NULL END FROM " + table + " WHERE site_id=? AND record_id IN (" + strings.Repeat("?,", count-1) + "?)"
}
func (s *Store) readPublicAggregateSources(ctx context.Context, tx *sql.Tx, site uuid.UUID, page *PublicAggregatePage) error {
	groups := map[string][]publicAggregateReference{}
	for reference, source := range page.sources {
		state := page.modules[source.binding.Owner]
		if state.Enabled && state.Generation > 0 && state.Package == source.binding.Package {
			groups[reference.aggregate] = append(groups[reference.aggregate], reference)
		}
	}
	preparedBytes := 0
	for _, aggregate := range slices.Sorted(maps.Keys(groups)) {
		references := groups[aggregate]
		slices.SortFunc(references, func(a, b publicAggregateReference) int { return bytes.Compare(a.id[:], b.id[:]) })
		binding := page.sources[references[0]].binding
		query := publicAggregateSourceSQL(aggregateTable(binding, false), len(references))
		args := []any{extension.MaxAggregatePublicBytes, s.id(site)}
		for _, reference := range references {
			args = append(args, s.id(reference.id))
		}
		started := time.Now()
		rows, err := tx.QueryContext(ctx, s.bind(query), args...)
		if err != nil {
			diagnostics.SQL(ctx, "public_aggregate_sources", query, started)
			return err
		}
		for rows.Next() {
			var id uuid.UUID
			var stamp publicAggregateStamp
			var size sql.NullInt64
			var raw []byte
			if err = rows.Scan(&id, &stamp.Version, &stamp.Purged, &size, &raw); err != nil {
				break
			}
			stamp.Exists = true
			stamp.Bytes = size.Int64
			stamp.Digest = sha256.Sum256(raw)
			reference := publicAggregateReference{aggregate: aggregate, id: id}
			source, ok := page.sources[reference]
			if !ok {
				err = ErrInvalid
				break
			}
			source.stamp = stamp
			if !stamp.Purged && stamp.Version > 0 && size.Valid && size.Int64 > 0 && size.Int64 <= extension.MaxAggregatePublicBytes {
				canonical, validationErr := extension.CanonicalManagementObject(raw, extension.MaxAggregatePublicBytes)
				if validationErr == nil {
					preparedBytes += len(canonical)
					if preparedBytes > MaxPublicAggregatePreparedBytes {
						err = ErrInvalid
						break
					}
					source.input.PublicData = canonical
				}
			}
			page.sources[reference] = source
		}
		if err == nil {
			err = rows.Err()
		}
		closeErr := rows.Close()
		diagnostics.SQL(ctx, "public_aggregate_sources", query, started)
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

// RecheckPublicAggregates is the final host response fence, after pure
// presentation but before headers or bytes. It uses a new current snapshot.
func (s *Store) RecheckPublicAggregates(ctx context.Context, page *PublicAggregatePage) error {
	if page == nil {
		return nil
	}
	if s.referenceBlocks.Load() != page.registry {
		return ErrConflict
	}
	modules := s.Modules(ctx)
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	gate, err := s.readPublicGate(ctx, tx, modules, page.gate.Item.SiteID, page.gate.Item.HostID, page.gate.Item.Path, func(context.Context, PublicRenderGate) (string, error) { return page.gate.NavigationKey, nil }, false)
	if errors.Is(err, ErrNotFound) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	if gate != page.gate {
		return ErrConflict
	}
	recovery, err := s.publicAggregateRecovery(ctx, tx)
	if err != nil {
		return err
	}
	if recovery != page.recovery {
		return ErrConflict
	}
	if !page.limited {
		modules, err := s.readPublicAggregateModules(ctx, tx, slices.Sorted(maps.Keys(page.modules)))
		if err != nil {
			return err
		}
		if !maps.Equal(modules, page.modules) {
			return ErrConflict
		}
		current := &PublicAggregatePage{modules: modules, sources: make(map[publicAggregateReference]publicAggregateSource, len(page.sources))}
		for reference, source := range page.sources {
			current.sources[reference] = publicAggregateSource{binding: source.binding, input: extension.PublicAggregateInput{RecordID: source.input.RecordID, Locale: source.input.Locale}}
		}
		if err := s.readPublicAggregateSources(ctx, tx, page.gate.Item.SiteID, current); err != nil {
			return err
		}
		for reference, source := range page.sources {
			if source.stamp != current.sources[reference].stamp {
				return ErrConflict
			}
		}
	}
	if s.referenceBlocks.Load() != page.registry {
		return ErrConflict
	}
	return tx.Commit()
}

// Present invokes only the frozen pure callback, after the host's read
// transaction has committed. Callback failures reveal no reason to readers.
func (page *PublicAggregatePage) Present(ctx context.Context, block uuid.UUID) (extension.PublicAggregateView, error) {
	binding, input, ok := page.Input(block)
	if !ok {
		return extension.PublicAggregateView{}, extension.ErrPublicAggregateUnavailable
	}
	return page.registry.PresentPublicAggregate(ctx, binding.Spec.ID, binding.Spec.Version, input)
}
