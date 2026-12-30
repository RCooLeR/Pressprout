package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/machineops"
)

// Built-in modules share module_states with compiled modules. A built-in ID is
// one segment ("forms"); compiled module IDs and the host's core.content always
// contain a dot, so this predicate keeps the two apart in SQL.
const (
	compiledModuleRows = "module_id LIKE '%.%'"
	builtinModuleRows  = "module_id NOT LIKE '%.%'"
)

// ModuleRequiredError refuses a change that would leave a built-in module off
// while something needs it: a dependent module or the active theme.
type ModuleRequiredError struct {
	Module string
	// By is the dependent module, or "theme" with Theme set.
	By    string
	Theme *ThemeReference
}

func (e *ModuleRequiredError) Error() string {
	if e.Theme != nil {
		return fmt.Sprintf("the active theme %s %s requires module %s", e.Theme.ID, e.Theme.Version, e.Module)
	}
	return fmt.Sprintf("module %s requires module %s", e.By, e.Module)
}

// ThemeModules reports the built-in modules an installed theme release
// requires. The serving process and the CLI supply it from the theme
// repository; without it themes require no modules.
type ThemeModules func(ThemeReference) ([]string, error)

// UseThemeModules installs the theme requirement lookup used when a theme is
// activated or a module is turned off.
func (s *Store) UseThemeModules(lookup ThemeModules) { s.themeModules.Store(&lookup) }

func (s *Store) requiredThemeModules(ref *ThemeReference) ([]string, error) {
	lookup := s.themeModules.Load()
	if ref == nil || lookup == nil || *lookup == nil {
		return nil, nil
	}
	return (*lookup)(*ref)
}

func validBuiltinModuleID(id string) bool { return builtinmodules.Known(id) }

// Modules returns the built-in modules that are on. A process reads
// module_states about once a second however many requests ask, and a change it
// made itself applies at once. A failed read keeps the last state, or treats
// every module as off before the first successful read.
func (s *Store) Modules(ctx context.Context) builtinmodules.Set {
	if s.db == nil {
		// A Store without a database is a unit test's zero value; it gates nothing.
		return builtinmodules.Everything()
	}
	return s.modules.current(ctx, s.loadModules)
}

// ModuleOn reports whether one built-in module is on (see Modules).
func (s *Store) ModuleOn(ctx context.Context, id string) bool { return s.Modules(ctx).On(id) }

// ReadModules reads the built-in module state now. A module without a row,
// one added by a later release, has its default.
func (s *Store) ReadModules(ctx context.Context) (builtinmodules.Set, error) {
	return s.modules.read(ctx, s.loadModules)
}

func (s *Store) loadModules(ctx context.Context) (builtinmodules.Set, error) {
	return s.readModules(ctx, s.db, "")
}

func (s *Store) readModules(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, lock string) (builtinmodules.Set, error) {
	rows, err := q.QueryContext(ctx, "SELECT module_id,enabled FROM module_states WHERE "+builtinModuleRows+lock)
	if err != nil {
		return builtinmodules.Set{}, err
	}
	defer rows.Close()
	set := builtinmodules.Defaults()
	for rows.Next() {
		var id string
		var on bool
		if err := rows.Scan(&id, &on); err != nil {
			return builtinmodules.Set{}, err
		}
		// A row this binary does not know stays in place, unused.
		set = set.With(id, on)
	}
	return set, rows.Err()
}

// BuiltinModuleState is one built-in module with its stored state.
type BuiltinModuleState struct {
	builtinmodules.Module
	On bool `json:"on"`
	// Generation counts the module's changes; zero before the first one.
	Generation int64 `json:"generation"`
}

// BuiltinModuleStates lists every built-in module in registry order.
func (s *Store) BuiltinModuleStates(ctx context.Context) ([]BuiltinModuleState, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT module_id,enabled,generation FROM module_states WHERE "+builtinModuleRows)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type stored struct {
		on         bool
		generation int64
	}
	found := map[string]stored{}
	for rows.Next() {
		var id string
		var row stored
		if err := rows.Scan(&id, &row.on, &row.generation); err != nil {
			return nil, err
		}
		found[id] = row
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	result := []BuiltinModuleState{}
	for _, m := range builtinmodules.All() {
		state := BuiltinModuleState{Module: m, On: m.Default}
		if row, ok := found[m.ID]; ok {
			state.On, state.Generation = row.on, row.generation
		}
		result = append(result, state)
	}
	return result, nil
}

// SetModule turns a built-in module on or off for the installation. Turning a
// module on needs its dependencies on; turning it off needs its dependents off
// and an active theme that does not require it. Data stays either way.
func (s *Store) SetModule(ctx context.Context, id string, on bool) (builtinmodules.Set, error) {
	return s.setBuiltinModule(ctx, uuid.Nil, uuid.Nil, [32]byte{}, id, on)
}

// SetModuleForUser is SetModule for a desk session that holds the settings
// capability, rechecked in the same transaction.
func (s *Store) SetModuleForUser(ctx context.Context, siteID, actorID uuid.UUID, digest [32]byte, id string, on bool) (builtinmodules.Set, error) {
	if siteID == uuid.Nil || actorID == uuid.Nil || digest == [32]byte{} {
		return builtinmodules.Set{}, ErrForbidden
	}
	return s.setBuiltinModule(ctx, siteID, actorID, digest, id, on)
}

func (s *Store) setBuiltinModule(ctx context.Context, siteID, actorID uuid.UUID, digest [32]byte, id string, on bool) (builtinmodules.Set, error) {
	if !validBuiltinModuleID(id) {
		return builtinmodules.Set{}, ErrInvalid
	}
	var result builtinmodules.Set
	var order uint64
	var readAt time.Time
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		if actorID != uuid.Nil {
			grant, _, err := s.lockSessionGrant(ctx, tx, siteID, actorID, digest)
			if errors.Is(err, ErrNotFound) || err == nil && !grant.Access().Site(CapSettings) {
				return ErrForbidden
			}
			if err != nil {
				return err
			}
		}
		// The host row orders module changes with each other and with theme activations.
		if err := s.lockModuleGraph(ctx, tx); err != nil {
			return err
		}
		order, readAt = s.modules.orderWrite(), time.Now()
		current, err := s.readModules(ctx, tx, "")
		if err != nil {
			return err
		}
		module, _ := builtinmodules.Lookup(id)
		if on {
			for _, dep := range module.Dependencies {
				if !current.On(dep) {
					return &ModuleRequiredError{Module: dep, By: id}
				}
			}
		} else {
			for _, dependent := range builtinmodules.Dependents(id) {
				if current.On(dependent) {
					return &ModuleRequiredError{Module: id, By: dependent}
				}
			}
			if err := s.checkThemesAllowModuleOff(ctx, tx, id); err != nil {
				return err
			}
			if id == builtinmodules.Agents && current.On(id) {
				if err := s.endAgentConnections(ctx, tx); err != nil {
					return err
				}
			}
		}
		if err := s.writeBuiltinModule(ctx, tx, id, on); err != nil {
			return err
		}
		result = current.With(id, on)
		return nil
	})
	if err != nil {
		return builtinmodules.Set{}, err
	}
	s.modules.wrote(order, result, readAt)
	return result, nil
}

// checkThemesAllowModuleOff refuses while an active theme requires the module.
func (s *Store) checkThemesAllowModuleOff(ctx context.Context, tx *sql.Tx, id string) error {
	if lookup := s.themeModules.Load(); lookup == nil || *lookup == nil {
		return nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT a.theme_id,a.theme_version,a.release_digest FROM theme_activations a
		WHERE a.generation=(SELECT MAX(b.generation) FROM theme_activations b WHERE b.site_id=a.site_id) AND a.theme_id<>''
		UNION
		SELECT g.theme_id,g.theme_version,g.release_digest FROM garden_theme_activations g
		WHERE g.generation=(SELECT MAX(h.generation) FROM garden_theme_activations h WHERE h.site_id=g.site_id AND h.garden_id=g.garden_id) AND g.mode='override' AND g.theme_id<>''`)
	if err != nil {
		return err
	}
	var active []ThemeReference
	for rows.Next() {
		var ref ThemeReference
		if err := rows.Scan(&ref.ID, &ref.Version, &ref.Digest); err != nil {
			rows.Close()
			return err
		}
		active = append(active, ref)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, ref := range active {
		required, err := s.requiredThemeModules(&ref)
		if err != nil {
			return err
		}
		if slices.Contains(required, id) {
			return &ModuleRequiredError{Module: id, By: "theme", Theme: &ref}
		}
	}
	return nil
}

// checkThemeModules refuses a theme activation while a module it requires is off.
func (s *Store) checkThemeModules(ctx context.Context, tx *sql.Tx, ref *ThemeReference) error {
	required, err := s.requiredThemeModules(ref)
	if err != nil || len(required) == 0 {
		return err
	}
	if err := s.lockModuleGraph(ctx, tx); err != nil {
		return err
	}
	current, err := s.readModules(ctx, tx, "")
	if err != nil {
		return err
	}
	for _, id := range required {
		if !current.On(id) {
			return &ModuleRequiredError{Module: id, By: "theme", Theme: ref}
		}
	}
	return nil
}

func (s *Store) writeBuiltinModule(ctx context.Context, tx *sql.Tx, id string, on bool) error {
	query := "INSERT INTO module_states (module_id,enabled) VALUES (?,?)"
	args := []any{id, on}
	if s.engine == PostgreSQL {
		query += ` ON CONFLICT(module_id) DO UPDATE SET
			generation=module_states.generation+CASE WHEN module_states.enabled<>EXCLUDED.enabled THEN 1 ELSE 0 END,
			enabled=EXCLUDED.enabled`
	} else {
		// InnoDB applies assignments in order, so compare the old flag first.
		query += " ON DUPLICATE KEY UPDATE generation=generation+IF(enabled<>?,1,0),enabled=?"
		args = append(args, on, on)
	}
	_, err := tx.ExecContext(ctx, s.bind(query), args...)
	return err
}

// writeBuiltinModules records a whole list, as site installation does.
func (s *Store) writeBuiltinModules(ctx context.Context, tx *sql.Tx, set builtinmodules.Set) error {
	if module, dependency, ok := set.Missing(); ok {
		return &ModuleRequiredError{Module: dependency, By: module}
	}
	for _, m := range builtinmodules.All() {
		if err := s.writeBuiltinModule(ctx, tx, m.ID, set.On(m.ID)); err != nil {
			return err
		}
	}
	return nil
}

// moduleOnTx reads one built-in module inside a transaction, sharing the row
// lock so a concurrent change waits for this write.
func (s *Store) moduleOnTx(ctx context.Context, tx *sql.Tx, id string) (bool, error) {
	module, ok := builtinmodules.Lookup(id)
	if !ok {
		return false, ErrInvalid
	}
	lock := " FOR SHARE"
	if s.engine != PostgreSQL {
		lock = " LOCK IN SHARE MODE"
	}
	var on bool
	err := tx.QueryRowContext(ctx, s.bind("SELECT enabled FROM module_states WHERE module_id=?"+lock), id).Scan(&on)
	if errors.Is(err, sql.ErrNoRows) {
		return module.Default, nil
	}
	return on, err
}

// endAgentConnections revokes every live agent connection when the agents
// module goes off; turning it on again does not revive them.
func (s *Store) endAgentConnections(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, "SELECT DISTINCT site_id FROM agent_connections WHERE revoked_at IS NULL")
	if err != nil {
		return err
	}
	var sites []uuid.UUID
	for rows.Next() {
		var site uuid.UUID
		if err := rows.Scan(&site); err != nil {
			rows.Close()
			return err
		}
		sites = append(sites, site)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, site := range sites {
		if err := s.revokeAgentConnections(ctx, tx, site, "1=?", 1, AgentRevokedSettings); err != nil {
			return err
		}
	}
	return nil
}

// requireOperationModule refuses a machine operation whose built-in module is
// off, for every credential: desk session, integration key and agent.
func (s *Store) requireOperationModule(ctx context.Context, tx *sql.Tx, operation string) error {
	module := machineops.ModuleOf(operation)
	if module == "" {
		return nil
	}
	return s.requireBuiltinModule(ctx, tx, module)
}

// requireBuiltinModule refuses a write while the module that owns the record is
// off, including one that was on when the request started.
func (s *Store) requireBuiltinModule(ctx context.Context, tx *sql.Tx, id string) error {
	on, err := s.moduleOnTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if !on {
		return fmt.Errorf("%w: %s", ErrModuleDisabled, id)
	}
	return nil
}
