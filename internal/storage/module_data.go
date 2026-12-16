package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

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
	return s.moduleData(ctx, registry, id, visit, false)
}

// PurgeModuleData removes owned values while retaining schema, migration
// history and activation identity. It never removes shared content or jobs.
func (s *Store) PurgeModuleData(ctx context.Context, registry *extension.Registry, id string) (map[string]int64, error) {
	return s.moduleData(ctx, registry, id, nil, true)
}

func (s *Store) moduleData(ctx context.Context, registry *extension.Registry, id string, visit func(ModuleDataRow) error, purge bool) (counts map[string]int64, err error) {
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
	for _, consumer := range registry.Consumers() {
		if owner, ok := registry.ConsumerOwner(consumer.ID); ok && owner == id {
			sources = append(sources, source{"module_projections", " WHERE consumer=?", []any{consumer.ID}})
		}
	}
	tx, err := conn.BeginTx(ctx, &sql.TxOptions{ReadOnly: !purge, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if purge {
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
	for rows.Next() {
		other, err := scanInstalledModule(rows.Scan)
		if err != nil {
			return err
		}
		if other.ID != id && other.ID != hostModule && (other.Dependencies == nil || slices.Contains(other.Dependencies, id)) {
			return fmt.Errorf("%w: module %s requires %s or has unknown dependencies", ErrConflict, other.ID, id)
		}
	}
	return rows.Err()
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
