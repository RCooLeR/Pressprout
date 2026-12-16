package storage

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/RCooLeR/Pressprout/pkg/extension"
)

type moduleMigrationState struct {
	plan    extension.ModuleMigrationPlan
	journal provisionTable
	exists  bool
	done    int
	pending bool
}

// MigrateModules verifies the complete compiled history before applying any
// pending steps in registry order under the provisioning advisory lock.
func (s *Store) MigrateModules(ctx context.Context, plans []extension.ModuleMigrationPlan) error {
	if len(plans) == 0 {
		return nil
	}
	return s.migrateModules(ctx, plans, nil, nil, nil)
}

// MigrateModulePackages validates package replacement before DDL and
// registers the installed package set before releasing the migration lock.
func (s *Store) MigrateModulePackages(ctx context.Context, plans []extension.ModuleMigrationPlan, packages []extension.ModulePackage) error {
	expected, err := modulePackageMap(packages)
	if err != nil || len(expected) == 0 {
		return ErrInvalid
	}
	for _, plan := range plans {
		if _, present := expected[plan.ModuleID]; !present {
			return fmt.Errorf("%w: migration plan has no compiled module package", ErrInvalid)
		}
	}
	return s.migrateModules(ctx, plans, packages,
		func() error { return s.CheckModulePackageUpdate(ctx, packages) },
		func() error { return s.RegisterModulePackages(ctx, packages) })
}

// MigrateModuleRegistry reconciles the entire compiled dependency graph and
// its storage history under one operator lock.
func (s *Store) MigrateModuleRegistry(ctx context.Context, registry *extension.Registry) error {
	if registry == nil {
		return ErrInvalid
	}
	return s.migrateModules(ctx, registry.MigrationPlans(), registry.Packages(),
		func() error { return s.CheckModuleRegistryUpdate(ctx, registry) },
		func() error { return s.RegisterModuleRegistry(ctx, registry) })
}

func (s *Store) migrateModules(ctx context.Context, plans []extension.ModuleMigrationPlan, packages []ModulePackage, check, register func() error) (err error) {
	if err := s.CheckSchema(ctx); err != nil {
		return err
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	if err = s.lockProvision(ctx, conn); err != nil {
		discardConnection(conn)
		conn.Close()
		return err
	}
	defer s.closeUpgradeSession(conn, &err)
	for _, pkg := range packages {
		if err := s.checkMissingModulePlan(ctx, conn, pkg.ID, plans); err != nil {
			return err
		}
	}
	states, err := s.moduleMigrationStates(ctx, conn, plans, true)
	if err != nil {
		return err
	}
	if check != nil {
		if err := check(); err != nil {
			return err
		}
	}
	for _, state := range states {
		if err := s.applyModuleMigrations(ctx, conn, state); err != nil {
			return fmt.Errorf("module %s migration: %w", state.plan.ModuleID, err)
		}
	}
	if register != nil {
		return register()
	}
	return nil
}

// A release cannot discard its entire applied history by omitting its plan.
func (s *Store) checkMissingModulePlan(ctx context.Context, conn *sql.Conn, id string, plans []extension.ModuleMigrationPlan) error {
	if id == hostModule || slices.ContainsFunc(plans, func(plan extension.ModuleMigrationPlan) bool { return plan.ModuleID == id }) {
		return nil
	}
	journal := s.moduleMigrationJournal(extension.ModuleStoragePrefix(id))
	exists, err := s.inspectTable(ctx, conn, journal)
	if err != nil {
		return err
	}
	if exists {
		return fmt.Errorf("module %s has a migration journal but no compiled migration plan", id)
	}
	return nil
}

// CheckModuleMigrations reads the active modules' exact applied histories and
// verifies their catalog shapes without creating or repairing anything.
func (s *Store) CheckModuleMigrations(ctx context.Context, plans []extension.ModuleMigrationPlan) error {
	return s.checkModuleMigrations(ctx, plans, true)
}

// CheckModuleHistory verifies the pinned histories without catalog inspection.
// Use this on repeated readiness probes after startup has checked table shape.
func (s *Store) CheckModuleHistory(ctx context.Context, plans []extension.ModuleMigrationPlan) error {
	return s.checkModuleMigrations(ctx, plans, false)
}

func (s *Store) checkModuleMigrations(ctx context.Context, plans []extension.ModuleMigrationPlan, inspect bool) error {
	if len(plans) == 0 {
		return nil
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	states, err := s.moduleMigrationStates(ctx, conn, plans, inspect)
	if err != nil {
		return err
	}
	for _, state := range states {
		if state.done != len(state.plan.Steps) {
			return fmt.Errorf("module %s migrations incomplete; run migrate", state.plan.ModuleID)
		}
	}
	return nil
}

func (s *Store) moduleMigrationStates(ctx context.Context, conn *sql.Conn, plans []extension.ModuleMigrationPlan, inspect bool) ([]moduleMigrationState, error) {
	states := make([]moduleMigrationState, 0, len(plans))
	prefixes := map[string]bool{}
	for _, plan := range plans {
		validate := plan.ValidateHistory
		if inspect {
			validate = plan.Validate
		}
		if err := validate(); err != nil {
			return nil, fmt.Errorf("invalid module migration plan: %w", err)
		}
		if prefixes[plan.Prefix] {
			return nil, errors.New("duplicate module migration storage prefix")
		}
		prefixes[plan.Prefix] = true
		state := moduleMigrationState{plan: plan, journal: s.moduleMigrationJournal(plan.Prefix)}
		if err := s.readModuleMigrationHistory(ctx, conn, &state); err != nil {
			return nil, fmt.Errorf("module %s history: %w", plan.ModuleID, err)
		}
		if inspect {
			exists, err := s.inspectTable(ctx, conn, state.journal)
			if err != nil {
				return nil, fmt.Errorf("module %s journal: %w", plan.ModuleID, err)
			}
			if exists != state.exists {
				return nil, fmt.Errorf("module %s journal does not agree with its catalog", plan.ModuleID)
			}
			if err := s.checkModuleMigrationTables(ctx, conn, state); err != nil {
				return nil, fmt.Errorf("module %s: %w", plan.ModuleID, err)
			}
		}
		states = append(states, state)
	}
	return states, nil
}

func (s *Store) checkModuleMigrationTables(ctx context.Context, conn *sql.Conn, state moduleMigrationState) error {
	type expectedTable struct {
		shape             extension.ModuleMigrationTable
		complete, pending bool
	}
	var tables []expectedTable
	positions := map[string]int{}
	for i, step := range state.plan.Steps {
		switch {
		case step.IsCopy():
			continue
		case step.IsAddColumn():
			add, err := step.AddColumn(state.plan.Prefix, s.engine == PostgreSQL)
			if err != nil {
				return err
			}
			applied := i < state.done
			if i == state.done && state.pending {
				applied, err = s.moduleMigrationColumnExists(ctx, conn, add)
				if err != nil {
					return err
				}
			}
			if applied {
				table := &tables[positions[add.Name]]
				table.shape.Columns = append(table.shape.Columns, add.Column)
			}
		default:
			shape, err := step.Table(state.plan.Prefix, s.engine == PostgreSQL)
			if err != nil {
				return err
			}
			positions[shape.Name] = len(tables)
			tables = append(tables, expectedTable{shape: shape, complete: i < state.done, pending: i == state.done && state.pending})
		}
	}
	for _, table := range tables {
		exists, err := s.inspectModuleMigrationTable(ctx, conn, table.shape)
		if err != nil {
			return err
		}
		if exists != table.complete && !table.pending {
			return fmt.Errorf("module table %s does not agree with its journal", table.shape.Name)
		}
	}
	return nil
}

func (s *Store) moduleMigrationColumnExists(ctx context.Context, conn *sql.Conn, add extension.ModuleMigrationAddColumn) (bool, error) {
	query := "SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=DATABASE() AND table_name=? AND column_name=?"
	if s.engine == PostgreSQL {
		query = "SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name=? AND column_name=?"
	}
	var columns int
	err := conn.QueryRowContext(ctx, s.bind(query), add.Name, add.Column.Name).Scan(&columns)
	return columns == 1, err
}

func (s *Store) moduleMigrationJournal(prefix string) provisionTable {
	name := prefix + "schema_migrations"
	digest, options := "BINARY(32)", " ENGINE=InnoDB DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_bin"
	if s.engine == PostgreSQL {
		digest, options = "BYTEA", ""
	}
	return provisionTable{
		name: name,
		ddl: "CREATE TABLE " + name + " (step_number BIGINT NOT NULL,module_id VARCHAR(48) NOT NULL,step_id VARCHAR(64) NOT NULL,script_digest " +
			digest + " NOT NULL,phase VARCHAR(8) NOT NULL,PRIMARY KEY (step_number))" + options,
		columns: []provisionColumn{{"step_number", "BIGINT", false}, {"module_id", "VARCHAR(48)", false},
			{"step_id", "VARCHAR(64)", false}, {"script_digest", digest, false}, {"phase", "VARCHAR(8)", false}},
		keys: []provisionKey{{name: name + "_pkey", kind: "PRIMARY KEY", columns: []string{"step_number"}}},
	}
}

func (s *Store) readModuleMigrationHistory(ctx context.Context, conn *sql.Conn, state *moduleMigrationState) error {
	rows, err := conn.QueryContext(ctx, "SELECT step_number,module_id,step_id,script_digest,phase FROM "+state.journal.name+" ORDER BY step_number LIMIT 33")
	if err != nil {
		if missingMigrationJournal(err) {
			return nil
		}
		return err
	}
	state.exists = true
	defer rows.Close()
	for rows.Next() {
		var number int
		var moduleID, stepID, phase string
		var digest []byte
		if err := rows.Scan(&number, &moduleID, &stepID, &digest, &phase); err != nil {
			return err
		}
		if state.pending || state.done >= len(state.plan.Steps) || number != state.done+1 || moduleID != state.plan.ModuleID {
			return errors.New("unexpected or newer module migration history")
		}
		step := state.plan.Steps[state.done]
		if stepID != step.ID || !bytes.Equal(digest, step.Digest[:]) {
			return errors.New("module migration history differs from the compiled release")
		}
		switch phase {
		case "complete":
			state.done++
		case "pending":
			state.pending = true
		default:
			return errors.New("invalid module migration phase")
		}
	}
	return rows.Err()
}

func (s *Store) inspectModuleMigrationTable(ctx context.Context, conn *sql.Conn, shape extension.ModuleMigrationTable) (bool, error) {
	table := provisionTable{name: shape.Name, checks: shape.Checks}
	table.keys = append(table.keys, provisionKey{name: shape.Name + "_pkey", kind: "PRIMARY KEY", columns: shape.PrimaryKey})
	for _, key := range shape.ForeignKeys {
		table.keys = append(table.keys, provisionKey{name: key.Name, kind: "FOREIGN KEY", columns: key.Columns, target: key.Target, targetColumns: key.TargetColumns})
	}
	for _, column := range shape.Columns {
		table.columns = append(table.columns, provisionColumn{name: column.Name, sqlType: column.Type, nullable: column.Nullable})
	}
	exists, err := s.inspectTable(ctx, conn, table)
	if err != nil || !exists {
		return exists, err
	}
	constraints := `SELECT COUNT(*) FROM information_schema.table_constraints WHERE table_schema=DATABASE() AND table_name=?`
	if s.engine == PostgreSQL {
		constraints = `SELECT COUNT(*) FROM pg_catalog.pg_constraint c
			JOIN pg_catalog.pg_class t ON t.oid=c.conrelid JOIN pg_catalog.pg_namespace n ON n.oid=t.relnamespace
			WHERE n.nspname=current_schema() AND t.relname=? AND c.contype IN ('p','u','c','f','x')`
	}
	var count int
	if err := conn.QueryRowContext(ctx, s.bind(constraints), shape.Name).Scan(&count); err != nil {
		return true, err
	}
	if count != len(table.keys)+len(table.checks) {
		return true, errors.New("module table constraints differ from compiled schema")
	}
	catalog := "SELECT collation_name FROM information_schema.columns WHERE table_schema=DATABASE() AND table_name=? AND column_name=?"
	if s.engine == PostgreSQL {
		catalog = "SELECT collation_name FROM information_schema.columns WHERE table_schema=current_schema() AND table_name=? AND column_name=?"
	}
	for _, column := range shape.Columns {
		if column.Collation == "" {
			continue
		}
		var actual string
		if err := conn.QueryRowContext(ctx, s.bind(catalog), shape.Name, column.Name).Scan(&actual); err != nil {
			return true, err
		}
		if actual != strings.Trim(column.Collation, `"`) {
			return true, errors.New("module table collation differs from compiled schema")
		}
	}
	return true, nil
}

func (s *Store) applyModuleMigrations(ctx context.Context, conn *sql.Conn, state moduleMigrationState) error {
	if !state.exists {
		if _, err := conn.ExecContext(ctx, state.journal.ddl); err != nil {
			return err
		}
	}
	for i := state.done; i < len(state.plan.Steps); i++ {
		step := state.plan.Steps[i]
		if !state.pending || i != state.done {
			query := "INSERT INTO " + state.journal.name + "(step_number,module_id,step_id,script_digest,phase) VALUES(?,?,?,?,'pending')"
			if _, err := conn.ExecContext(ctx, s.bind(query), i+1, state.plan.ModuleID, step.ID, step.Digest[:]); err != nil {
				return err
			}
		}
		if err := s.applyModuleMigrationStep(ctx, conn, state, step, i+1); err != nil {
			return fmt.Errorf("step %s: %w", step.ID, err)
		}
	}
	return nil
}

func (s *Store) applyModuleMigrationStep(ctx context.Context, conn *sql.Conn, state moduleMigrationState, step extension.ModuleMigration, number int) error {
	complete := s.bind("UPDATE " + state.journal.name + " SET phase='complete' WHERE step_number=? AND phase='pending'")
	if step.IsCopy() {
		copyStep, err := step.Copy(state.plan.Prefix, s.engine == PostgreSQL)
		if err != nil {
			return err
		}
		tx, err := conn.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err = tx.ExecContext(ctx, copyStep.SQL); err != nil {
			return err
		}
		if err = s.provisionPoint("module-migration.copy"); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, complete, number)
		if err = completeModuleMigration(result, err); err != nil {
			return err
		}
		return tx.Commit()
	}
	if step.IsAddColumn() {
		add, err := step.AddColumn(state.plan.Prefix, s.engine == PostgreSQL)
		if err != nil {
			return err
		}
		exists, err := s.moduleMigrationColumnExists(ctx, conn, add)
		if err != nil {
			return err
		}
		if !exists {
			if _, err := conn.ExecContext(ctx, add.SQL); err != nil {
				return err
			}
		}
	} else {
		table, err := step.Table(state.plan.Prefix, s.engine == PostgreSQL)
		if err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx, table.SQL); err != nil {
			return err
		}
	}
	if err := s.provisionPoint("module-migration.ddl"); err != nil {
		return err
	}
	state.done, state.pending = number, false
	if err := s.checkModuleMigrationTables(ctx, conn, state); err != nil {
		return err
	}
	return completeModuleMigration(conn.ExecContext(ctx, complete, number))
}

func completeModuleMigration(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count != 1 {
		return errors.New("module migration journal did not advance")
	}
	return err
}
