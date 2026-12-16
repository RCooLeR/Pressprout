package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/RCooLeR/Pressprout/pkg/extension"
)

type moduleDependencyGraph map[string][]string

// CheckModuleRegistryUpdate checks package identities and the resulting
// enabled graph before starting any release DDL.
func (s *Store) CheckModuleRegistryUpdate(ctx context.Context, registry *extension.Registry) error {
	return s.updateModuleRegistry(ctx, registry, false)
}

// RegisterModuleRegistry records the verified registry as a single batch.
func (s *Store) RegisterModuleRegistry(ctx context.Context, registry *extension.Registry) error {
	return s.updateModuleRegistry(ctx, registry, true)
}

func (s *Store) updateModuleRegistry(ctx context.Context, registry *extension.Registry, register bool) error {
	if registry == nil {
		return ErrInvalid
	}
	graph := make(moduleDependencyGraph)
	for _, manifest := range registry.Manifests() {
		graph[manifest.ID] = append([]string{}, slices.Sorted(maps.Keys(manifest.Dependencies))...)
	}
	consumers := map[string][]string{}
	for _, c := range registry.Consumers() {
		if owner, ok := registry.ConsumerOwner(c.ID); ok {
			consumers[owner] = append(consumers[owner], c.ID)
		}
	}
	return s.updateModulePackages(ctx, registry.Packages(), graph, consumers, register)
}

func moduleDependencyIDs(raw sql.NullString, owner string) ([]string, error) {
	if !raw.Valid {
		return nil, nil
	}
	var ids []string
	if err := json.Unmarshal([]byte(raw.String), &ids); err != nil || ids == nil {
		return nil, errors.New("invalid installed module dependency list")
	}
	for i, id := range ids {
		if !validInstalledModuleID(id) || id == owner || (i > 0 && ids[i-1] >= id) {
			return nil, errors.New("invalid installed module dependency ID")
		}
	}
	return ids, nil
}

func (s *Store) moduleDependencies(ctx context.Context, tx *sql.Tx, id string) ([]string, error) {
	var raw sql.NullString
	err := tx.QueryRowContext(ctx, s.bind("SELECT dependencies FROM module_states WHERE module_id=?"), id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return moduleDependencyIDs(raw, id)
}

func enabledModuleGraph(ctx context.Context, tx *sql.Tx) (moduleDependencyGraph, error) {
	rows, err := tx.QueryContext(ctx, "SELECT module_id,dependencies FROM module_states WHERE enabled=TRUE AND "+compiledModuleRows+" ORDER BY module_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(moduleDependencyGraph)
	for rows.Next() {
		var id string
		var raw sql.NullString
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		deps, err := moduleDependencyIDs(raw, id)
		if err != nil {
			return nil, err
		}
		result[id] = deps
	}
	return result, rows.Err()
}

func checkCandidateModuleGraph(enabled, candidate moduleDependencyGraph) error {
	for _, id := range slices.Sorted(maps.Keys(enabled)) {
		deps, present := candidate[id]
		if !present {
			return fmt.Errorf("%w: enabled module %s is missing from the candidate registry", ErrConflict, id)
		}
		for _, dep := range deps {
			if _, active := enabled[dep]; !active {
				return fmt.Errorf("%w: enabled module %s requires disabled module %s", ErrConflict, id, dep)
			}
		}
	}
	return nil
}

func (s *Store) checkModuleDisable(ctx context.Context, tx *sql.Tx, target string, legacyDependents []string) error {
	graph, err := enabledModuleGraph(ctx, tx)
	if err != nil {
		return err
	}
	for _, id := range legacyDependents {
		if !validInstalledModuleID(id) || id == target {
			return ErrInvalid
		}
	}
	for _, id := range slices.Sorted(maps.Keys(graph)) {
		deps := graph[id]
		if slices.Contains(deps, target) || (deps == nil && slices.Contains(legacyDependents, id)) {
			return fmt.Errorf("%w: dependent %s is enabled", ErrConflict, id)
		}
	}
	return nil
}

func (s *Store) moduleEnableDependencies(ctx context.Context, tx *sql.Tx, id string, legacy []string) ([]string, error) {
	direct, err := s.moduleDependencies(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if direct == nil {
		return legacy, nil
	}
	// Include the installed transitive requirements when checking a bound
	// binary's package identities, without adding scans to runtime hooks.
	examined := map[string]bool{id: true}
	var required []string
	for queue := slices.Clone(direct); len(queue) > 0; queue = queue[1:] {
		dep := queue[0]
		if examined[dep] {
			continue
		}
		examined[dep] = true
		required = append(required, dep)
		children, err := s.moduleDependencies(ctx, tx, dep)
		if err != nil {
			return nil, err
		}
		queue = append(queue, children...)
	}
	return required, nil
}

func encodeModuleDependencies(graph moduleDependencyGraph, id string) (sql.NullString, error) {
	if graph == nil {
		return sql.NullString{}, nil
	}
	deps, present := graph[id]
	if !present {
		return sql.NullString{}, ErrInvalid
	}
	encoded, err := json.Marshal(deps)
	return sql.NullString{String: string(encoded), Valid: true}, err
}
