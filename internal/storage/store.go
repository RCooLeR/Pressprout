// Package storage implements Pressprout's relational storage contracts.
package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/RCooLeR/Pressprout/pkg/extension"
)

type Engine string

const (
	PostgreSQL Engine = "postgres"
	MySQL      Engine = "mysql"
	MariaDB    Engine = "mariadb"
)

var (
	ErrConflict = errors.New("conflicting storage state")
	ErrNotFound = errors.New("record not found")
	ErrInvalid  = errors.New("invalid storage input")
)

type Store struct {
	db               *sql.DB
	engine           Engine
	now              func() time.Time
	newID            func() (uuid.UUID, error)
	provisionHook    func(string) error
	modulePackages   atomic.Pointer[modulePackageExpectations]
	projectionFields atomic.Pointer[projectionCatalog]
	referenceBlocks  atomic.Pointer[extension.Registry]
	mailSearchKey    atomic.Pointer[MailSearchKey]
	postmarkEventKey atomic.Pointer[PostmarkEventKey]
	webhookSecretKey atomic.Pointer[[32]byte]
	// modules is the built-in module state this process serves (see Modules).
	modules moduleCache
	// themeModules reports the modules a theme release requires (see UseThemeModules).
	themeModules atomic.Pointer[ThemeModules]
	limits       atomic.Pointer[LimitsSettings]
	issuerMu     sync.Mutex
	issuerProven map[*sql.Tx]*issuerTxProof
}

type Option func(*Store)

// WithClock supplies the instant recorded on a draft or publication.
func WithClock(now func() time.Time) Option {
	return func(s *Store) { s.now = now }
}

// WithIDSource supplies application-generated UUIDv7 identities.
func WithIDSource(newID func() (uuid.UUID, error)) Option {
	return func(s *Store) { s.newID = newID }
}

// WithProvisionHook permits deterministic interruption at journal boundaries.
func WithProvisionHook(hook func(string) error) Option {
	return func(s *Store) { s.provisionHook = hook }
}

func Open(ctx context.Context, engine Engine, dsn string, options ...Option) (*Store, error) {
	db, err := openPool(engine, dsn, false)
	if err != nil {
		return nil, err
	}
	if err = db.PingContext(ctx); err != nil {
		db.Close()
		return nil, connectionError(ctx)
	}
	if _, err = serverVersion(ctx, db, engine); err != nil {
		db.Close()
		return nil, err
	}
	s := &Store{db: db, engine: engine, now: time.Now, newID: uuid.NewV7}
	for _, option := range options {
		if option == nil {
			db.Close()
			return nil, fmt.Errorf("%w: nil storage option", ErrInvalid)
		}
		option(s)
	}
	if s.now == nil || s.newID == nil {
		db.Close()
		return nil, fmt.Errorf("%w: nil clock or ID source", ErrInvalid)
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) ServerVersion(ctx context.Context) (string, error) {
	return serverVersion(ctx, s.db, s.engine)
}

func serverVersion(ctx context.Context, db *sql.DB, engine Engine) (string, error) {
	q := "SELECT VERSION()"
	if engine == PostgreSQL {
		q = "SHOW server_version"
	}
	var version string
	if err := db.QueryRowContext(ctx, q).Scan(&version); err != nil {
		return "", connectionError(ctx)
	}
	release := strings.TrimPrefix(version, "5.5.5-") // MariaDB's optional compatibility prefix
	fields := strings.FieldsFunc(release, func(c rune) bool { return c < '0' || c > '9' })
	if len(fields) < 2 {
		return "", errors.New("unrecognized database server version")
	}
	major, errMajor := strconv.Atoi(fields[0])
	minor, errMinor := strconv.Atoi(fields[1])
	minMajor, minMinor := 17, 0
	switch engine {
	case MySQL:
		minMajor, minMinor = 8, 4
	case MariaDB:
		minMajor, minMinor = 11, 4
	}
	if (engine == MariaDB) != strings.Contains(strings.ToLower(version), "mariadb") {
		return "", errors.New("configured engine does not match the database server")
	}
	if errMajor != nil || errMinor != nil || major < minMajor || (major == minMajor && minor < minMinor) {
		return "", fmt.Errorf("%s requires server line %d.%d or newer", engine, minMajor, minMinor)
	}
	return version, nil
}

// Driver errors during connection setup can include connection strings.
func connectionError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return errors.New("database connection failed (check the server, credentials and TLS settings)")
}

// DefaultDBMaxOpenConns and DefaultDBMaxIdleConns are the default SQL pool sizes.
const (
	DefaultDBMaxOpenConns = 32
	DefaultDBMaxIdleConns = 16
)

// WithPoolLimits overrides the SQL connection pool sizes. Zero values keep defaults.
func WithPoolLimits(maxOpen, maxIdle int) Option {
	return func(s *Store) {
		if s.db == nil {
			return
		}
		if maxOpen > 0 {
			s.db.SetMaxOpenConns(maxOpen)
		}
		if maxIdle > 0 {
			if maxOpen > 0 && maxIdle > maxOpen {
				maxIdle = maxOpen
			}
			s.db.SetMaxIdleConns(maxIdle)
		}
	}
}

func openPool(engine Engine, dsn string, migration bool) (*sql.DB, error) {
	connector, err := openConnector(engine, dsn, migration)
	if err != nil {
		return nil, err
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(DefaultDBMaxOpenConns)
	db.SetMaxIdleConns(DefaultDBMaxIdleConns)
	db.SetConnMaxLifetime(30 * time.Minute)
	return db, nil
}

// openConnector applies the session settings every connection needs: UTC, UTF-8 and, for the
// MySQL family, parsed DATETIME values.
func openConnector(engine Engine, dsn string, migration bool) (driver.Connector, error) {
	if dsn == "" {
		return nil, fmt.Errorf("%w: empty database connection string", ErrInvalid)
	}
	switch engine {
	case PostgreSQL:
		cfg, err := pgx.ParseConfig(dsn)
		if err != nil {
			return nil, fmt.Errorf("%w: malformed PostgreSQL connection string", ErrInvalid)
		}
		cfg.RuntimeParams["timezone"] = "UTC"
		cfg.RuntimeParams["client_encoding"] = "UTF8"
		return stdlib.GetConnector(*cfg), nil
	case MySQL, MariaDB:
		cfg, err := mysql.ParseDSN(dsn)
		if err != nil || cfg.DBName == "" {
			return nil, fmt.Errorf("%w: malformed MySQL-family connection string or missing database", ErrInvalid)
		}
		cfg.ParseTime = true
		cfg.Loc = time.UTC
		cfg.MultiStatements = migration
		if cfg.Params == nil {
			cfg.Params = make(map[string]string)
		}
		cfg.Params["time_zone"] = "'+00:00'"
		conn, err := mysql.NewConnector(cfg)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid MySQL-family configuration", ErrInvalid)
		}
		return conn, nil
	default:
		return nil, fmt.Errorf("%w: database engine must be postgres, mysql or mariadb", ErrInvalid)
	}
}

// bind translates placeholders in application-owned SQL. Queries using this
// helper contain no question marks in string literals or SQL operators.
func (s *Store) bind(query string) string {
	if s.engine != PostgreSQL {
		return query
	}
	var b strings.Builder
	index := 0
	for _, c := range query {
		if c != '?' {
			b.WriteRune(c)
			continue
		}
		index++
		b.WriteByte('$')
		b.WriteString(strconv.Itoa(index))
	}
	return b.String()
}

func (s *Store) id(id uuid.UUID) any {
	if s.engine == PostgreSQL {
		return id.String()
	}
	return id[:]
}

func uniqueViolation(err error) bool {
	var pg *pgconn.PgError
	var my *mysql.MySQLError
	return (errors.As(err, &pg) && pg.Code == "23505") || (errors.As(err, &my) && my.Number == 1062)
}

func missingTable(err error) bool {
	var pg *pgconn.PgError
	var my *mysql.MySQLError
	return (errors.As(err, &pg) && pg.Code == "42P01") || (errors.As(err, &my) && my.Number == 1146)
}

func retryableConflict(err error) bool {
	var pg *pgconn.PgError
	var my *mysql.MySQLError
	return (errors.As(err, &pg) && (pg.Code == "40001" || pg.Code == "40P01")) ||
		(errors.As(err, &my) && (my.Number == 1213 || my.Number == 1205))
}

// runWrite retries only a rolled-back transaction. Unknown commit outcomes
// (for example a dropped connection) are returned to the caller.
func (s *Store) runWrite(ctx context.Context, apply func(*sql.Tx) error) error {
	for attempt := 0; ; attempt++ {
		err := s.writeOnce(ctx, apply)
		if attempt >= 2 || !retryableConflict(err) || ctx.Err() != nil {
			return err
		}
	}
}

func (s *Store) writeOnce(ctx context.Context, apply func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if hasIssuer(ctx) {
		defer s.clearIssuerProof(tx)
	}
	if err = apply(tx); err != nil {
		return err
	}
	if err = s.proveIssuer(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}
