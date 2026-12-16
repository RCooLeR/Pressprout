package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/RCooLeR/Pressprout/pkg/extension"
)

// ModuleDataRow preserves binary values as bytes and SQL NULL as nil.
type ModuleDataRow struct {
	Module string            `json:"module"`
	Table  string            `json:"table"`
	Values map[string][]byte `json:"values_base64"`
}

// ReadModuleData inventories all sites in one snapshot, optionally streaming rows.
func (s *Store) ReadModuleData(ctx context.Context, registry *extension.Registry, id string, visit func(ModuleDataRow) error) (map[string]int64, error) {
	return s.moduleData(ctx, registry, id, visit, false, false)
}

// PurgeModuleData removes owned values while retaining schema, migration
// history and activation identity. It never removes shared content or jobs.
func (s *Store) PurgeModuleData(ctx context.Context, registry *extension.Registry, id string) (map[string]int64, error) {
	return s.moduleData(ctx, registry, id, nil, true, false)
}

// RetireModule releases dependency claims only after a confirmed purge.
func (s *Store) RetireModule(ctx context.Context, registry *extension.Registry, id string) (map[string]int64, error) {
	return s.moduleData(ctx, registry, id, nil, false, true)
}

type moduleDataLifecycle struct {
	Consumers []string `json:"consumers,omitempty"`
	Purged    bool     `json:"purged,omitempty"`
	Retired   bool     `json:"retired,omitempty"`
}

func (s *Store) moduleLifecycle(ctx context.Context, tx *sql.Tx, id string) (moduleDataLifecycle, error) {
	var state moduleDataLifecycle
	var raw sql.NullString
	err := tx.QueryRowContext(ctx, s.bind("SELECT data_lifecycle FROM module_states WHERE module_id=?"), id).Scan(&raw)
	if err == nil && raw.Valid {
		err = json.Unmarshal([]byte(raw.String), &state)
	}
	return state, err
}

func (s *Store) saveModuleLifecycle(ctx context.Context, tx *sql.Tx, id string, state moduleDataLifecycle) error {
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.bind("UPDATE module_states SET data_lifecycle=? WHERE module_id=?"), string(raw), id)
	return err
}

// Projection IDs start with their owner followed by a dot. Before ownership
// was recorded, nested module names could both match a historical ID.
func (s *Store) moduleProjectionConsumers(ctx context.Context, tx *sql.Tx, id string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, "SELECT module_id,data_lifecycle FROM module_states WHERE "+compiledModuleRows)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var modules []string
	owners := map[string]string{}
	for rows.Next() {
		var module string
		var raw sql.NullString
		if err := rows.Scan(&module, &raw); err != nil {
			return nil, err
		}
		modules = append(modules, module)
		if !raw.Valid {
			continue
		}
		var state moduleDataLifecycle
		if err := json.Unmarshal([]byte(raw.String), &state); err != nil {
			return nil, err
		}
		for _, name := range state.Consumers {
			if prior := owners[name]; prior != "" && prior != module {
				return nil, fmt.Errorf("%w: review ambiguous ownership of consumer %s by %s and %s", ErrConflict, name, prior, module)
			}
			owners[name] = module
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	projections, err := tx.QueryContext(ctx, s.bind("SELECT DISTINCT consumer FROM module_projections WHERE consumer LIKE ?"), id+".%")
	if err != nil {
		return nil, err
	}
	defer projections.Close()
	var result []string
	for projections.Next() {
		var name string
		if err := projections.Scan(&name); err != nil {
			return nil, err
		}
		owner := owners[name]
		if owner == "" {
			for _, module := range modules {
				if strings.HasPrefix(name, module+".") {
					if owner != "" {
						return nil, fmt.Errorf("%w: review ambiguous historical consumer %s", ErrConflict, name)
					}
					owner = module
				}
			}
		}
		if owner == id {
			result = append(result, name)
		}
	}
	slices.Sort(result)
	return result, projections.Err()
}

func (s *Store) moduleData(ctx context.Context, registry *extension.Registry, id string, visit func(ModuleDataRow) error, purge, retire bool) (counts map[string]int64, err error) {
	if registry == nil || id == hostModule || !validInstalledModuleID(id) {
		return nil, ErrInvalid
	}
	packages := registry.Packages()
	index := slices.IndexFunc(packages, func(pkg ModulePackage) bool { return pkg.ID == id })
	if index < 0 {
		return nil, ErrModulePackageMismatch
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	if err = s.lockProvision(ctx, conn); err != nil {
		discardConnection(conn)
		conn.Close()
		return nil, err
	}
	defer s.closeUpgradeSession(conn, &err)
	plans := slices.DeleteFunc(registry.MigrationPlans(), func(p extension.ModuleMigrationPlan) bool { return p.ModuleID != id })
	if err := s.checkMissingModulePlan(ctx, conn, id, plans); err != nil {
		return nil, err
	}
	states, err := s.moduleMigrationStates(ctx, conn, plans, true)
	if err != nil {
		return nil, err
	}
	type source struct {
		table string
		where string
		args  []any
	}
	var sources []source
	for _, state := range states {
		if state.done != len(state.plan.Steps) {
			return nil, ErrConflict
		}
		for _, step := range state.plan.Steps {
			if step.IsCopy() || step.IsAddColumn() {
				continue
			}
			table, err := step.Table(state.plan.Prefix, s.engine == PostgreSQL)
			if err != nil {
				return nil, err
			}
			sources = append(sources, source{table: table.Name})
		}
	}
	slices.Reverse(sources)
	tx, err := conn.BeginTx(ctx, &sql.TxOptions{ReadOnly: !purge && !retire, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if purge || retire {
		if err := s.lockModuleGraph(ctx, tx); err != nil {
			return nil, err
		}
		if err := s.checkModulePurge(ctx, tx, id); err != nil {
			return nil, err
		}
	}
	if err := s.checkModulePackage(ctx, tx, packages[index]); err != nil {
		return nil, err
	}
	consumers, err := s.moduleProjectionConsumers(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	for _, consumer := range consumers {
		sources = append(sources, source{"module_projections", " WHERE consumer=?", []any{consumer}})
	}
	counts = map[string]int64{}
	for _, src := range sources {
		from := " FROM " + src.table + src.where
		var count int64
		switch {
		case purge:
			result, err := tx.ExecContext(ctx, s.bind("DELETE"+from), src.args...)
			if err != nil {
				return nil, err
			}
			count, err = result.RowsAffected()
			if err != nil {
				return nil, err
			}
		case visit != nil:
			rows, err := tx.QueryContext(ctx, s.bind("SELECT *"+from), src.args...)
			if err != nil {
				return nil, err
			}
			count, err = visitModuleRows(rows, id, src.table, visit)
			if err != nil {
				return nil, err
			}
		default:
			if err := tx.QueryRowContext(ctx, s.bind("SELECT COUNT(*)"+from), src.args...).Scan(&count); err != nil {
				return nil, err
			}
		}
		counts[src.table] += count
	}
	if purge || retire {
		state, err := s.moduleLifecycle(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		if retire {
			if !state.Purged {
				return nil, fmt.Errorf("%w: purge module %s before retirement", ErrConflict, id)
			}
			for _, count := range counts {
				if count != 0 {
					return nil, fmt.Errorf("%w: module %s has data, purge it again before retirement", ErrConflict, id)
				}
			}
			state.Retired = true
		} else {
			state.Purged = true
		}
		if err := s.saveModuleLifecycle(ctx, tx, id, state); err != nil {
			return nil, err
		}
	}
	return counts, tx.Commit()
}

func (s *Store) checkModulePurge(ctx context.Context, tx *sql.Tx, id string) error {
	state, err := s.installedModuleState(ctx, tx, id, " FOR UPDATE")
	if err != nil {
		return err
	}
	if state.Enabled {
		return errors.New("disable the module before purging its data")
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+installedModuleColumns+" FROM module_states WHERE "+compiledModuleRows)
	if err != nil {
		return err
	}
	defer rows.Close()
	var candidates []string
	for rows.Next() {
		other, err := scanInstalledModule(rows.Scan)
		if err != nil {
			return err
		}
		if other.ID != id && other.ID != hostModule && (other.Dependencies == nil || slices.Contains(other.Dependencies, id)) {
			candidates = append(candidates, other.ID)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	var blockers []string
	for _, other := range candidates {
		state, err := s.moduleLifecycle(ctx, tx, other)
		if err != nil {
			return err
		}
		if !state.Retired {
			blockers = append(blockers, other)
		}
	}
	if len(blockers) > 0 {
		slices.Sort(blockers)
		return fmt.Errorf("%w: %s blocked by installed dependents or unknown requirements: %s. Empty modules still reserve dependencies until retired", ErrConflict, id, strings.Join(blockers, ", "))
	}
	return nil
}

func visitModuleRows(rows *sql.Rows, id, table string, visit func(ModuleDataRow) error) (int64, error) {
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return 0, err
	}
	values := make([][]byte, len(columns))
	dest := make([]any, len(columns))
	for i := range values {
		dest[i] = &values[i]
	}
	var count int64
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return 0, err
		}
		row := ModuleDataRow{Module: id, Table: table, Values: make(map[string][]byte, len(columns))}
		for i, name := range columns {
			row.Values[name] = values[i]
		}
		if err := visit(row); err != nil {
			return 0, err
		}
		count++
	}
	return count, rows.Err()
}
