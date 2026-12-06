package storage

import (
	"context"
	"database/sql"
)

// ModuleAdminStates is a bounded metadata snapshot for an authenticated operator.
// UI visibility is informational; every aggregate operation checks authority again.
func (s *Store) ModuleAdminStates(ctx context.Context, authority ModuleManagementAuthority) ([]InstalledModuleState, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := s.lockModuleManagementGrant(ctx, tx, authority); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+installedModuleColumns+" FROM module_states WHERE enabled=TRUE AND "+compiledModuleRows+" ORDER BY module_id LIMIT 129")
	if err != nil {
		return nil, err
	}
	result := []InstalledModuleState{}
	for rows.Next() {
		state, err := scanInstalledModule(rows.Scan)
		if err != nil {
			rows.Close()
			return nil, err
		}
		result = append(result, state)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	if len(result) > 128 {
		return nil, ErrInvalid
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return result, nil
}
