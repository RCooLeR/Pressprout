package storage

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/RCooLeR/Pressprout/pkg/extension"
)

type ModulePackage = extension.ModulePackage

// InstalledModuleState describes a retained installation record.
type InstalledModuleState struct {
	ModulePackage
	Generation   int64
	Enabled      bool
	Dependencies []string
}

// ErrModulePackageMismatch indicates a version or digest disagreement with the
// installed release.
var ErrModulePackageMismatch = fmt.Errorf("%w: module package identity mismatch", ErrConflict)

type modulePackageExpectations map[string]ModulePackage

func validModulePackage(pkg ModulePackage) bool {
	if !validInstalledModuleID(pkg.ID) || !extension.ValidVersion(pkg.Version) ||
		len(pkg.Digest) != 64 || pkg.Digest != strings.ToLower(pkg.Digest) {
		return false
	}
	_, err := hex.DecodeString(pkg.Digest)
	return err == nil
}

func modulePackageMap(packages []ModulePackage) (modulePackageExpectations, error) {
	expected := make(modulePackageExpectations, len(packages))
	for _, pkg := range packages {
		if !validModulePackage(pkg) || expected[pkg.ID].ID != "" {
			return nil, ErrInvalid
		}
		expected[pkg.ID] = pkg
	}
	return expected, nil
}

// ExpectModulePackages binds owned runtime operations on this Store to its
// compiled releases. The binding is copied before publication to other calls.
func (s *Store) ExpectModulePackages(packages []ModulePackage) error {
	expected, err := modulePackageMap(packages)
	if err != nil {
		return err
	}
	s.modulePackages.Store(&expected)
	return nil
}

const installedModuleColumns = "module_id,package_version,package_digest,generation,enabled,dependencies"

func scanInstalledModule(scan func(...any) error) (InstalledModuleState, error) {
	var state InstalledModuleState
	var raw sql.NullString
	err := scan(&state.ID, &state.Version, &state.Digest, &state.Generation, &state.Enabled, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return InstalledModuleState{}, ErrNotFound
	}
	if err == nil {
		state.Dependencies, err = moduleDependencyIDs(raw, state.ID)
	}
	return state, err
}

func (s *Store) installedModuleState(ctx context.Context, q rowQueryer, id, lock string) (InstalledModuleState, error) {
	row := q.QueryRowContext(ctx, s.bind("SELECT "+installedModuleColumns+" FROM module_states WHERE module_id=?"+lock), id)
	return scanInstalledModule(row.Scan)
}

// InstalledModuleStates returns enabled and disabled records in ID order,
// including packages no longer compiled into the current executable.
func (s *Store) InstalledModuleStates(ctx context.Context) ([]InstalledModuleState, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+installedModuleColumns+" FROM module_states WHERE "+compiledModuleRows+" ORDER BY module_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []InstalledModuleState{}
	for rows.Next() {
		state, err := scanInstalledModule(rows.Scan)
		if err != nil {
			return nil, err
		}
		result = append(result, state)
	}
	return result, rows.Err()
}

// CheckModulePackage checks that a compiled release is registered exactly.
func (s *Store) CheckModulePackage(ctx context.Context, pkg ModulePackage) error {
	if !validModulePackage(pkg) {
		return ErrInvalid
	}
	return s.checkModulePackage(ctx, s.db, pkg)
}

func (s *Store) checkModulePackage(ctx context.Context, q rowQueryer, pkg ModulePackage) error {
	state, err := s.installedModuleState(ctx, q, pkg.ID, "")
	if errors.Is(err, ErrNotFound) || (err == nil && state.ModulePackage != pkg) {
		return fmt.Errorf("%w: %s", ErrModulePackageMismatch, pkg.ID)
	}
	return err
}

// ActivateMigratedModule checks applied migration catalogs and enables the
// exact installed package under the provisioning advisory lock.
func (s *Store) ActivateMigratedModule(ctx context.Context, pkg ModulePackage, dependencies, dependents []string, plans []extension.ModuleMigrationPlan) error {
	if !validModulePackage(pkg) || pkg.ID == hostModule {
		return ErrInvalid
	}
	return s.withRecoveryLock(ctx, func() error {
		// A restored row must describe the exact manifest that is about to
		// run. Transitive requirements are checked from the durable graph
		// inside the activation transaction below.
		state, err := s.installedModuleState(ctx, s.db, pkg.ID, "")
		if err != nil {
			return err
		}
		if state.Dependencies == nil || !slices.Equal(state.Dependencies, dependencies) {
			return fmt.Errorf("%w: installed dependencies differ for %s", ErrModulePackageMismatch, pkg.ID)
		}
		if err := s.CheckModuleMigrations(ctx, plans); err != nil {
			return err
		}
		return s.setModuleEnabled(ctx, pkg.ID, &pkg, true, dependencies, dependents)
	})
}

// CheckModulePackageUpdate validates all package identities before module DDL.
// The migration caller holds the provisioning lock through registration.
func (s *Store) CheckModulePackageUpdate(ctx context.Context, packages []ModulePackage) error {
	return s.updateModulePackages(ctx, packages, nil, nil, false)
}

// RegisterModulePackages commits verified package identities as one batch.
// Existing activation flags are preserved and packages absent from the batch
// retain their installation records and storage.
func (s *Store) RegisterModulePackages(ctx context.Context, packages []ModulePackage) error {
	return s.updateModulePackages(ctx, packages, nil, nil, true)
}

func (s *Store) updateModulePackages(ctx context.Context, packages []ModulePackage, graph moduleDependencyGraph, consumers map[string][]string, register bool) error {
	if _, err := modulePackageMap(packages); err != nil {
		return err
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.lockModuleGraph(ctx, tx); err != nil {
			return err
		}
		if graph != nil {
			enabled, err := enabledModuleGraph(ctx, tx)
			if err != nil {
				return err
			}
			if err := checkCandidateModuleGraph(enabled, graph); err != nil {
				return err
			}
		}
		for _, pkg := range packages {
			dependencies, err := encodeModuleDependencies(graph, pkg.ID)
			if err != nil {
				return err
			}
			state, err := s.installedModuleState(ctx, tx, pkg.ID, "")
			switch {
			case errors.Is(err, ErrNotFound):
				if register {
					_, err = tx.ExecContext(ctx, s.bind("INSERT INTO module_states (module_id,enabled,package_version,package_digest,dependencies) VALUES (?,FALSE,?,?,?)"),
						pkg.ID, pkg.Version, pkg.Digest, dependencies)
					if err != nil {
						return err
					}
				}
			case err != nil:
				return err
			case state.ModulePackage == pkg:
				if graph != nil {
					prior := state.Dependencies
					if prior != nil && !slices.Equal(prior, graph[pkg.ID]) {
						return fmt.Errorf("%w: installed requirements for %s differ", ErrModulePackageMismatch, pkg.ID)
					}
					if register && prior == nil {
						if _, err := tx.ExecContext(ctx, s.bind("UPDATE module_states SET dependencies=? WHERE module_id=?"), dependencies, pkg.ID); err != nil {
							return err
						}
					}
				}
			default:
				if err := checkModuleReleaseUpdate(state.ModulePackage, pkg); err != nil {
					return err
				}
				if graph == nil {
					prior, err := s.moduleDependencies(ctx, tx, pkg.ID)
					if err != nil {
						return err
					}
					if prior != nil {
						return fmt.Errorf("%w: update %s with its registry", ErrModulePackageMismatch, pkg.ID)
					}
				}
				if register {
					_, err := tx.ExecContext(ctx, s.bind("UPDATE module_states SET package_version=?,package_digest=?,dependencies=?,generation=generation+1 WHERE module_id=?"),
						pkg.Version, pkg.Digest, dependencies, pkg.ID)
					if err != nil {
						return err
					}
				}
			}
			if register && len(consumers[pkg.ID]) != 0 {
				lifecycle, err := s.moduleLifecycle(ctx, tx, pkg.ID)
				if err != nil {
					return err
				}
				for _, consumer := range consumers[pkg.ID] {
					if !slices.Contains(lifecycle.Consumers, consumer) {
						lifecycle.Consumers = append(lifecycle.Consumers, consumer)
					}
				}
				slices.Sort(lifecycle.Consumers)
				if err := s.saveModuleLifecycle(ctx, tx, pkg.ID, lifecycle); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func checkModuleReleaseUpdate(old, next ModulePackage) error {
	if old.Version == "" && old.Digest == "" {
		return nil
	}
	order, valid := extension.CompareVersions(next.Version, old.Version)
	if !valid || !validModulePackage(old) || order <= 0 || next.Digest == old.Digest {
		return fmt.Errorf("%w: %s requires a newer release and a new digest", ErrModulePackageMismatch, next.ID)
	}
	return nil
}
