package storage

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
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

const coreSchemaVersion = 317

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
	version, dirty, count, err := readCoreJournal(ctx, db)
	if err != nil {
		if !missingMigrationJournal(err) {
			return errors.New("read core migration journal failed; verify schema-management permissions")
		}
	} else if count > 1 {
		return errors.New("core migration journal contains multiple versions; repair explicitly")
	} else if count == 1 {
		if err := migrationVersionAllowed(version, dirty); err != nil {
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
		return keyEventMigrationDriver{Driver: driver, db: db, ctx: ctx, engine: engine}, nil
	}
	driver, err := migratemysql.WithInstance(db, &migratemysql.Config{StatementTimeout: statementTimeout})
	if err != nil {
		return nil, err
	}
	return keyEventMigrationDriver{Driver: mysqlMigrationDriver{Driver: driver, db: db, ctx: ctx, engine: engine}, db: db, ctx: ctx, engine: engine}, nil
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

func migrationVersionAllowed(version int64, dirty bool) error {
	if version > coreSchemaVersion {
		return migrationAheadError{version}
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
