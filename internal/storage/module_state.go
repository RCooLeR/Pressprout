package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

const hostModule = "core.content"

// ErrModuleDisabled indicates that a compiled module is inactive in this installation.
var ErrModuleDisabled = errors.New("module is disabled")

type moduleActivation struct {
	owner      string
	generation int64
}

func validInstalledModuleID(id string) bool {
	return len(id) <= 48 && moduleActionID.MatchString(id)
}

// ModuleEnabled reads installation-wide state. A compiled extension has no
// operational authority until it is enabled.
func (s *Store) ModuleEnabled(ctx context.Context, id string) (bool, error) {
	return s.readModuleEnabled(ctx, s.db, id, "")
}

// EnabledModules lists the current installation-wide enabled module IDs.
func (s *Store) EnabledModules(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT module_id FROM module_states WHERE enabled=TRUE AND "+compiledModuleRows+" ORDER BY module_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) readModuleEnabled(ctx context.Context, db rowQueryer, id, lock string) (bool, error) {
	if !validInstalledModuleID(id) {
		return false, ErrInvalid
	}
	var enabled bool
	err := db.QueryRowContext(ctx, s.bind("SELECT enabled FROM module_states WHERE module_id=?"+lock), id).Scan(&enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return enabled, err
}

// SetModuleEnabled serializes graph transitions using the host state row.
// Ordinary module operations use only their own module's shared lock.
func (s *Store) SetModuleEnabled(ctx context.Context, id string, enabled bool, dependencies, dependents []string) error {
	return s.setModuleEnabled(ctx, id, nil, enabled, dependencies, dependents)
}

// SetModulePackageEnabled changes activation only for the exact registered release.
func (s *Store) SetModulePackageEnabled(ctx context.Context, pkg ModulePackage, enabled bool, dependencies, dependents []string) error {
	if !validModulePackage(pkg) {
		return ErrInvalid
	}
	return s.withRecoveryLock(ctx, func() error {
		return s.setModuleEnabled(ctx, pkg.ID, &pkg, enabled, dependencies, dependents)
	})
}

func (s *Store) lockModuleGraph(ctx context.Context, tx *sql.Tx) error {
	host, err := s.readModuleEnabled(ctx, tx, hostModule, " FOR UPDATE")
	if err != nil {
		return err
	}
	if !host {
		return errors.New("module activation coordinator is missing")
	}
	return nil
}

func (s *Store) setModuleEnabled(ctx context.Context, id string, pkg *ModulePackage, enabled bool, dependencies, dependents []string) error {
	if !validInstalledModuleID(id) || id == hostModule {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.lockModuleGraph(ctx, tx); err != nil {
			return err
		}
		var compiled *modulePackageExpectations
		if pkg != nil {
			if err := s.checkModulePackage(ctx, tx, *pkg); err != nil {
				return err
			}
			if enabled {
				compiled = s.modulePackages.Load()
				if compiled != nil && (*compiled)[id] != *pkg {
					return fmt.Errorf("%w: %s", ErrModulePackageMismatch, id)
				}
			}
		}
		if !enabled {
			if err := s.checkModuleDisable(ctx, tx, id, dependents); err != nil {
				return err
			}
		} else if err := s.checkModuleEnable(ctx, tx, id, dependencies, compiled); err != nil {
			return err
		}
		query := "INSERT INTO module_states (module_id,enabled) VALUES (?,?)"
		args := []any{id, enabled}
		if s.engine == PostgreSQL {
			query += ` ON CONFLICT(module_id) DO UPDATE SET
				generation=module_states.generation+CASE WHEN module_states.enabled<>EXCLUDED.enabled THEN 1 ELSE 0 END,
				enabled=EXCLUDED.enabled`
		} else {
			// InnoDB applies assignments in order, so compare the old flag first.
			query += " ON DUPLICATE KEY UPDATE generation=generation+IF(enabled<>?,1,0),enabled=?"
			args = append(args, enabled, enabled)
		}
		if _, err := tx.ExecContext(ctx, s.bind(query), args...); err != nil {
			return err
		}
		if enabled {
			lifecycle, err := s.moduleLifecycle(ctx, tx, id)
			if err != nil {
				return err
			}
			if lifecycle.Purged || lifecycle.Retired {
				lifecycle.Purged, lifecycle.Retired = false, false
				return s.saveModuleLifecycle(ctx, tx, id, lifecycle)
			}
		}
		return nil
	})
}

func (s *Store) checkModuleEnable(ctx context.Context, tx *sql.Tx, id string, dependencies []string, compiled *modulePackageExpectations) error {
	required, err := s.moduleEnableDependencies(ctx, tx, id, dependencies)
	if err != nil {
		return err
	}
	for _, related := range required {
		if related == id {
			return ErrInvalid
		}
		active, err := s.readModuleEnabled(ctx, tx, related, "")
		if err != nil {
			return err
		}
		if !active {
			return fmt.Errorf("%w: dependency %s is disabled", ErrConflict, related)
		}
		if compiled != nil {
			dep, exists := (*compiled)[related]
			if !exists {
				return fmt.Errorf("%w: dependency %s", ErrModulePackageMismatch, related)
			}
			if err := s.checkModulePackage(ctx, tx, dep); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) requireModuleEnabled(ctx context.Context, tx *sql.Tx, owner string, expected moduleActivation) (moduleActivation, error) {
	if !validInstalledModuleID(owner) {
		return moduleActivation{}, ErrInvalid
	}
	lock := " FOR SHARE"
	if s.engine != PostgreSQL {
		lock = " LOCK IN SHARE MODE"
	}
	state, err := s.installedModuleState(ctx, tx, owner, lock)
	if errors.Is(err, ErrNotFound) {
		return moduleActivation{}, ErrModuleDisabled
	}
	if err != nil {
		return moduleActivation{}, err
	}
	actual := moduleActivation{owner: owner, generation: state.Generation}
	if !state.Enabled || (expected != (moduleActivation{}) && actual != expected) {
		return moduleActivation{}, ErrModuleDisabled
	}
	if compiled := s.modulePackages.Load(); compiled != nil && (*compiled)[owner] != state.ModulePackage {
		return moduleActivation{}, fmt.Errorf("%w: %s is registered for a different package", ErrModuleDisabled, owner)
	}
	return actual, nil
}

func withModuleAuthority[T any](ctx context.Context, s *Store, owner string, expected moduleActivation, use func(*sql.Tx, moduleActivation) (T, error)) (T, error) {
	var result T
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		actual, err := s.requireModuleEnabled(ctx, tx, owner, expected)
		if err != nil {
			return err
		}
		result, err = use(tx, actual)
		return err
	})
	if err != nil {
		var zero T
		return zero, err
	}
	return result, nil
}
