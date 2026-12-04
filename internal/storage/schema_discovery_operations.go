package storage

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"
)

// SchemaReadAccess is a live credential proof plus its effective editorial scope.
type SchemaReadAccess struct {
	Scope        EditorialScope
	Empty        bool
	Operator     bool
	Release      OperationRelease
	Target       uuid.UUID
	Version      int64
	Pending      int64
	ObjectType   uuid.UUID
	ObjectLocale string
	modulePlan   *projectionType
	moduleStates []schemaModuleState
}

type schemaModuleState struct {
	ID, Version, Digest string
	Generation          int64
	Present, Enabled    bool
}

// Module changes take the host coordinator exclusively before changing rows.
// A shared coordinator lock also protects absent rows and empty projection plans.
func (s *Store) lockSchemaModuleGraph(ctx context.Context, tx *sql.Tx) error {
	lock := " FOR SHARE"
	if s.engine != PostgreSQL {
		lock = " LOCK IN SHARE MODE"
	}
	enabled, err := s.readModuleEnabled(ctx, tx, hostModule, lock)
	if err != nil {
		return err
	}
	if !enabled {
		return ErrModuleDisabled
	}
	return nil
}
func (s *Store) schemaModuleStates(ctx context.Context, tx *sql.Tx, typeKey string) (*projectionType, []schemaModuleState, error) {
	plan := s.projectionType(typeKey)
	if plan == nil {
		return nil, nil, nil
	}
	owners := map[string]bool{}
	for _, field := range plan.fields {
		owners[field.Package.ID] = true
	}
	states := make([]schemaModuleState, 0, len(owners))
	lock := " FOR SHARE"
	if s.engine != PostgreSQL {
		lock = " LOCK IN SHARE MODE"
	}
	for _, id := range slices.Sorted(maps.Keys(owners)) {
		state := schemaModuleState{ID: id}
		err := tx.QueryRowContext(ctx, s.bind("SELECT enabled,generation,package_version,package_digest FROM module_states WHERE module_id=?"+lock), id).Scan(&state.Enabled, &state.Generation, &state.Version, &state.Digest)
		if errors.Is(err, sql.ErrNoRows) {
			states = append(states, state)
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		state.Present = true
		states = append(states, state)
	}
	return plan, states, nil
}
func (s *Store) lockSchemaRead(ctx context.Context, tx *sql.Tx, a OperationAuthority, op string, target uuid.UUID) (SchemaReadAccess, time.Time, error) {
	if op != "listLayouts" && op != "listTypes" && op != "typeSchema" && op != "listEditorialModuleFields" {
		return SchemaReadAccess{}, time.Time{}, ErrEditorialCredentials
	}
	if op == "listEditorialModuleFields" {
		if err := s.lockSchemaModuleGraph(ctx, tx); err != nil {
			return SchemaReadAccess{}, time.Time{}, err
		}
	}
	grant, expiry, key, oauth, err := s.lockOperationCredential(ctx, tx, a, op)
	if err != nil {
		return SchemaReadAccess{}, time.Time{}, err
	}
	if !AllowsPerCallOperation(grant, op) {
		return SchemaReadAccess{}, time.Time{}, ErrForbidden
	}
	result := SchemaReadAccess{Scope: EditorialScope{SiteID: a.SiteID, Locale: grant.Locale, ContentID: grant.ObjectID, FieldRole: grant.Role}, Operator: grant.Allows("site.operate", "", uuid.Nil), Target: target}
	if key.id != uuid.Nil {
		if key.policy.locale != "" {
			if result.Scope.Locale != "" && result.Scope.Locale != key.policy.locale {
				result.Empty = true
			} else {
				result.Scope.Locale = key.policy.locale
			}
		}
		if key.policy.content != uuid.Nil {
			if result.Scope.ContentID != uuid.Nil && result.Scope.ContentID != key.policy.content {
				result.Empty = true
			} else {
				result.Scope.ContentID = key.policy.content
			}
		}
		result.Scope.TypeID = key.policy.typ
	}
	result.Release = OperationRelease{store: s, authority: a, operation: op, grant: grant, key: key, oauth: oauth, correlation: uuid.New()}
	if target != uuid.Nil {
		if err = s.lockActiveDraftType(ctx, tx, a.SiteID, target); err != nil {
			return SchemaReadAccess{}, time.Time{}, err
		}
	}
	// Layouts are global theme metadata; a type-restricted credential must
	// still name an active type at this site, even without an article target.
	// FenceSchemaRead repeats this lock and compares Empty before release.
	if op == "listLayouts" && result.Scope.TypeID != uuid.Nil && !result.Empty {
		err = s.lockActiveDraftType(ctx, tx, a.SiteID, result.Scope.TypeID)
		if errors.Is(err, ErrNotFound) {
			result.Empty = true
		} else if err != nil {
			return SchemaReadAccess{}, time.Time{}, err
		}
	}
	if result.Scope.ContentID != uuid.Nil && !result.Empty {
		err = s.lockEditorialItem(ctx, tx, a.SiteID, result.Scope.ContentID)
		if errors.Is(err, ErrNotFound) {
			result.Empty = true
		} else if err != nil {
			return SchemaReadAccess{}, time.Time{}, err
		} else {
			status, e := s.contentStatus(ctx, tx, a.SiteID, result.Scope.ContentID)
			if e != nil {
				return SchemaReadAccess{}, time.Time{}, e
			}
			result.ObjectType, result.ObjectLocale = status.TypeID, status.Locale
			if status.Trashed || (result.Scope.Locale != "" && status.Locale != result.Scope.Locale) || (result.Scope.TypeID != uuid.Nil && status.TypeID != result.Scope.TypeID) {
				result.Empty = true
			}
		}
	}
	if op == "listTypes" || op == "listLayouts" {
		if target != uuid.Nil {
			return SchemaReadAccess{}, time.Time{}, ErrInvalid
		}
		return result, expiry, nil
	}
	if target == uuid.Nil || result.Empty || result.Scope.TypeID != uuid.Nil && result.Scope.TypeID != target || result.Scope.ContentID != uuid.Nil && result.ObjectType != target {
		return SchemaReadAccess{}, time.Time{}, ErrNotFound
	}

	var pending sql.NullInt64
	err = tx.QueryRowContext(ctx, s.bind(`SELECT t.active_schema_version,u.target_version FROM content_types t LEFT JOIN type_schema_updates u ON u.type_id=t.type_id WHERE t.site_id=? AND t.type_id=?`), s.id(a.SiteID), s.id(target)).Scan(&result.Version, &pending)
	if err != nil {
		return SchemaReadAccess{}, time.Time{}, err
	}
	if pending.Valid {
		result.Pending = pending.Int64
	}
	if op == "listEditorialModuleFields" {
		var typeKey string
		err = tx.QueryRowContext(ctx, s.bind("SELECT api_key FROM content_types WHERE site_id=? AND type_id=?"), s.id(a.SiteID), s.id(target)).Scan(&typeKey)
		if err != nil {
			return SchemaReadAccess{}, time.Time{}, err
		}
		result.modulePlan, result.moduleStates, err = s.schemaModuleStates(ctx, tx, typeKey)
		if err != nil {
			return SchemaReadAccess{}, time.Time{}, err
		}
	}
	return result, expiry, nil
}
func (s *Store) PrepareSchemaRead(ctx context.Context, a OperationAuthority, op string, target uuid.UUID) (SchemaReadAccess, error) {
	var result SchemaReadAccess
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var expiry time.Time
		var err error
		result, expiry, err = s.lockSchemaRead(ctx, tx, a, op, target)
		if err != nil {
			return err
		}
		if err = s.siteOperationEvent(ctx, tx, result.Release, "operation_prepared", "prepared"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		return SchemaReadAccess{}, err
	}
	return result, nil
}
func (s *Store) FenceSchemaRead(ctx context.Context, old SchemaReadAccess) error {
	if old.Release.store != s {
		return ErrEditorialCredentials
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		now, expiry, err := s.lockSchemaRead(ctx, tx, old.Release.authority, old.Release.operation, old.Target)
		if err != nil {
			return err
		}
		if now.Release.grant != old.Release.grant || now.Release.key != old.Release.key || now.Release.oauth != old.Release.oauth || now.Scope != old.Scope || now.Empty != old.Empty || now.ObjectType != old.ObjectType || now.ObjectLocale != old.ObjectLocale || now.Version != old.Version || now.Pending != old.Pending || now.modulePlan != old.modulePlan || !slices.Equal(now.moduleStates, old.moduleStates) {
			return ErrEditorialCredentials
		}
		if err = s.siteOperationEvent(ctx, tx, old.Release, "release_authorized", "authorized"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
}
