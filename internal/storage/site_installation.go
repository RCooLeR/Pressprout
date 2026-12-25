package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

// InstalledSite is the immutable identity assigned by the first-site installer.
type InstalledSite struct {
	SiteID     uuid.UUID `json:"site_id"`
	HostID     uuid.UUID `json:"host_id"`
	PostTypeID uuid.UUID `json:"post_type_id"`
	PageTypeID uuid.UUID `json:"page_type_id"`
}

var ErrSiteInstallOccupied = errors.New("site installation requires a fresh or empty Pressprout database")

var errSiteInstallClaimed = errors.New("site installation was claimed concurrently")

const siteInstallFingerprint = `'type_id','site_id','namespace','api_key','label','active_schema_version','provisioning_state'`

type siteInstallReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// WithSiteInstallationLock serializes the operator's preflight, migration and
// initialization. The dedicated connection releases its lock on every exit.
func (s *Store) WithSiteInstallationLock(ctx context.Context, run func() error) error {
	if run == nil {
		return ErrInvalid
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	defer discardConnection(conn)
	if s.engine == PostgreSQL {
		// A waiting statement holds a virtual transaction ID. Migrations
		// that create an index concurrently must be able to wait out all
		// active transactions without waiting on another installer.
		interval := time.NewTicker(100 * time.Millisecond)
		defer interval.Stop()
		for {
			var acquired bool
			if err := conn.QueryRowContext(ctx, "SELECT pg_catalog.pg_try_advisory_lock(5787781328400163)").Scan(&acquired); err != nil {
				return err
			}
			if acquired {
				break
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-interval.C:
			}
		}
	} else {
		var acquired sql.NullInt64
		err = conn.QueryRowContext(ctx, `SELECT GET_LOCK(SHA2(CONCAT(
			IF(@@lower_case_table_names<>0,LOWER(DATABASE()),DATABASE()), ':pressprout.site.install'),256),30)`).Scan(&acquired)
		if err == nil && (!acquired.Valid || acquired.Int64 != 1) {
			err = errors.New("site installation lock unavailable; retry after the other installer finishes")
		}
	}
	if err != nil {
		return err
	}
	return run()
}

// InstalledSite reads the durable receipt. Older and fresh databases have no
// install identity, even if an operator manually configured a site.
func (s *Store) InstalledSite(ctx context.Context) (InstalledSite, error) {
	if _, err := s.siteInstallRestore(ctx, s.db); err != nil {
		return InstalledSite{}, err
	}
	result, err := s.readInstalledSite(ctx, s.db, false)
	if missingTable(err) {
		return InstalledSite{}, ErrNotFound
	}
	return result, err
}

func (s *Store) readInstalledSite(ctx context.Context, q siteInstallReader, lock bool) (InstalledSite, error) {
	query := "SELECT site_id,host_id,post_type_id,page_type_id FROM site_installation WHERE singleton=1"
	if lock {
		query += " FOR UPDATE"
	}
	var site InstalledSite
	err := q.QueryRowContext(ctx, query).Scan(&site.SiteID, &site.HostID, &site.PostTypeID, &site.PageTypeID)
	if errors.Is(err, sql.ErrNoRows) {
		return InstalledSite{}, ErrNotFound
	}
	if err != nil {
		return InstalledSite{}, err
	}
	if site.SiteID == uuid.Nil || site.HostID == uuid.Nil || site.PostTypeID == uuid.Nil || site.PageTypeID == uuid.Nil {
		return InstalledSite{}, errors.New("site installation receipt is invalid")
	}
	return site, nil
}

// CheckSiteInstallTarget checks a database before the installer is allowed to
// run migrations. It leaves both the database catalog and data untouched.
func (s *Store) CheckSiteInstallTarget(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	restored, err := s.siteInstallRestore(ctx, tx)
	if err != nil {
		return err
	}
	occupied, err := s.installTargetHasObjects(ctx, tx)
	if err != nil || !occupied {
		return err
	}
	// The journal format is shared by other Go applications. Require the
	// original Pressprout registry shape as well, even on a partial migration.
	const fingerprint = `SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=`
	query := fingerprint + s.installSchema() + ` AND table_name='content_types' AND column_name IN (` + siteInstallFingerprint + `)`
	var columns int
	if err := tx.QueryRowContext(ctx, query).Scan(&columns); err != nil {
		return err
	}
	if columns != 7 {
		return ErrSiteInstallOccupied
	}
	version, dirty, count, err := readCoreJournal(ctx, tx)
	if err != nil || count != 1 || version < 1 {
		return ErrSiteInstallOccupied
	}
	if err := migrationVersionAllowed(version, dirty); err != nil {
		return err
	}
	if version >= 163 {
		if _, err := s.readInstalledSite(ctx, tx, false); !errors.Is(err, ErrNotFound) {
			return err
		}
	}
	if restored {
		return ErrSiteInstallOccupied
	}
	return s.rejectExistingSiteRows(ctx, tx)
}

// InstallSite atomically creates the receipt, the first administrator, the
// two body-only types and the site's list of built-in modules. Retrying a
// successful install only reads its receipt.
func (s *Store) InstallSite(ctx context.Context, username, verifier string, modules builtinmodules.Set) (InstalledSite, error) {
	return s.installSite(ctx, username, verifier, uuid.Nil, uuid.Nil, modules)
}

// InstallNetworkSite uses the two identities reserved by the primary directory.
// Retries can recover the exact target without adopting an unrelated installation.
func (s *Store) InstallNetworkSite(ctx context.Context, username, verifier string, siteID, hostID uuid.UUID, modules builtinmodules.Set) (InstalledSite, error) {
	if siteID == uuid.Nil || hostID == uuid.Nil || siteID == hostID {
		return InstalledSite{}, ErrInvalid
	}
	return s.installSite(ctx, username, verifier, siteID, hostID, modules)
}

func (s *Store) installSite(ctx context.Context, username, verifier string, siteID, hostID uuid.UUID, modules builtinmodules.Set) (InstalledSite, error) {
	if module, dependency, ok := modules.Missing(); ok {
		return InstalledSite{}, &ModuleRequiredError{Module: dependency, By: module}
	}
	if err := s.CheckReady(ctx); err != nil {
		return InstalledSite{}, err
	}
	var installed InstalledSite
	for attempt := 0; attempt < 2; attempt++ {
		err := s.runWrite(ctx, func(tx *sql.Tx) error {
			var err error
			installed, err = s.readInstalledSite(ctx, tx, true)
			if err == nil && siteID != uuid.Nil && (siteID != installed.SiteID || hostID != installed.HostID) {
				return ErrSiteInstallOccupied
			}
			if !errors.Is(err, ErrNotFound) {
				return err
			}
			restored, err := s.siteInstallRestore(ctx, tx)
			if err != nil {
				return err
			}
			if restored {
				return ErrSiteInstallOccupied
			}
			if username == "" || verifier == "" {
				return ErrInvalid
			}
			if installed, err = s.createInstalledSite(ctx, tx, username, verifier, siteID, hostID); err != nil {
				return err
			}
			return s.writeBuiltinModules(ctx, tx, modules)
		})
		if !errors.Is(err, errSiteInstallClaimed) {
			if err != nil {
				return InstalledSite{}, err
			}
			return installed, nil
		}
		// A concurrent writer committed while this transaction was trying
		// to insert the singleton. Read its receipt in a fresh transaction.
	}
	return InstalledSite{}, ErrConflict
}

func (s *Store) createInstalledSite(ctx context.Context, tx *sql.Tx, username, verifier string, siteID, hostID uuid.UUID) (InstalledSite, error) {
	site := InstalledSite{SiteID: siteID, HostID: hostID}
	var adminID uuid.UUID
	seen := make(map[uuid.UUID]bool, 5)
	for _, id := range []*uuid.UUID{&site.SiteID, &site.HostID, &site.PostTypeID, &site.PageTypeID, &adminID} {
		if *id == uuid.Nil {
			generated, err := s.newID()
			if err != nil {
				return InstalledSite{}, err
			}
			*id = generated
		}
		if *id == uuid.Nil || seen[*id] {
			return InstalledSite{}, errors.New("could not generate distinct site installation identifiers")
		}
		seen[*id] = true
	}
	_, err := tx.ExecContext(ctx, s.bind("INSERT INTO site_installation (singleton,site_id,host_id,post_type_id,page_type_id) VALUES (1,?,?,?,?)"),
		s.id(site.SiteID), s.id(site.HostID), s.id(site.PostTypeID), s.id(site.PageTypeID))
	if uniqueViolation(err) {
		return InstalledSite{}, errSiteInstallClaimed
	}
	if err != nil {
		return InstalledSite{}, err
	}
	if err := s.rejectExistingSiteRows(ctx, tx); err != nil {
		return InstalledSite{}, err
	}
	if err := s.insertMainGardenTx(ctx, tx, site.SiteID, site.HostID, adminID, s.now().UTC().Truncate(time.Microsecond)); err != nil {
		return InstalledSite{}, err
	}
	if err := s.createSiteUser(ctx, tx, site.SiteID, adminID, username, verifier, UserGrant{Role: "admin"}, true); err != nil {
		return InstalledSite{}, err
	}
	for _, def := range []TypeDefinition{
		{SiteID: site.SiteID, TypeID: site.PostTypeID, Namespace: "core", Key: "post", Label: "Post"},
		{SiteID: site.SiteID, TypeID: site.PageTypeID, Namespace: "core", Key: "page", Label: "Page"},
	} {
		if err := ValidateTypeDefinition(def); err != nil {
			return InstalledSite{}, err
		}
		if err := s.insertTypeDefinition(ctx, tx, def, "[]"); err != nil {
			return InstalledSite{}, err
		}
		if err := s.activateProvisionedType(ctx, tx, def.TypeID); err != nil {
			return InstalledSite{}, err
		}
	}
	return site, nil
}

func (s *Store) siteInstallRestore(ctx context.Context, q siteInstallReader) (bool, error) {
	schema := s.installSchema()
	var args []any
	if s.engine == PostgreSQL {
		schema = "$1"
		args = append(args, postgresRestoreSchema)
	}
	var exists bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM information_schema.tables WHERE table_schema=`+
		schema+` AND table_name='pressprout_restore_state' AND table_type='BASE TABLE')`, args...).Scan(&exists); err != nil || !exists {
		return false, err
	}
	var state recoveryState
	err := q.QueryRowContext(ctx, "SELECT site_id,cache_epoch,phase FROM "+s.restoreTable()+" WHERE singleton=1").
		Scan(&state.site, &state.epoch, &state.phase)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if state.phase != "ready" || state.site == uuid.Nil || state.epoch == uuid.Nil {
		return false, ErrRestoreMaintenance
	}
	return true, nil
}

func (s *Store) installTargetHasObjects(ctx context.Context, q siteInstallReader) (bool, error) {
	if s.engine != PostgreSQL {
		return s.databaseHasObjects(ctx, q)
	}
	// First-time installation targets current_schema(). Unrelated empty schemas
	// beside public must not block installation, while any object in
	// current_schema() still goes through Pressprout's schema and emptiness checks.
	const query = `SELECT (SELECT datistemplate FROM pg_catalog.pg_database WHERE datname=current_database())
		OR current_schema() IS NULL
		OR EXISTS(
			SELECT 1 FROM pg_catalog.pg_depend d
			JOIN pg_catalog.pg_namespace n ON n.oid=d.refobjid
			WHERE d.refclassid='pg_catalog.pg_namespace'::regclass
			AND n.nspname=current_schema()
		)`
	var occupied bool
	err := q.QueryRowContext(ctx, query).Scan(&occupied)
	return occupied, err
}

func (s *Store) installSchema() string {
	if s.engine == PostgreSQL {
		return "current_schema()"
	}
	return "DATABASE()"
}

// Check base tables with a site ownership column, including module tables.
// The install receipt is checked separately and may be uncommitted.
func (s *Store) rejectExistingSiteRows(ctx context.Context, q siteInstallReader) error {
	schema := s.installSchema()
	rows, err := q.QueryContext(ctx, `SELECT c.table_schema,c.table_name FROM information_schema.columns c
		JOIN information_schema.tables t ON t.table_schema=c.table_schema AND t.table_name=c.table_name
		WHERE c.table_schema=`+schema+` AND c.column_name='site_id' AND t.table_type='BASE TABLE'
		AND c.table_name<>'site_installation' ORDER BY c.table_name`)
	if err != nil {
		return err
	}
	defer rows.Close()
	exists := make([]string, 0)
	for rows.Next() {
		var schema, table string
		if err := rows.Scan(&schema, &table); err != nil {
			return err
		}
		qualified := s.installIdentifier(schema) + "." + s.installIdentifier(table)
		exists = append(exists, "EXISTS (SELECT 1 FROM "+qualified+" WHERE site_id IS NOT NULL)")
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(exists) == 0 {
		return fmt.Errorf("%w: Pressprout registry is missing", ErrSiteInstallOccupied)
	}
	var occupied bool
	if err := q.QueryRowContext(ctx, "SELECT "+strings.Join(exists, " OR ")).Scan(&occupied); err != nil {
		return err
	}
	if occupied {
		return ErrSiteInstallOccupied
	}
	return nil
}

func (s *Store) installIdentifier(name string) string {
	if s.engine == PostgreSQL {
		return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
	}
	return quoteMigrationIdentifier(name)
}
