package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/RCooLeR/Pressprout/pkg/extension"
)

// CoreUpgradePlan is an observation, not a reservation or permission to migrate.
// The inventory identifies embedded SQL; migrate also runs Go data upgrades.
type CoreUpgradePlan struct {
	Current int64               `json:"current"`
	Target  int                 `json:"target"`
	Dirty   bool                `json:"dirty"`
	Journal string              `json:"journal"`
	Status  string              `json:"status"`
	Reason  string              `json:"reason,omitempty"`
	Pending []CoreUpgradeStep   `json:"pending_sql"`
	Notices []CoreUpgradeNotice `json:"notices,omitempty"`
}

// CoreUpgradeNotice warns operators about behavioral changes that pending
// core migrations introduce on existing installations.
type CoreUpgradeNotice struct {
	Version int    `json:"version"`
	Code    string `json:"code"`
	Summary string `json:"summary"`
	Action  string `json:"action,omitempty"`
}

type CoreUpgradeStep struct {
	Version int    `json:"version"`
	Name    string `json:"name"`
	SHA256  string `json:"sha256"`
}

func (s *Store) InspectCoreUpgrade(ctx context.Context) (CoreUpgradePlan, error) {
	plan := CoreUpgradePlan{Target: coreSchemaVersion, Journal: "present", Pending: []CoreUpgradeStep{}}
	version, dirty, count, err := readCoreJournal(ctx, s.db)
	if err != nil && !missingMigrationJournal(err) {
		return plan, errors.New("cannot read core migration journal")
	}
	plan.Current, plan.Dirty = version, dirty
	switch {
	case missingMigrationJournal(err):
		plan.Journal, plan.Status = "missing", "uninitialized"
	case count != 1:
		plan.Status, plan.Reason = "blocked", "invalid_core_journal"
	case version < 0:
		plan.Status, plan.Reason = "blocked", "invalid_core_version"
	case version > int64(coreSchemaVersion):
		plan.Status, plan.Reason = "blocked", "database_newer_than_binary"
	case version > 0 && version < int64(coreBaselineVersion):
		plan.Status, plan.Reason = "blocked", "database_older_than_baseline"
	case dirty:
		plan.Status, plan.Reason = "blocked", "dirty_core_journal"
	case version < int64(coreSchemaVersion):
		plan.Status = "migration_required"
	default:
		plan.Status = "schema_current"
	}
	if plan.Status == "blocked" {
		return plan, nil
	}
	plan.Pending, err = coreUpgradeSteps(s.engine, version)
	if err != nil {
		return plan, err
	}
	if plan.Status == "migration_required" {
		plan.Notices, err = s.coreUpgradeNotices(ctx, version)
		if err != nil {
			return plan, err
		}
	}
	return plan, nil
}

// coreUpgradeNotices inspects read-only installation state to flag pending core
// migrations that alter public behavior on existing sites.
func (s *Store) coreUpgradeNotices(ctx context.Context, current int64) ([]CoreUpgradeNotice, error) {
	var notices []CoreUpgradeNotice
	if current > 0 && current < 393 && coreSchemaVersion >= 393 {
		var published int64
		if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM published_items").Scan(&published); err != nil {
			return nil, errors.New("cannot inspect published items for upgrade notices")
		}
		if published > 0 {
			notices = append(notices, CoreUpgradeNotice{
				Version: 393,
				Code:    "permalink_trailing_slash_enabled",
				Summary: fmt.Sprintf("Migration 000393 enables trailing slashes on canonical public URLs by default (%d published items will return 308 Permanent Redirect to the trailing-slash URL).", published),
				Action:  "To keep existing non-slash URLs after upgrading, switch off Trailing slash in Desk -> Settings -> Permalinks (or PUT /api/v1/site/permalinks with trailing_slash: false).",
			})
		}
	}
	return notices, nil
}

func coreUpgradeSteps(engine Engine, after int64) ([]CoreUpgradeStep, error) {
	family := "mysql"
	if engine == PostgreSQL {
		family = "postgres"
	} else if engine != MySQL && engine != MariaDB {
		return nil, ErrInvalid
	}
	if after < 0 || after > int64(coreSchemaVersion) {
		return nil, ErrInvalid
	}
	entries, err := coreMigrations.ReadDir("migrations/" + family)
	if err != nil {
		return nil, errors.New("cannot read embedded core migration inventory")
	}
	scripts := migrationScripts{FS: coreMigrations, engine: engine}
	steps := []CoreUpgradeStep{}
	// The squashed baseline is the first migration; later ones follow it without gaps.
	expected := coreBaselineVersion
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".up.sql") {
			continue
		}
		prefix, name, ok := strings.Cut(strings.TrimSuffix(entry.Name(), ".up.sql"), "_")
		version, err := strconv.Atoi(prefix)
		if !ok || err != nil || version != expected || name == "" {
			return nil, errors.New("invalid embedded core migration sequence")
		}
		expected++
		if int64(version) <= after {
			continue
		}
		raw, err := fs.ReadFile(scripts, "migrations/"+family+"/"+entry.Name())
		if err != nil {
			return nil, errors.New("cannot read embedded core migration")
		}
		digest := sha256.Sum256(raw)
		steps = append(steps, CoreUpgradeStep{Version: version, Name: name, SHA256: hex.EncodeToString(digest[:])})
	}
	if expected != coreSchemaVersion+1 {
		return nil, errors.New("embedded core migrations differ from target schema")
	}
	return steps, nil
}

type ModuleUpgradePlan struct {
	ID           string              `json:"id"`
	Installed    *ModulePackage      `json:"installed,omitempty"`
	Target       *ModulePackage      `json:"target,omitempty"`
	Enabled      bool                `json:"enabled"`
	Generation   int64               `json:"generation"`
	Status       string              `json:"status"`
	Reason       string              `json:"reason,omitempty"`
	AppliedSteps int                 `json:"applied_steps"`
	Pending      []ModuleUpgradeStep `json:"pending_steps"`
}

type ModuleUpgradeStep struct {
	ID     string `json:"id"`
	Digest string `json:"digest"`
	Resume bool   `json:"resume"`
}

// CheckUpgradeModules rejects incompatible builds before core SQL can move
// the database beyond the previous binary. Registration still checks under lock.
func (s *Store) CheckUpgradeModules(ctx context.Context, registry *extension.Registry) error {
	if registry == nil {
		return ErrInvalid
	}
	version, _, count, err := readCoreJournal(ctx, s.db)
	if missingMigrationJournal(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect core journal before upgrade: %w", err)
	}
	// Let the core migrator handle new databases and invalid journal states.
	if count != 1 || version < coreBaselineVersion || version > coreSchemaVersion {
		return nil
	}
	installed, err := s.InstalledModuleStates(ctx)
	if err != nil {
		return fmt.Errorf("inspect installed modules before upgrade: %w", err)
	}
	for _, module := range planModulePackages(installed, registry) {
		if module.Status == "blocked" {
			return fmt.Errorf("%w: module %s blocks upgrade (%s)", ErrConflict, module.ID, module.Reason)
		}
	}
	return nil
}

// InspectModuleUpgrade uses SELECT/catalog reads only. Unlike registration it
// takes no write transaction or provisioning lock and cannot approve a later run.
func (s *Store) InspectModuleUpgrade(ctx context.Context, registry *extension.Registry) ([]ModuleUpgradePlan, error) {
	if registry == nil {
		return nil, ErrInvalid
	}
	installed, err := s.InstalledModuleStates(ctx)
	if err != nil {
		return nil, errors.New("cannot read installed module identities")
	}
	result := planModulePackages(installed, registry)
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, errors.New("cannot inspect module migration history")
	}
	defer conn.Close()
	plans := registry.MigrationPlans()
	for i, item := range result {
		if item.Target != nil && s.checkMissingModulePlan(ctx, conn, item.ID, plans) != nil {
			result[i].Status, result[i].Reason = "blocked", "module_history_or_shape_unverified"
		}
	}
	for _, plan := range plans {
		index := slices.IndexFunc(result, func(item ModuleUpgradePlan) bool { return item.ID == plan.ModuleID })
		if index < 0 {
			return nil, ErrInvalid
		}
		states, err := s.moduleMigrationStates(ctx, conn, []extension.ModuleMigrationPlan{plan}, true)
		if err != nil {
			result[index].Status, result[index].Reason = "blocked", "module_history_or_shape_unverified"
			continue
		}
		state := states[0]
		result[index].AppliedSteps = state.done
		for i, step := range plan.Steps[state.done:] {
			result[index].Pending = append(result[index].Pending, ModuleUpgradeStep{ID: step.ID, Digest: hex.EncodeToString(step.Digest[:]), Resume: i == 0 && state.pending})
		}
		if len(result[index].Pending) > 0 && result[index].Status == "unchanged" {
			result[index].Status = "migration_required"
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

func planModulePackages(installed []InstalledModuleState, registry *extension.Registry) []ModuleUpgradePlan {
	byID := map[string]ModuleUpgradePlan{}
	states := map[string]InstalledModuleState{}
	enabled, candidate := moduleDependencyGraph{}, moduleDependencyGraph{}
	for _, manifest := range registry.Manifests() {
		candidate[manifest.ID] = slices.Sorted(maps.Keys(manifest.Dependencies))
	}
	for _, state := range installed {
		pkg := state.ModulePackage
		item := ModuleUpgradePlan{ID: state.ID, Installed: &pkg, Enabled: state.Enabled, Generation: state.Generation, Status: "retained_disabled", Pending: []ModuleUpgradeStep{}}
		if state.Enabled {
			item.Status, item.Reason = "blocked", "enabled_module_missing"
			enabled[state.ID] = state.Dependencies
		}
		byID[state.ID], states[state.ID] = item, state
	}
	for _, pkg := range registry.Packages() {
		item, exists := byID[pkg.ID]
		item.ID, item.Target, item.Reason = pkg.ID, &pkg, ""
		if item.Pending == nil {
			item.Pending = []ModuleUpgradeStep{}
		}
		state := states[pkg.ID]
		switch {
		case !exists:
			item.Status = "register"
		case state.ModulePackage == pkg:
			item.Status = "unchanged"
			if state.Dependencies == nil {
				item.Status = "metadata_update"
			} else if !slices.Equal(state.Dependencies, candidate[pkg.ID]) {
				item.Status, item.Reason = "blocked", "module_dependencies_changed_without_release"
			}
		case checkModuleReleaseUpdate(state.ModulePackage, pkg) != nil:
			item.Status, item.Reason = "blocked", "invalid_module_release_update"
		default:
			item.Status = "upgrade"
		}
		if item.Enabled {
			for _, dep := range candidate[pkg.ID] {
				if _, ok := enabled[dep]; !ok {
					item.Status, item.Reason = "blocked", "required_module_disabled"
				}
			}
		}
		byID[pkg.ID] = item
	}
	result := make([]ModuleUpgradePlan, 0, len(byID))
	for _, id := range slices.Sorted(maps.Keys(byID)) {
		result = append(result, byID[id])
	}
	return result
}
