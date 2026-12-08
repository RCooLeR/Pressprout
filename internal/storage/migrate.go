package storage

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database"
	migratemysql "github.com/golang-migrate/migrate/v4/database/mysql"
	migratepgx "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

//go:embed migrations/*/*.sql
var coreMigrations embed.FS

const coreSchemaVersion = 343

// coreBaselineVersion is the squashed baseline: one migration per engine family that creates the
// whole schema the earlier chain built. A database below it cannot be upgraded and is rebuilt.
const coreBaselineVersion = 317

// RequiredSchemaVersion identifies the core migration expected by this binary.
func RequiredSchemaVersion() int { return coreSchemaVersion }

// DefaultMigrationStatementTimeout is the default time limit for one core migration.
const DefaultMigrationStatementTimeout = 30 * time.Second

// Migrate applies embedded core migrations using an independent operator pool.
func Migrate(ctx context.Context, engine Engine, dsn string) error {
	return MigrateWithStatementTimeout(ctx, engine, dsn, DefaultMigrationStatementTimeout)
}

// MigrateWithStatementTimeout controls execution time for individual core SQL
// migrations. Each driver holds its own session-level schema lock.
func MigrateWithStatementTimeout(ctx context.Context, engine Engine, dsn string, statementTimeout time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if statementTimeout <= 0 {
		return fmt.Errorf("%w: migration statement timeout must be positive", ErrInvalid)
	}
	family := "mysql"
	if engine == PostgreSQL {
		family = "postgres"
	} else if engine != MySQL && engine != MariaDB {
		return errors.New("unsupported migration engine")
	}
	db, err := openPool(engine, dsn, true)
	if err != nil {
		return errors.New("open migration database failed")
	}
	defer db.Close()
	if err := db.PingContext(ctx); err != nil {
		return errors.New("connect migration database failed")
	}
	if _, err := serverVersion(ctx, db, engine); err != nil {
		return err
	}
	// Check before constructing the driver: its initialization can create the
	// journal. A database from a newer binary must receive no schema writes.
	// Defer dirty-state rejection to runner.Up() under the advisory lock so a
	// concurrent startup migration does not look dirty to a sibling process.
	version, _, count, err := readCoreJournal(ctx, db)
	if err != nil {
		if !missingMigrationJournal(err) {
			return errors.New("read core migration journal failed; verify schema-management permissions")
		}
	} else if count > 1 {
		return errors.New("core migration journal contains multiple versions; repair explicitly")
	} else if count == 1 {
		if err := migrationVersionAllowed(version, false); err != nil {
			return err
		}
	}
	driver, err := newCoreMigrationDriver(ctx, db, engine, statementTimeout)
	if err != nil {
		return errors.New("initialize migration lock and journal failed")
	}
	source, err := newCoreMigrationSource(engine)
	if err != nil {
		driver.Close()
		return errors.New("open embedded migrations failed")
	}
	runner, err := migrate.NewWithInstance("iofs", source, family, guardedMigrationDriver{driver})
	if err != nil {
		source.Close()
		driver.Close()
		return errors.New("initialize core migrations failed")
	}
	defer runner.Close()
	runner.LockTimeout = 30 * time.Second
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			runner.GracefulStop <- true
		case <-done:
		}
	}()
	if err := runner.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		var dirty migrate.ErrDirty
		if errors.As(err, &dirty) {
			return fmt.Errorf("core migration version %d is dirty; repair explicitly before retrying", dirty.Version)
		}
		var ahead migrationAheadError
		if errors.As(err, &ahead) {
			return ahead
		}
		return errors.New("core migration failed; inspect schema migration version and dirty state")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	store := &Store{db: db, engine: engine, now: time.Now}
	if err := store.UpgradeHybrid(ctx); err != nil {
		return err
	}
	if err := store.UpgradeSearch(ctx); err != nil {
		return err
	}
	if err := store.backfillImageIndexPolicy(ctx); err != nil {
		return err
	}
	return store.backfillNewsPublicationDates(ctx)
}

func newCoreMigrationDriver(ctx context.Context, db *sql.DB, engine Engine, statementTimeout time.Duration) (database.Driver, error) {
	if engine == PostgreSQL {
		driver, err := migratepgx.WithInstance(db, &migratepgx.Config{StatementTimeout: statementTimeout})
		if err != nil {
			return nil, err
		}
		return driver, nil
	}
	driver, err := migratemysql.WithInstance(db, &migratemysql.Config{StatementTimeout: statementTimeout})
	if err != nil {
		return nil, err
	}
	return mysqlMigrationDriver{Driver: driver, db: db, ctx: ctx}, nil
}

// mysqlMigrationDriver runs a script one statement at a time on the driver's own connection, so
// session settings such as FOREIGN_KEY_CHECKS carry from one statement to the next. Statements
// end with a semicolon at the end of a line. A down script whose first line names a guard in
// mysqlDowngradeGuards runs its remaining DDL only after the guard finds no rows to protect.
type mysqlMigrationDriver struct {
	database.Driver
	db  *sql.DB
	ctx context.Context
}

// mysqlDowngradeGuard refuses a downgrade while selection still matches rows. MySQL DDL commits
// on its own, so PostgreSQL scripts check the same condition inside their transaction instead.
type mysqlDowngradeGuard struct{ locks, selection, message string }

var mysqlDowngradeGuards = map[string]mysqlDowngradeGuard{
	"-- require_empty_page_tree":            {"page_tree WRITE", "page_tree", "retained page tree positions require a verified pre-update backup"},
	"-- require_empty_site_sections":        {"site_sections WRITE", "site_sections", "retained site sections require a verified pre-update backup"},
	"-- require_empty_site_section_types":   {"site_section_types WRITE", "site_section_types", "retained site section types require a verified pre-update backup"},
	"-- require_no_agent_roles":             {"site_roles WRITE", "site_roles WHERE capabilities>=8192", "remove the agents capability from custom roles before downgrading"},
	"-- require_empty_agent_settings":       {"agent_settings WRITE", "agent_settings", "retained agent settings require a verified pre-update backup"},
	"-- require_empty_agent_connections":    {"agent_connections WRITE", "agent_connections", "retained agent connections require a verified pre-update backup"},
	"-- require_empty_agent_refresh_tokens": {"agent_refresh_tokens WRITE", "agent_refresh_tokens", "retained agent connections require a verified pre-update backup"},
	"-- require_empty_agent_requests":       {"agent_requests WRITE", "agent_requests", "retained agent requests require a verified pre-update backup"},
	"-- require_no_agent_revisions":         {"article_revisions WRITE", "article_revisions WHERE agent_name IS NOT NULL", "retained agent attribution requires a verified pre-update backup"},
	"-- require_no_exclusive_editing":       {"editing_settings WRITE", "editing_settings WHERE exclusive_editing", "retained exclusive editing settings require a verified pre-update backup"},
	"-- require_analytics_module_on":        {"module_states READ, analytics_settings WRITE", "module_states WHERE module_id='analytics' AND NOT enabled", "turn the analytics module on before downgrading"},
	"-- require_consent_module_off":         {"module_states READ, consent_settings WRITE", "module_states WHERE module_id='consent' AND enabled", "turn the consent module off before downgrading"},
	"-- require_agents_module_off":          {"module_states READ, agent_settings WRITE", "module_states WHERE module_id='agents' AND enabled", "turn the agents module off before downgrading"},
	// Older binaries assume an agent connection lasts eight hours at most.
	"-- require_short_agent_connections": {"agent_connections READ, agent_settings WRITE",
		"agent_connections WHERE revoked_at IS NULL AND expires_at > UTC_TIMESTAMP(6) AND expires_at > DATE_ADD(approved_at, INTERVAL 8 HOUR)",
		"set the agent connection lifetime to eight hours before downgrading"},
}

// mysqlDowngradeCleanup deletes, under the same lock as its DDL, rows only the newer schema can
// hold and nobody needs kept, such as short-lived bearer grants.
type mysqlDowngradeCleanup struct{ locks, statement string }

var mysqlDowngradeCleanups = map[string]mysqlDowngradeCleanup{
	// Agent preview links last ten minutes at most; downgrading ends them.
	"-- forget_agent_previews": {"preview_grants WRITE", "DELETE FROM preview_grants WHERE agent_connection_id IS NOT NULL"},
}

func (d mysqlMigrationDriver) Run(reader io.Reader) error {
	raw, err := io.ReadAll(reader)
	if err != nil {
		return err
	}
	script := strings.ReplaceAll(string(raw), "\r\n", "\n")
	marker, ddl, _ := strings.Cut(script, "\n")
	if guard, ok := mysqlDowngradeGuards[strings.TrimSpace(marker)]; ok {
		return d.runGuardedDDL(guard, strings.TrimSpace(ddl))
	}
	if cleanup, ok := mysqlDowngradeCleanups[strings.TrimSpace(marker)]; ok {
		return d.runLockedDDL(cleanup.locks, strings.TrimSpace(ddl), func(conn *sql.Conn) error {
			_, err := conn.ExecContext(d.ctx, cleanup.statement)
			return err
		})
	}
	for _, statement := range splitMigrationStatements(script) {
		if err := d.Driver.Run(strings.NewReader(statement)); err != nil {
			return err
		}
	}
	return nil
}

// runGuardedDDL keeps the check and the DDL on one locked connection, so no writer can add a
// row between them.
func (d mysqlMigrationDriver) runGuardedDDL(guard mysqlDowngradeGuard, ddl string) error {
	return d.runLockedDDL(guard.locks, ddl, func(conn *sql.Conn) error {
		var used bool
		if err := conn.QueryRowContext(d.ctx, "SELECT EXISTS (SELECT 1 FROM "+guard.selection+")").Scan(&used); err != nil {
			return err
		}
		if used {
			return errors.New(guard.message)
		}
		return nil
	})
}

// runLockedDDL runs before, then the DDL, on one connection holding the table locks.
func (d mysqlMigrationDriver) runLockedDDL(locks, ddl string, before func(*sql.Conn) error) error {
	conn, err := d.db.Conn(d.ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err = conn.ExecContext(d.ctx, "LOCK TABLES "+locks); err != nil {
		return err
	}
	defer conn.ExecContext(context.WithoutCancel(d.ctx), "UNLOCK TABLES")
	if err = before(conn); err != nil {
		return err
	}
	_, err = conn.ExecContext(d.ctx, ddl)
	return err
}

// splitMigrationStatements splits a script after each line that ends with a semicolon and drops
// comment-only and empty statements.
func splitMigrationStatements(script string) []string {
	var statements []string
	var current strings.Builder
	for _, line := range strings.SplitAfter(strings.ReplaceAll(script, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if current.Len() == 0 && (trimmed == "" || strings.HasPrefix(trimmed, "--")) {
			continue
		}
		current.WriteString(line)
		if strings.HasSuffix(trimmed, ";") {
			statements = append(statements, strings.TrimSpace(current.String()))
			current.Reset()
		}
	}
	if rest := strings.TrimSpace(current.String()); rest != "" {
		statements = append(statements, rest)
	}
	return statements
}

func quoteMigrationIdentifier(name string) string {
	return "`" + strings.ReplaceAll(name, "`", "``") + "`"
}

// CheckSchema is read-only: runtime credentials never create a migration journal.
func (s *Store) CheckSchema(ctx context.Context) error {
	version, dirty, count, err := readCoreJournal(ctx, s.db)
	if err != nil {
		return errors.New("read core migration journal failed; run migrate first")
	}
	if count != 1 {
		return errors.New("core migration journal must contain exactly one version")
	}
	if err := checkCoreVersion(version, dirty); err != nil {
		return err
	}
	var complete int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM storage_upgrades WHERE upgrade_key='hybrid-v1' AND completed_at IS NOT NULL").Scan(&complete); err != nil {
		return errors.New("read hybrid upgrade journal failed; run migrate")
	}
	if complete != 1 {
		return errors.New("hybrid data upgrade incomplete; run migrate offline before serving")
	}
	if err := s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM storage_upgrades WHERE upgrade_key=? AND completed_at IS NOT NULL"), searchUpgradeKey).Scan(&complete); err != nil {
		return errors.New("read search upgrade journal failed; run migrate")
	}
	if complete != 1 {
		return errors.New("search data upgrade incomplete; run migrate offline before serving")
	}
	if err := s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM storage_upgrades WHERE upgrade_key=? AND completed_at IS NOT NULL"), searchExcerptUpgradeKey).Scan(&complete); err != nil {
		return errors.New("read authored excerpt search upgrade journal failed; run migrate")
	}
	if complete != 1 {
		return errors.New("authored excerpt search upgrade incomplete; run migrate offline before serving")
	}
	var pending bool
	if err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM published_items WHERE noimageindex IS NULL)").Scan(&pending); err != nil {
		return errors.New("read image indexing policy projection failed; run migrate")
	}
	if pending {
		return errors.New("image indexing policy upgrade incomplete; run migrate before serving")
	}
	return nil
}

func readCoreJournal(ctx context.Context, db interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}) (version int64, dirty bool, count int, err error) {
	rows, err := db.QueryContext(ctx, "SELECT version, dirty FROM schema_migrations")
	if err != nil {
		return 0, false, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		count++
		if err := rows.Scan(&version, &dirty); err != nil {
			return 0, false, 0, err
		}
	}
	return version, dirty, count, rows.Err()
}

func missingMigrationJournal(err error) bool {
	var pg *pgconn.PgError
	var my *mysql.MySQLError
	return (errors.As(err, &pg) && pg.Code == "42P01") || (errors.As(err, &my) && my.Number == 1146)
}

type migrationAheadError struct{ version int64 }

func (e migrationAheadError) Error() string {
	return fmt.Sprintf("core migration version %d is newer than this binary supports (%d); use the matching or newer binary", e.version, coreSchemaVersion)
}

// errPreBaselineSchema refuses a database the earlier migration chain left below the baseline.
type errPreBaselineSchema struct{ version int64 }

func (e errPreBaselineSchema) Error() string {
	return fmt.Sprintf("core migration version %d predates the schema baseline %d; create a new database and restore content into it", e.version, coreBaselineVersion)
}

func migrationVersionAllowed(version int64, dirty bool) error {
	if version > coreSchemaVersion {
		return migrationAheadError{version}
	}
	if version > 0 && version < coreBaselineVersion {
		return errPreBaselineSchema{version}
	}
	if dirty {
		return fmt.Errorf("core migration version %d is dirty; repair explicitly before retrying", version)
	}
	return nil
}

// The second check happens after golang-migrate has acquired its session lock,
// covering another operator finishing a newer migration after our preflight.
type guardedMigrationDriver struct{ database.Driver }

func (d guardedMigrationDriver) Version() (int, bool, error) {
	version, dirty, err := d.Driver.Version()
	if err == nil && int64(version) > coreSchemaVersion {
		err = migrationAheadError{int64(version)}
	}
	return version, dirty, err
}

func checkCoreVersion(version int64, dirty bool) error {
	if dirty {
		return fmt.Errorf("core migration version %d is dirty; repair explicitly before serving", version)
	}
	if version != coreSchemaVersion {
		return fmt.Errorf("core migration version %d does not match required version %d", version, coreSchemaVersion)
	}
	return nil
}
