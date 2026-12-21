package storage

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"strings"

	"github.com/google/uuid"
)

// Restore state belongs to the destination installation. Native backups omit
// this table so restoring the same snapshot twice creates independent epochs.
const restoreStateTable = "pressprout_restore_state"

var ErrRestoreMaintenance = errors.New("restore maintenance is active")

// BackupSiteID binds the bundle and restore guard to the identity in the
// database snapshot. Offline recovery needs this check during maintenance.
// A site configured before the installer uses the operator's explicit UUID.
func (s *Store) BackupSiteID(ctx context.Context, requested uuid.UUID) (uuid.UUID, error) {
	site, err := s.readInstalledSite(ctx, s.db, false)
	if errors.Is(err, ErrNotFound) {
		if requested == uuid.Nil {
			return uuid.Nil, errors.New("supply --site-id for a manually configured site")
		}
		return requested, nil
	}
	if err != nil {
		return uuid.Nil, err
	}
	if requested != uuid.Nil && requested != site.SiteID {
		return uuid.Nil, errors.New("backup site UUID differs from the installed site")
	}
	return site.SiteID, nil
}

// PostgreSQL recovery belongs to the destination's public schema. The
// storage contract binary substitutes its private schema before tests start.
var postgresRestoreSchema = "public"

func (s *Store) restoreTable() string {
	if s.engine == PostgreSQL {
		return postgresRestoreSchema + "." + restoreStateTable
	}
	return restoreStateTable
}

type recoveryState struct {
	site, epoch          uuid.UUID
	phase, runtimeDigest string
}

func (s *Store) recoveryState(ctx context.Context) (recoveryState, error) {
	var state recoveryState
	err := s.db.QueryRowContext(ctx, "SELECT site_id,cache_epoch,phase,runtime_digest FROM "+s.restoreTable()+" WHERE singleton=1").Scan(&state.site, &state.epoch, &state.phase, &state.runtimeDigest)
	if errors.Is(err, sql.ErrNoRows) {
		// Ordinary migrated installations have an empty guard table. A restore
		// installs its row before the native client can create the core schema.
		return state, nil
	}
	if err != nil && missingTable(err) {
		// A fresh or older installation needs migration instructions. Once
		// the journal is current, a missing guard is a damaged installation.
		if schemaErr := s.CheckSchema(ctx); schemaErr != nil {
			return state, schemaErr
		}
		return state, errors.New("restore state table is missing from the current schema")
	}
	return state, err
}

// RuntimeEpoch guards startup and supplies a shared cache namespace for every
// server on the restored database. An original installation has no restore tag.
func (s *Store) RuntimeEpoch(ctx context.Context) (uuid.UUID, error) {
	state, err := s.recoveryState(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	if state.phase == "" && state.site == uuid.Nil && state.epoch == uuid.Nil {
		return uuid.Nil, nil
	}
	if state.phase != "ready" || state.site == uuid.Nil || state.epoch == uuid.Nil {
		return uuid.Nil, ErrRestoreMaintenance
	}
	return state.epoch, nil
}

// CheckRestoreMaintenance checks any destination guard before startup may write schema.
// An absent guard is allowed here so a fresh database can still be initialized.
func (s *Store) CheckRestoreMaintenance(ctx context.Context) error {
	_, err := s.siteInstallRestore(ctx, s.db)
	return err
}

// CheckReady additionally considers restoration state. CheckSchema stays
// available to offline verification and the operator's recovery tools.
func (s *Store) CheckReady(ctx context.Context) error {
	if _, err := s.RuntimeEpoch(ctx); err != nil {
		return err
	}
	return s.CheckSchema(ctx)
}

func (s *Store) withRecoveryLock(ctx context.Context, run func() error) (err error) {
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
	return run()
}

// RestoreIntoEmpty reserves a whole database. Source integrity is checked
// while the advisory lock excludes other restore commands and before any
// durable change. Native import can commit DDL incrementally on MySQL. Leave
// its guard in place on every failure, including a failed post-import check.
func (s *Store) RestoreIntoEmpty(ctx context.Context, site uuid.UUID, runtimeDigest [32]byte, stage, recoverAndVerify func() error) error {
	if site == uuid.Nil {
		return ErrInvalid
	}
	return s.withRecoveryLock(ctx, func() error {
		if err := s.requireEmptyDatabase(ctx); err != nil {
			return err
		}
		if err := stage(); err != nil {
			return err
		}
		epoch, err := uuid.NewRandom()
		if err != nil {
			return err
		}
		statements, err := restoreStateStatements(s.engine)
		if err != nil {
			return err
		}
		for _, statement := range statements {
			if _, err = s.db.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		if _, err = s.db.ExecContext(ctx, s.bind("INSERT INTO "+s.restoreTable()+" (singleton,site_id,cache_epoch,runtime_digest,phase) VALUES(1,?,?,?,'restoring')"),
			site.String(), epoch.String(), hex.EncodeToString(runtimeDigest[:])); err != nil {
			return err
		}
		if err = recoverAndVerify(); err != nil {
			return err
		}
		return s.changeRestorePhase(ctx, site, "restoring", "verified")
	})
}

// restoreStateStatements reads the guard table's statements from the schema baseline, so a
// restore creates the table exactly as migration does and its DDL lives in one place. No later
// migration may change the table; TestRestoreStateStatements enforces that.
func restoreStateStatements(engine Engine) ([]string, error) {
	family := "mysql"
	if engine == PostgreSQL {
		family = "postgres"
	}
	name := fmt.Sprintf("migrations/%s/%06d_baseline.up.sql", family, coreBaselineVersion)
	script, err := fs.ReadFile(migrationScripts{FS: coreMigrations, engine: engine}, name)
	if err != nil {
		return nil, err
	}
	var statements []string
	for _, statement := range splitMigrationStatements(string(script)) {
		if restoreStateStatement.MatchString(statement) {
			statements = append(statements, statement)
		}
	}
	if len(statements) == 0 || !strings.HasPrefix(statements[0], "CREATE TABLE") {
		return nil, fmt.Errorf("the schema baseline does not create %s", restoreStateTable)
	}
	return statements, nil
}

var restoreStateStatement = regexp.MustCompile("^(CREATE TABLE|ALTER TABLE ONLY) `?" + restoreStateTable + "`?\\s")

// FinishRestore releases serving only after the operator has had an
// opportunity to reconcile pending deliveries. A retried finish returns the
// original epoch, so all instances retain the same cache namespace.
func (s *Store) FinishRestore(ctx context.Context, site uuid.UUID, runtimeDigest [32]byte, verify func() error) (uuid.UUID, error) {
	var epoch uuid.UUID
	err := s.withRecoveryLock(ctx, func() error {
		state, err := s.recoveryState(ctx)
		if err != nil {
			return err
		}
		if site == uuid.Nil || state.site != site || state.epoch == uuid.Nil || (state.phase != "verified" && state.phase != "ready") {
			return errors.New("this database has no verified restore for the requested site")
		}
		if state.runtimeDigest != hex.EncodeToString(runtimeDigest[:]) {
			return errors.New("restore finish requires the matching compiled module inventory")
		}
		if err = verify(); err != nil {
			return err
		}
		epoch = state.epoch
		if state.phase == "ready" {
			return nil
		}
		// Serving starts with the next line. Without statistics the first uncached pages plan badly
		// enough to pass the public lookup deadline.
		if err = s.refreshStatistics(ctx); err != nil {
			return fmt.Errorf("gather database statistics: %w", err)
		}
		return s.changeRestorePhase(ctx, site, "verified", "ready")
	})
	return epoch, err
}

// refreshStatistics gathers the planner's statistics for the whole database, which a native import
// leaves empty until the engine's own background pass.
func (s *Store) refreshStatistics(ctx context.Context) error {
	if s.engine == PostgreSQL {
		_, err := s.db.ExecContext(ctx, "ANALYZE")
		return err
	}
	tables, err := s.baseTables(ctx)
	if err != nil {
		return err
	}
	for _, table := range tables {
		// ANALYZE TABLE reports its outcome as rows, also for a failure.
		if err := s.analyzeTable(ctx, table); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) baseTables(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT table_name FROM information_schema.tables
		WHERE table_schema=DATABASE() AND table_type='BASE TABLE' ORDER BY table_name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tables []string
	for rows.Next() {
		var table string
		if err := rows.Scan(&table); err != nil {
			return nil, err
		}
		tables = append(tables, table)
	}
	return tables, rows.Err()
}

func (s *Store) analyzeTable(ctx context.Context, table string) error {
	rows, err := s.db.QueryContext(ctx, "ANALYZE NO_WRITE_TO_BINLOG TABLE `"+strings.ReplaceAll(table, "`", "``")+"`")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name, operation, kind, message string
		if err := rows.Scan(&name, &operation, &kind, &message); err != nil {
			return err
		}
		if strings.EqualFold(kind, "error") {
			return fmt.Errorf("%s: %s", table, message)
		}
	}
	return rows.Err()
}

func (s *Store) changeRestorePhase(ctx context.Context, site uuid.UUID, from, to string) error {
	res, err := s.db.ExecContext(ctx, s.bind("UPDATE "+s.restoreTable()+" SET phase=? WHERE singleton=1 AND site_id=? AND phase=?"), to, site.String(), from)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return fmt.Errorf("restore state changed before transition from %s to %s", from, to)
	}
	return err
}

func (s *Store) requireEmptyDatabase(ctx context.Context) error {
	occupied, err := s.databaseHasObjects(ctx, s.db)
	if err != nil {
		return err
	}
	if occupied {
		return errors.New("restore requires a fresh, empty database")
	}
	return nil
}

func (s *Store) databaseHasObjects(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (bool, error) {
	// The dump covers a whole database. Tables alone would miss functions,
	// views, events and PostgreSQL objects in another schema.
	query := `SELECT DATABASE() IN ('mysql','sys','information_schema','performance_schema')
		OR EXISTS(SELECT 1 FROM information_schema.tables WHERE table_schema=DATABASE())
		OR EXISTS(SELECT 1 FROM information_schema.routines WHERE routine_schema=DATABASE())
		OR EXISTS(SELECT 1 FROM information_schema.events WHERE event_schema=DATABASE())`
	if s.engine == PostgreSQL {
		query = `SELECT (SELECT datistemplate FROM pg_catalog.pg_database WHERE datname=current_database())
			OR NOT EXISTS(SELECT 1 FROM pg_catalog.pg_namespace WHERE nspname='public')
			OR EXISTS(SELECT 1 FROM pg_catalog.pg_namespace WHERE nspname !~ '^pg_' AND nspname NOT IN ('public','information_schema'))
			OR EXISTS(SELECT 1 FROM pg_catalog.pg_depend WHERE refclassid='pg_catalog.pg_namespace'::regclass AND refobjid='public'::regnamespace)
			OR EXISTS(SELECT 1 FROM pg_catalog.pg_extension WHERE extname<>'plpgsql')
			OR EXISTS(SELECT 1 FROM pg_catalog.pg_largeobject_metadata)
			OR EXISTS(SELECT 1 FROM pg_catalog.pg_event_trigger)
			OR EXISTS(SELECT 1 FROM pg_catalog.pg_publication)
			OR EXISTS(SELECT 1 FROM pg_catalog.pg_foreign_server)`
	}
	var occupied bool
	err := db.QueryRowContext(ctx, query).Scan(&occupied)
	return occupied, err
}
