package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
)

// Physical names are retained solely for reading pre-hybrid installations.
func articleTable(id uuid.UUID) string  { return "ct_" + hex.EncodeToString(id[:]) + "_articles" }
func metadataTable(id uuid.UUID) string { return "ct_" + hex.EncodeToString(id[:]) + "_metadata" }

var errInvalidProvisionIndex = errors.New("invalid provisioned index")

// ProvisionType atomically registers a schema definition. Content types are data:
// registering one never creates a table or requires schema-management privileges.
func (s *Store) ProvisionType(ctx context.Context, t TypeDefinition) error {
	return s.provisionType(ctx, t, false)
}

// CreateType is the create-only counterpart to resumable module registration.
func (s *Store) CreateType(ctx context.Context, t TypeDefinition) error {
	return s.provisionType(ctx, t, true)
}

// ValidateTypeDefinition checks registry identity and the supported field contracts.
func ValidateTypeDefinition(t TypeDefinition) error {
	if t.TypeID == uuid.Nil || t.SiteID == uuid.Nil || len(t.Namespace) == 0 || len(t.Namespace) > 64 || len(t.Key) == 0 || len(t.Key) > 64 || len(t.Label) == 0 || len(t.Label) > 255 || !portableText(t.Namespace+t.Key+t.Label) {
		return fmt.Errorf("%w: invalid type registry identity", ErrInvalid)
	}
	reserved := t.TypeID == SectionTypeID(t.SiteID)
	if reserved != (t.Namespace == "core" && t.Key == sectionTypeKey) || (reserved && len(t.Fields) != 0) {
		return fmt.Errorf("%w: reusable sections use the reserved body-only type", ErrInvalid)
	}
	if err := validateNewFields(t.Fields); err != nil {
		return err
	}
	if reserved && len(t.Groups) != 0 {
		return fmt.Errorf("%w: reusable sections have no field groups", ErrInvalid)
	}
	return ValidateFieldGroups(t.Groups, t.Fields)
}

func (s *Store) provisionType(ctx context.Context, t TypeDefinition, createOnly bool) error {
	if err := ValidateTypeDefinition(t); err != nil {
		return err
	}
	if err := s.CheckSchema(ctx); err != nil {
		return err
	}
	definition, err := json.Marshal(t.Fields)
	if err != nil {
		return err
	}
	if len(definition) > MaxJSONBytes {
		return fmt.Errorf("%w: field definition exceeds size limit", ErrInvalid)
	}
	// A unique-key race may be an identical registration. Retry in a fresh
	// transaction so the winner can be read under both PostgreSQL and InnoDB.
	for attempt := 0; attempt < 2; attempt++ {
		err = s.runWrite(ctx, func(tx *sql.Tx) error {
			var site uuid.NullUUID
			var namespace, key, label, state string
			var version int64
			scanErr := tx.QueryRowContext(ctx, s.bind("SELECT site_id,namespace,api_key,label,active_schema_version,provisioning_state FROM content_types WHERE type_id=? FOR UPDATE"), s.id(t.TypeID)).Scan(&site, &namespace, &key, &label, &version, &state)
			if errors.Is(scanErr, sql.ErrNoRows) {
				if e := s.insertTypeDefinition(ctx, tx, t, string(definition)); e != nil {
					return e
				}
			} else if scanErr != nil {
				return scanErr
			} else {
				if createOnly {
					return fmt.Errorf("%w: content type ID already registered", ErrConflict)
				}
				if !site.Valid || site.UUID != t.SiteID || namespace != t.Namespace || key != t.Key || label != t.Label {
					return fmt.Errorf("%w: type already has a different definition", ErrConflict)
				}
				matches, e := s.matchesRegistration(ctx, tx, t, version)
				if e != nil {
					return e
				}
				if !matches {
					return fmt.Errorf("%w: type already has a different field definition", ErrConflict)
				}
				if state != "active" && state != "pending" && state != "failed" {
					return fmt.Errorf("%w: invalid registered type state", ErrConflict)
				}
			}
			return s.activateProvisionedType(ctx, tx, t.TypeID)
		})
		if !uniqueViolation(err) {
			break
		}
	}
	if uniqueViolation(err) {
		return fmt.Errorf("%w: namespace and API key already registered", ErrConflict)
	}
	if err != nil {
		return err
	}
	return s.provisionPoint("provision.active")
}

func (s *Store) insertTypeDefinition(ctx context.Context, tx *sql.Tx, t TypeDefinition, definition string) error {
	if _, err := tx.ExecContext(ctx, s.bind("INSERT INTO content_types(type_id,site_id,namespace,api_key,label,active_schema_version,provisioning_state) VALUES(?,?,?,?,?,1,'pending')"), s.id(t.TypeID), s.id(t.SiteID), t.Namespace, t.Key, t.Label); err != nil {
		return err
	}
	groups, err := encodeFieldGroups(t.Groups)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.bind("INSERT INTO schema_versions(type_id,schema_version,definition,field_groups) VALUES(?,1,?,?)"), s.id(t.TypeID), definition, groups); err != nil {
		return err
	}
	return s.insertSchemaGalleryFields(ctx, tx, t.TypeID, 1, t.Fields)
}

func (s *Store) activateProvisionedType(ctx context.Context, tx *sql.Tx, id uuid.UUID) error {
	if err := s.provisionPoint("provision.reserved"); err != nil {
		return err
	}
	if err := s.provisionPoint("provision.verified"); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, s.bind("UPDATE content_types SET provisioning_state='active' WHERE type_id=?"), s.id(id))
	return err
}

// A module may still register its original definition when a site operator has
// since edited the type. Registration never changes the active schema version.
func (s *Store) matchesRegistration(ctx context.Context, tx *sql.Tx, def TypeDefinition, version int64) (bool, error) {
	active, err := s.retainedSchema(ctx, tx, def.TypeID, version)
	if err != nil || slices.Equal(active, def.Fields) {
		return err == nil, err
	}
	original := active
	if version != 1 {
		original, err = s.retainedSchema(ctx, tx, def.TypeID, 1)
		if err != nil || slices.Equal(original, def.Fields) {
			return err == nil, err
		}
	}
	return s.matchesLegacyRegistration(ctx, tx, def.TypeID, original, def.Fields)
}

func (s *Store) provisionPoint(name string) error {
	if s.provisionHook != nil {
		return s.provisionHook(name)
	}
	return nil
}
func discardConnection(c *sql.Conn) { _ = c.Raw(func(any) error { return driver.ErrBadConn }) }

// Bound each wait independently of migration execution and subsequent backfills.
func acquirePostgresLock(ctx context.Context, conn *sql.Conn, name, id string) error {
	wait, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if _, err := conn.ExecContext(wait, "SELECT pg_advisory_lock($1)", id); err != nil {
		if wait.Err() != nil {
			return fmt.Errorf("waiting for PostgreSQL %s lock: %w", name, wait.Err())
		}
		return fmt.Errorf("acquire PostgreSQL %s lock failed: %s", name, sanitizeMigrationError(err))
	}
	return nil
}

// Offline backfills serialize on one dedicated session. The lock cannot leak
// into the pool if cancellation makes explicit unlock fail.
func (s *Store) lockProvision(ctx context.Context, c *sql.Conn) error {
	if s.engine == PostgreSQL {
		return acquirePostgresLock(ctx, c, "provisioning", "5787781328400121")
	}
	var got sql.NullInt64
	if err := c.QueryRowContext(ctx, "SELECT GET_LOCK(SHA2(CONCAT(DATABASE(), ':pressprout.hybrid.upgrade'),256),30)").Scan(&got); err != nil {
		return err
	}
	if !got.Valid || got.Int64 != 1 {
		return errors.New("hybrid upgrade lock unavailable")
	}
	return nil
}
func (s *Store) unlockProvision(ctx context.Context, c *sql.Conn) error {
	if s.engine == PostgreSQL {
		var got bool
		err := c.QueryRowContext(ctx, "SELECT pg_advisory_unlock(5787781328400121)").Scan(&got)
		if err != nil {
			return err
		}
		if !got {
			return errors.New("hybrid upgrade lock lost")
		}
		return nil
	}
	var got sql.NullInt64
	err := c.QueryRowContext(ctx, "SELECT RELEASE_LOCK(SHA2(CONCAT(DATABASE(), ':pressprout.hybrid.upgrade'),256))").Scan(&got)
	if err != nil {
		return err
	}
	if !got.Valid || got.Int64 != 1 {
		return errors.New("hybrid upgrade lock lost")
	}
	return nil
}

func (s *Store) closeUpgradeSession(c *sql.Conn, err *error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if e := s.unlockProvision(ctx, c); e != nil {
		discardConnection(c)
		*err = errors.Join(*err, e)
	}
	_ = c.Close()
}

func (s *Store) matchesLegacyRegistration(ctx context.Context, tx *sql.Tx, id uuid.UUID, existing, incoming []FieldDefinition) (bool, error) {
	var raw []byte
	err := tx.QueryRowContext(ctx, s.bind("SELECT original_definition FROM hybrid_type_upgrades WHERE type_id=? AND definitions_done=TRUE"), s.id(id)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if len(raw) == 0 {
		return false, nil
	}
	var original []FieldDefinition
	if err = json.Unmarshal(raw, &original); err != nil {
		return false, err
	}
	if !slices.Equal(original, incoming) {
		return false, nil
	}
	for i := range original {
		original[i].Filterable = true
	}
	return slices.Equal(original, existing), nil
}
