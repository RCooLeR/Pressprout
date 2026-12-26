package storage

import (
	"context"
	"database/sql"
	"errors"
)

// ModuleAdminStates reads enabled metadata in pages under one operator grant
// and repeatable-read snapshot.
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
	result, err := s.readModuleAdminStates(ctx, tx)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return result, nil
}

// ModuleAdminStatesWithGrant reads enabled module states under the caller's
// verified live session grant so the service can filter modules by each
// module's declared required capability.
func (s *Store) ModuleAdminStatesWithGrant(ctx context.Context, authority ModuleManagementAuthority) ([]InstalledModuleState, UserGrant, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, UserGrant{}, err
	}
	defer tx.Rollback()
	grant, err := s.lockModuleCapabilityGrant(ctx, tx, authority, "")
	if err != nil {
		return nil, UserGrant{}, err
	}
	result, err := s.readModuleAdminStates(ctx, tx)
	if err != nil {
		return nil, UserGrant{}, err
	}
	if err := tx.Commit(); err != nil {
		return nil, UserGrant{}, err
	}
	return result, grant, nil
}

func (s *Store) readModuleAdminStates(ctx context.Context, tx *sql.Tx) ([]InstalledModuleState, error) {
	const pageSize = 128
	query := s.bind("SELECT " + installedModuleColumns + " FROM module_states WHERE enabled=TRUE AND " + compiledModuleRows + " AND module_id>? ORDER BY module_id LIMIT ?")
	result := []InstalledModuleState{}
	after := ""
	for {
		rows, err := tx.QueryContext(ctx, query, after, pageSize)
		if err != nil {
			return nil, err
		}
		start := len(result)
		for rows.Next() {
			state, err := scanInstalledModule(rows.Scan)
			if err != nil {
				rows.Close()
				return nil, err
			}
			result = append(result, state)
			after = state.ID
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return nil, err
		}
		if len(result)-start < pageSize {
			return result, nil
		}
	}
}
