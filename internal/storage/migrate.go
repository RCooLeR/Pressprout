package storage

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/golang-migrate/migrate/v4/database"
	migratemysql "github.com/golang-migrate/migrate/v4/database/mysql"
	migratepgx "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

//go:embed migrations/*/*.sql
var coreMigrations embed.FS

const coreSchemaVersion = 505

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

// MigrateAtStartup applies pending migrations but never retries a dirty journal.
func MigrateAtStartup(ctx context.Context, engine Engine, dsn string) error {
	return migrateCore(ctx, engine, dsn, DefaultMigrationStatementTimeout, false)
}

// MigrateWithStatementTimeout controls execution time for individual core SQL
// migrations. Each driver holds its own session-level schema lock.
func MigrateWithStatementTimeout(ctx context.Context, engine Engine, dsn string, statementTimeout time.Duration) error {
	return migrateCore(ctx, engine, dsn, statementTimeout, true)
}

func migrateCore(ctx context.Context, engine Engine, dsn string, statementTimeout time.Duration, recoverDirty bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if statementTimeout <= 0 {
		return fmt.Errorf("%w: migration statement timeout must be positive", ErrInvalid)
	}
	if engine != PostgreSQL && engine != MySQL && engine != MariaDB {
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
	// Check before taking writes: a database from a newer binary or before the
	// baseline must receive no schema writes. Dirty-state recovery happens under
	// the migration lock below.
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
	if engine == PostgreSQL {
		if err := migratePostgresAtomic(ctx, db, statementTimeout, recoverDirty); err != nil {
			return err
		}
	} else {
		if err := migrateMySQLFamily(ctx, db, engine, statementTimeout, recoverDirty); err != nil {
			return err
		}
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

type coreUpMigration struct {
	version uint
	sql     string
}

func loadCoreUpMigrations(engine Engine) ([]coreUpMigration, error) {
	source, err := newCoreMigrationSource(engine)
	if err != nil {
		return nil, err
	}
	defer source.Close()
	var list []coreUpMigration
	v, err := source.First()
	for err == nil {
		body, _, readErr := source.ReadUp(v)
		if readErr != nil {
			return nil, fmt.Errorf("read core migration %d: %w", v, readErr)
		}
		raw, ioErr := io.ReadAll(body)
		body.Close()
		if ioErr != nil {
			return nil, fmt.Errorf("read core migration %d: %w", v, ioErr)
		}
		list = append(list, coreUpMigration{version: v, sql: string(raw)})
		v, err = source.Next(v)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return list, nil
}

// migratePostgresAtomic runs each PostgreSQL migration and its schema_migrations
// version update inside the same transaction while holding the PostgreSQL
// advisory lock. Because PostgreSQL DDL is transactional, a failed or
// interrupted migration rolls back completely and never leaves the journal dirty.
// If an earlier binary left a dirty version in [coreBaselineVersion, coreSchemaVersion],
// retrying that version inside an atomic transaction heals it cleanly.
func migratePostgresAtomic(ctx context.Context, db *sql.DB, statementTimeout time.Duration, recoverDirty bool) error {
	migrations, err := loadCoreUpMigrations(PostgreSQL)
	if err != nil {
		return errors.New("open embedded migrations failed")
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return errors.New("open migration connection failed")
	}
	defer conn.Close()

	var currentSchema sql.NullString
	_ = conn.QueryRowContext(ctx, "SELECT CURRENT_SCHEMA()").Scan(&currentSchema)
	schemaName := currentSchema.String
	if schemaName == "" {
		schemaName = "public"
	}
	lockID, err := database.GenerateAdvisoryLockId("schema_migrations", schemaName)
	if err != nil {
		return errors.New("generate migration lock id failed")
	}
	if err := acquirePostgresLock(ctx, conn, "core migration", lockID); err != nil {
		return err
	}
	defer func() {
		_, _ = conn.ExecContext(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", lockID)
	}()

	if _, err := conn.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS schema_migrations (version bigint NOT NULL PRIMARY KEY, dirty boolean NOT NULL)"); err != nil {
		return fmt.Errorf("ensure migration journal failed: %s", sanitizeMigrationError(err))
	}
	version, dirty, count, err := readCoreJournal(ctx, conn)
	if err != nil {
		return fmt.Errorf("read core migration journal failed: %s", sanitizeMigrationError(err))
	}
	if count > 1 {
		return errors.New("core migration journal contains multiple versions; repair explicitly")
	}
	if count == 1 {
		if err := migrationVersionAllowed(version, dirty && !recoverDirty); err != nil {
			return err
		}
	}

	var startAfter int64
	if count == 0 {
		startAfter = 0
	} else if dirty {
		slog.WarnContext(ctx, "recovering dirty PostgreSQL core migration atomically", "version", version)
		startAfter = version - 1
	} else {
		startAfter = version
	}

	timeoutSQL := fmt.Sprintf("SET LOCAL statement_timeout = '%dms'", statementTimeout.Milliseconds())
	for _, m := range migrations {
		if int64(m.version) <= startAfter {
			continue
		}
		if int64(m.version) > coreSchemaVersion {
			break
		}
		tx, err := conn.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("core migration %d begin failed: %s", m.version, sanitizeMigrationError(err))
		}
		if _, err := tx.ExecContext(ctx, timeoutSQL); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("core migration %d timeout setup failed: %s", m.version, sanitizeMigrationError(err))
		}
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("core migration %d failed: %s", m.version, sanitizeMigrationError(err))
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM schema_migrations"); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("core migration %d journal update failed: %s", m.version, sanitizeMigrationError(err))
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO schema_migrations (version, dirty) VALUES ($1, FALSE)", int64(m.version)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("core migration %d journal update failed: %s", m.version, sanitizeMigrationError(err))
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("core migration %d commit failed: %s", m.version, sanitizeMigrationError(err))
		}
	}
	return nil
}

// migrateMySQLFamily runs MySQL/MariaDB migrations under the driver lock.
// Every post-baseline migration is a single atomic statement (enforced by
// TestMySQLMigrationsHaveOneStatement), so on failure we leave the journal at
// the previous clean version instead of stranding it in a dirty state, and an
// already-dirty post-baseline version is cleanly retried.
func migrateMySQLFamily(ctx context.Context, db *sql.DB, engine Engine, statementTimeout time.Duration, recoverDirty bool) error {
	migrations, err := loadCoreUpMigrations(engine)
	if err != nil {
		return errors.New("open embedded migrations failed")
	}
	driver, err := newCoreMigrationDriver(ctx, db, engine, statementTimeout)
	if err != nil {
		return errors.New("initialize migration lock and journal failed")
	}
	if err := driver.Lock(); err != nil {
		return fmt.Errorf("acquire migration lock failed: %s", sanitizeMigrationError(err))
	}
	defer func() { _ = driver.Unlock() }()

	ver, dirty, err := driver.Version()
	if err != nil {
		return fmt.Errorf("read core migration version failed: %s", sanitizeMigrationError(err))
	}
	if dirty && ver == coreBaselineVersion {
		return errors.New("incomplete initial schema: inspect the interrupted installation and restart in an empty database or restore a verified backup")
	}
	if ver >= 0 || dirty {
		if err := migrationVersionAllowed(int64(ver), dirty && !recoverDirty); err != nil {
			return err
		}
	}
	var startAfter int64
	if ver < 0 {
		startAfter = 0
	} else if dirty {
		if int64(ver) <= coreBaselineVersion {
			return fmt.Errorf("core migration version %d is dirty; repair explicitly before retrying", ver)
		}
		slog.WarnContext(ctx, "recovering dirty single-statement core migration", "version", ver)
		if err := driver.SetVersion(ver-1, false); err != nil {
			return fmt.Errorf("reset dirty core migration %d failed: %s", ver, sanitizeMigrationError(err))
		}
		startAfter = int64(ver - 1)
	} else {
		startAfter = int64(ver)
	}

	for _, m := range migrations {
		if int64(m.version) <= startAfter {
			continue
		}
		if int64(m.version) > coreSchemaVersion {
			break
		}
		if m.version == coreBaselineVersion {
			// The baseline contains multiple implicitly committed statements.
			// Its dirty marker must survive an interruption after any of them.
			if err := driver.SetVersion(int(m.version), true); err != nil {
				return fmt.Errorf("mark initial schema in progress: %s", sanitizeMigrationError(err))
			}
		}
		if err := runMySQLMigration(ctx, db, driver, m); err != nil {
			return err
		}
	}
	return nil
}

func runMySQLMigration(ctx context.Context, db *sql.DB, driver database.Driver, m coreUpMigration) error {
	applied, err := migrationAlreadyApplied(ctx, db, m)
	if err != nil {
		return fmt.Errorf("core migration %d failed: %s", m.version, sanitizeMigrationError(err))
	}
	if !applied {
		if err := driver.Run(strings.NewReader(m.sql)); err != nil {
			return fmt.Errorf("core migration %d failed: %s", m.version, sanitizeMigrationError(err))
		}
	}
	if err := driver.SetVersion(int(m.version), false); err != nil {
		return fmt.Errorf("core migration %d journal update failed: %s", m.version, sanitizeMigrationError(err))
	}
	return nil
}

// A MySQL DDL commit and its journal receipt are separate. Reconcile known
// shapes under the migration lock. Any drift must stop the upgrade.
func migrationAlreadyApplied(ctx context.Context, db *sql.DB, migration coreUpMigration) (bool, error) {
	version := migration.version
	var table string
	column, expected := "public_version_id", "binary(16)"
	switch version {
	case 318:
		return migrationTableApplied(ctx, db, "page_tree", migration.sql)
	case 364:
		return migrationTableApplied(ctx, db, "public_video_media", migration.sql)
	case 365:
		return migrationTableApplied(ctx, db, "video_companions", migration.sql)
	case 366:
		table = "download_audit"
	case 367:
		table = "download_packages"
	case 368:
		table, column, expected = "content_items", "original_published_at", "datetime(6)"
	case 370:
		table, column, expected = "download_package_files", "archived", "tinyint(1)"
	case 372:
		table, column, expected = "audit_entries", "redirect_details", "varbinary(4096)"
	case 373:
		return migrationTableApplied(ctx, db, "deleted_form_versions", migration.sql)
	case 374:
		table, column, expected = "network_provisions", "awaiting_routing", "tinyint(1)"
	case 375:
		return migrationTableApplied(ctx, db, "pending_admin_emails", migration.sql)
	case 376:
		// MariaDB's MODIFY is repeatable. MySQL replaces a named check.
		if strings.Contains(migration.sql, "MODIFY COLUMN") {
			return false, nil
		}
		var check string
		err := db.QueryRowContext(ctx, `SELECT CHECK_CLAUSE FROM information_schema.check_constraints
            WHERE constraint_schema=DATABASE() AND constraint_name='video_companions_track_kind'`).Scan(&check)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if normalizedCheck(mysqlCatalogCheck(check)) != normalizedCheck("kind IN ('poster', 'subtitles', 'captions')") {
			return false, errors.New("unexpected definition of video_companions_track_kind")
		}
		return true, nil
	case 377:
		table, column, expected = "module_states", "data_lifecycle", "text"
	case 378:
		return migrationTableApplied(ctx, db, "publication_subscriptions", migration.sql)
	case 379:
		return migrationTableApplied(ctx, db, "feed_changes", migration.sql)
	case 381:
		table, column, expected = "consent_settings", "remember_until_change", "tinyint(1)"
	case 382:
		table, column, expected = "analytics_settings", "excluded_ips", "text"
	case 383:
		return migrationTableApplied(ctx, db, "site_announcements", migration.sql)
	case 384:
		return migrationTableApplied(ctx, db, "announcement_statistics", migration.sql)
	case 385:
		return migrationTableApplied(ctx, db, "analytics_announcement_days", migration.sql)
	case 386:
		return migrationTableApplied(ctx, db, "retained_article_routes", migration.sql)
	case 387:
		table, column, expected = "sign_in_limits", "account_digest", "binary(32)"
	case 388:
		table, column, expected = "site_operational_settings", "public_content_security_policy", "varchar(4096)"
	case 389:
		return migrationTableApplied(ctx, db, "external_redirects", migration.sql)
	case 390:
		return migrationTableApplied(ctx, db, "external_redirect_audit", migration.sql)
	case 391, 392:
		// MariaDB's MODIFY is repeatable. MySQL replaces a named check.
		if strings.Contains(migration.sql, "MODIFY COLUMN") {
			return false, nil
		}
		name := "public_featured_media_media_type"
		if version == 392 {
			name = "public_inline_media_media_type"
		}
		var check string
		err := db.QueryRowContext(ctx, `SELECT CHECK_CLAUSE FROM information_schema.check_constraints
			WHERE constraint_schema=DATABASE() AND constraint_name=?`, name).Scan(&check)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if normalizedCheck(mysqlCatalogCheck(check)) != normalizedCheck("media_type IN ('image/jpeg', 'image/webp', 'image/svg+xml')") {
			return false, fmt.Errorf("unexpected definition of %s", name)
		}
		return true, nil
	case 393:
		table, column, expected = "site_permalink_settings", "trailing_slash", "tinyint(1)"
	case 394:
		return migrationTableApplied(ctx, db, "gardens", migration.sql)
	case 395:
		return migrationTableApplied(ctx, db, "garden_former_addresses", migration.sql)
	case 396:
		return migrationTableApplied(ctx, db, "garden_types", migration.sql)
	case 401, 404, 405, 408, 409, 421, 424, 434, 436, 454, 455, 456, 464, 470, 474, 477, 480, 483, 489:
		return migrationAlterApplied(ctx, db, migration.sql, "")
	case 432, 433:
		return migrationGrantsApplied(ctx, db, version)
	case 450:
		return migrationReferenceDropped(ctx, db, "navigation_locations", "navigation_menus")
	case 451:
		return migrationReferenceDropped(ctx, db, "navigation_menu_targets", "navigation_menus")
	case 452:
		return migrationReferenceDropped(ctx, db, "navigation_menu_term_targets", "navigation_menus")
	case 462:
		return migrationReferenceDropped(ctx, db, "site_section_types", "site_sections")
	case 399:
		table, column, expected = "translation_groups", "garden_id", "binary(16)"
	case 402:
		table, column, expected = "content_items", "garden_id", "binary(16)"
	case 406:
		table, column, expected = "page_tree", "garden_id", "binary(16)"
	case 410:
		table, column, expected = "content_type_archives", "garden_id", "binary(16)"
	case 413:
		table, column, expected = "content_type_archive_redirects", "garden_id", "binary(16)"
	case 416:
		table, column, expected = "feed_changes", "garden_id", "binary(16)"
	case 419:
		table, column, expected = "taxonomy_terms", "garden_id", "binary(16)"
	case 422:
		table, column, expected = "taxonomy_localizations", "garden_id", "binary(16)"
	case 425:
		table, column, expected = "taxonomy_slug_claims", "garden_id", "binary(16)"
	case 428:
		return migrationTableApplied(ctx, db, "site_user_grants", migration.sql)
	case 429:
		return migrationTableApplied(ctx, db, "site_user_grant_gardens", migration.sql)
	case 430:
		return migrationTableApplied(ctx, db, "site_user_grant_locales", migration.sql)
	case 431:
		return migrationTableApplied(ctx, db, "site_user_grant_types", migration.sql)
	case 437:
		table, column, expected = "site_user_grant_changes", "before_grants", "text"
	case 438:
		table, column, expected = "site_user_grant_changes", "after_grants", "text"
	case 439:
		table, column, expected = "gardens", "layout_key", "varchar(64)"
	case 440:
		table, column, expected = "navigation_menus", "garden_id", "binary(16)"
	case 442:
		table, column, expected = "navigation_locations", "garden_id", "binary(16)"
	case 444:
		table, column, expected = "navigation_menu_targets", "garden_id", "binary(16)"
	case 446:
		table, column, expected = "navigation_menu_term_targets", "garden_id", "binary(16)"
	case 448:
		table, column, expected = "navigation_menu_audit", "garden_id", "binary(16)"
	case 458:
		table, column, expected = "site_sections", "garden_id", "binary(16)"
	case 460:
		table, column, expected = "site_section_types", "garden_id", "binary(16)"
	case 465:
		table, column, expected = "site_option_editions", "garden_id", "binary(16)"
	case 471:
		table, column, expected = "private_file_versions", "garden_id", "binary(16)"
	case 475:
		table, column, expected = "public_forms", "garden_id", "binary(16)"
	case 478:
		table, column, expected = "section_public_approvals", "garden_id", "binary(16)"
	case 481:
		table, column, expected = "navigation_menus", "public_api", "tinyint(1)"
	case 482:
		table, column, expected = "private_file_versions", "uploaded_by", "binary(16)"
	case 484:
		table, column, expected = "external_redirects", "target_garden_id", "binary(16)"
	case 485:
		table, column, expected = "external_redirect_audit", "target_garden_id", "binary(16)"
	case 486:
		table, column, expected = "download_packages", "garden_id", "binary(16)"
	case 490:
		return migrationTableApplied(ctx, db, "site_limits_settings", migration.sql)
	case 491, 492:
		if strings.Contains(migration.sql, "MODIFY COLUMN") {
			return false, nil
		}
		return migrationAlterApplied(ctx, db, migration.sql, "")
	case 493, 494, 495, 496, 497, 498, 499, 500:
		return false, nil
	case 502, 503:
		return migrationAlterApplied(ctx, db, migration.sql, "utf8mb4_bin")
	case 504:
		if strings.Contains(migration.sql, "MODIFY COLUMN") {
			return false, nil
		}
		return migrationAlterApplied(ctx, db, migration.sql, "")
	case 505:
		return migrationTableApplied(ctx, db, "site_totp_policy", migration.sql)
	case 501:
		return migrationTableApplied(ctx, db, "garden_theme_activations", migration.sql)
	default:
		return false, nil
	}
	var columnType, nullable, extra string
	var def sql.NullString
	err := db.QueryRowContext(ctx, `SELECT COLUMN_TYPE, IS_NULLABLE, COLUMN_DEFAULT, EXTRA
		FROM information_schema.columns WHERE table_schema=DATABASE()
		AND table_name=? AND column_name=?`, table, column).Scan(&columnType, &nullable, &def, &extra)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if version == 393 {
		if columnType != expected || nullable != "NO" || extra != "" || !def.Valid || def.String != "1" {
			return false, fmt.Errorf("unexpected definition of %s.%s; expected BOOLEAN NOT NULL DEFAULT TRUE", table, column)
		}
		return true, nil
	}
	if version == 370 || version == 374 || version == 381 || version == 481 {
		if columnType != expected || nullable != "NO" || extra != "" || !def.Valid || def.String != "0" {
			return false, fmt.Errorf("unexpected definition of %s.%s; expected BOOLEAN NOT NULL DEFAULT FALSE", table, column)
		}
		return true, nil
	}
	if version == 388 || version == 439 {
		if columnType != expected || nullable != "NO" || extra != "" || !def.Valid || (def.String != "" && def.String != "''") {
			return false, fmt.Errorf("unexpected definition of %s.%s; expected %s NOT NULL DEFAULT ''", table, column, strings.ToUpper(expected))
		}
		return true, nil
	}
	// MariaDB reports the SQL NULL default as the unquoted text NULL.
	if columnType != expected || nullable != "YES" || extra != "" || (def.Valid && def.String != "NULL") {
		return false, fmt.Errorf("unexpected definition of %s.%s; expected %s NULL DEFAULT NULL", table, column, strings.ToUpper(expected))
	}
	return true, nil
}

func sanitizeMigrationError(err error) string {
	if err == nil {
		return ""
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		if pg.Detail != "" {
			return fmt.Sprintf("postgres %s: %s (%s)", pg.Code, pg.Message, pg.Detail)
		}
		return fmt.Sprintf("postgres %s: %s", pg.Code, pg.Message)
	}
	var my *mysql.MySQLError
	if errors.As(err, &my) {
		return fmt.Sprintf("mysql %d: %s", my.Number, my.Message)
	}
	msg := err.Error()
	if len(msg) > 240 {
		msg = msg[:240]
	}
	return msg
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
	"-- require_no_oidc_grant_history":      {"site_user_grant_changes WRITE", "site_user_grant_changes WHERE actor_source<>'operator' OR actor_id IS NULL", "OIDC grant history requires a verified pre-update backup before downgrading"},
	"-- require_main_garden_downloads":      {"download_packages WRITE, gardens READ, content_items READ", "download_packages JOIN gardens ON gardens.site_id = download_packages.site_id AND gardens.garden_id = download_packages.garden_id WHERE gardens.main_slot IS NULL AND NOT EXISTS (SELECT 1 FROM content_items WHERE content_items.site_id = download_packages.site_id AND content_items.content_id = download_packages.content_id AND content_items.garden_id = download_packages.garden_id)", "revoke and recreate non-main garden downloads in the main garden before downgrading"},
	"-- require_legacy_reading_limits":      {"reading_settings WRITE", "reading_settings WHERE JSON_LENGTH(locales) > 32 OR posts_per_page > 100 OR feed_items > 100", "reduce reading_settings locales to 32 and posts_per_page/feed_items to 100 before downgrading"},
	"-- require_legacy_agent_lifetime_cap":  {"agent_settings WRITE", "agent_settings WHERE connection_lifetime_hours > 720", "reduce agent connection lifetime to 720 hours or less before downgrading"},
	"-- require_short_page_tree_ancestry":   {"page_tree WRITE", "page_tree WHERE OCTET_LENGTH(ancestry) > 400", "reduce page tree depth to fit within 400-byte ancestry before downgrading"},
	"-- require_no_garden_redirects":        {"external_redirects WRITE", "external_redirects WHERE target_garden_id IS NOT NULL", "replace redirect rules into other gardens before downgrading"},
	"-- require_no_garden_redirect_history": {"external_redirect_audit WRITE", "external_redirect_audit WHERE target_garden_id IS NOT NULL", "the history of redirect rules into other gardens requires a verified pre-update backup"},
	"-- require_no_announcement_days":       {"analytics_announcement_days WRITE", "analytics_announcement_days", "remove announcements with daily statistics before downgrading"},
	"-- require_no_announcement_statistics": {"announcement_statistics WRITE", "announcement_statistics", "remove announcements with statistics before downgrading"},
	"-- require_no_announcements":           {"site_announcements WRITE", "site_announcements WHERE items <> '[]'", "remove announcements before downgrading"},
	"-- require_no_excluded_analytics_ips":  {"analytics_settings WRITE", "analytics_settings WHERE excluded_ips IS NOT NULL AND excluded_ips <> ''", "clear excluded analytics IPs before downgrading"},
	"-- require_timed_consent":              {"consent_settings WRITE", "consent_settings WHERE remember_until_change", "switch to timed consent before downgrading"},
	"-- require_no_sealed_webhooks":         {"outbound_webhooks WRITE", "outbound_webhooks WHERE secret_hmac LIKE 'enc:v1:%' OR CHAR_LENGTH(secret_hmac)>128", "sealed webhooks require a verified pre-update backup"},
	"-- require_no_redirect_details":        {"audit_entries WRITE", "audit_entries WHERE redirect_details IS NOT NULL", "redirect audit details require a verified pre-update backup"},
	"-- require_no_review_reassignments":    {"editorial_reviews WRITE", "editorial_reviews WHERE version > CASE WHEN state='pending' THEN 1 ELSE 2 END", "reassigned reviews require a verified pre-update backup"},
	"-- require_no_download_archives":       {"download_package_files WRITE", "download_package_files WHERE archived", "restore archived download versions before downgrading"},
	"-- require_no_public_downloads":        {"download_packages WRITE", "download_packages WHERE public_version_id IS NOT NULL", "withdraw public download links before downgrading"},
	"-- require_no_public_download_audit":   {"download_audit WRITE", "download_audit WHERE public_version_id IS NOT NULL", "retained public download history requires a verified pre-update backup"},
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
	// Older binaries serve every rendition as a JPEG.
	"-- require_no_svg_featured_renditions":          {"public_featured_media WRITE", "public_featured_media WHERE media_type<>'image/jpeg'", "withdraw SVG cover renditions before downgrading"},
	"-- require_no_svg_inline_renditions":            {"public_inline_media WRITE", "public_inline_media WHERE media_type<>'image/jpeg'", "withdraw SVG inline renditions before downgrading"},
	"-- require_no_webp_featured_renditions":         {"public_featured_media WRITE", "public_featured_media WHERE media_type='image/webp'", "withdraw WebP cover renditions before downgrading"},
	"-- require_no_webp_inline_renditions":           {"public_inline_media WRITE", "public_inline_media WHERE media_type='image/webp'", "withdraw WebP inline renditions before downgrading"},
	"-- require_no_public_videos":                    {"public_video_media WRITE", "public_video_media", "withdraw public video playback before downgrading"},
	"-- require_no_video_companions":                 {"video_companions WRITE", "video_companions", "remove video posters and subtitles before downgrading"},
	"-- require_no_trailing_slash_or_address_codes":  {"site_permalink_settings WRITE, reading_settings READ", "(SELECT 1 FROM site_permalink_settings WHERE trailing_slash UNION ALL SELECT 1 FROM reading_settings WHERE CAST(locales AS CHAR) LIKE '%\"address_code\"%') AS t", "turn trailing slashes off and remove language address codes before downgrading"},
	"-- require_no_nonmain_gardens":                  {"gardens WRITE", "gardens WHERE main_slot IS NULL OR address <> '' OR state <> 'open'", "remove additional gardens before downgrading"},
	"-- require_no_garden_former_addresses":          {"garden_former_addresses WRITE", "garden_former_addresses", "remove garden former addresses before downgrading"},
	"-- require_no_garden_types":                     {"garden_types WRITE", "garden_types", "remove per-garden type limits before downgrading"},
	"-- require_single_garden_groups":                {"translation_groups WRITE, gardens READ", "translation_groups JOIN gardens ON gardens.site_id = translation_groups.site_id AND gardens.garden_id = translation_groups.garden_id WHERE gardens.main_slot IS NULL", "move or remove non-main garden articles before downgrading"},
	"-- require_no_subgarden_type_archives":          {"content_type_archives WRITE", "content_type_archives WHERE garden_id <> UNHEX('00000000000000000000000000000000')", "remove per-garden archive settings before downgrading"},
	"-- require_no_subgarden_archive_redirects":      {"content_type_archive_redirects WRITE", "content_type_archive_redirects WHERE garden_id <> UNHEX('00000000000000000000000000000000')", "remove per-garden archive redirects before downgrading"},
	"-- require_no_subgarden_feed_changes":           {"feed_changes WRITE", "feed_changes WHERE garden_id <> UNHEX('00000000000000000000000000000000')", "remove per-garden feed checkpoints before downgrading"},
	"-- require_no_subgarden_taxonomy_terms":         {"taxonomy_terms WRITE", "taxonomy_terms WHERE garden_id <> UNHEX('00000000000000000000000000000000')", "remove sub-garden taxonomy terms before downgrading"},
	"-- require_no_subgarden_taxonomy_localizations": {"taxonomy_localizations WRITE", "taxonomy_localizations WHERE garden_id <> UNHEX('00000000000000000000000000000000')", "remove sub-garden taxonomy localizations before downgrading"},
	"-- require_no_subgarden_taxonomy_slug_claims":   {"taxonomy_slug_claims WRITE", "taxonomy_slug_claims WHERE garden_id <> UNHEX('00000000000000000000000000000000')", "remove sub-garden taxonomy slug claims before downgrading"},
	"-- require_single_legacy_grant": {
		"",
		`site_users LEFT JOIN (SELECT site_id, user_id, COUNT(*) AS grant_count, MIN(ordinal) AS min_ord, MAX(ordinal) AS max_ord, SUM(CASE WHEN all_gardens AND all_types AND ends_at IS NULL THEN 1 ELSE 0 END) AS legacy_ok, SUM(CASE WHEN all_locales THEN 1 ELSE 0 END) AS all_loc_ok FROM site_user_grants GROUP BY site_id, user_id) AS gsum ON gsum.site_id = site_users.site_id AND gsum.user_id = site_users.user_id LEFT JOIN (SELECT site_id, user_id, COUNT(*) AS loc_count FROM site_user_grant_locales GROUP BY site_id, user_id) AS lsum ON lsum.site_id = site_users.site_id AND lsum.user_id = site_users.user_id WHERE site_users.erased_at IS NULL AND (COALESCE(gsum.grant_count, 0) <> 1 OR gsum.min_ord <> 0 OR gsum.max_ord <> 0 OR gsum.legacy_ok <> 1 OR (gsum.all_loc_ok = 1 AND COALESCE(lsum.loc_count, 0) <> 0) OR (gsum.all_loc_ok = 0 AND COALESCE(lsum.loc_count, 0) <> 1))`,
		"accounts with multiple grants, no grants, garden/type limits, multiple languages or end dates cannot be downgraded",
	},
	"-- require_no_garden_look":                            {"gardens WRITE", "gardens WHERE layout_key <> '' OR token_set <> '' OR navigation_mode <> '' OR menu_key <> ''", "remove per-garden look settings before downgrading"},
	"-- require_no_subgarden_navigation_menus":             {"navigation_menus WRITE", "navigation_menus WHERE garden_id <> UNHEX('00000000000000000000000000000000')", "remove sub-garden navigation menus before downgrading"},
	"-- require_no_subgarden_navigation_locations":         {"navigation_locations WRITE, navigation_menus READ", "navigation_locations WHERE garden_id <> UNHEX('00000000000000000000000000000000')", "remove sub-garden navigation locations before downgrading"},
	"-- require_no_subgarden_navigation_menu_targets":      {"navigation_menu_targets WRITE, navigation_menus READ, content_items READ", "navigation_menu_targets WHERE garden_id <> UNHEX('00000000000000000000000000000000')", "remove sub-garden navigation menu targets before downgrading"},
	"-- require_no_subgarden_navigation_menu_term_targets": {"navigation_menu_term_targets WRITE, navigation_menus READ, taxonomy_terms READ", "navigation_menu_term_targets WHERE garden_id <> UNHEX('00000000000000000000000000000000')", "remove sub-garden navigation menu term targets before downgrading"},
	"-- require_no_subgarden_navigation_menu_audit":        {"navigation_menu_audit WRITE", "navigation_menu_audit WHERE garden_id <> UNHEX('00000000000000000000000000000000')", "remove sub-garden navigation menu audit rows before downgrading"},
	"-- require_no_subgarden_site_sections":                {"site_sections WRITE, page_tree READ", "site_sections WHERE garden_id <> UNHEX('00000000000000000000000000000000')", "remove sub-garden site sections before downgrading"},
	"-- require_no_subgarden_site_section_types":           {"site_section_types WRITE, site_sections READ, content_types READ", "site_section_types WHERE garden_id <> UNHEX('00000000000000000000000000000000')", "remove sub-garden site section types before downgrading"},
	"-- require_no_subgarden_site_option_editions":         {"site_option_editions WRITE, site_option_pages READ", "site_option_editions WHERE garden_id <> UNHEX('00000000000000000000000000000000')", "remove sub-garden site option editions before downgrading"},
	"-- require_no_extended_role_capabilities":             {"site_roles WRITE", "site_roles WHERE capabilities > 65535", "remove view, own_content, review or trash capabilities from custom roles before downgrading"},
	"-- require_no_comment_role_capability":                {"site_roles WRITE", "site_roles WHERE capabilities > 1048575", "remove comment capability from custom roles before downgrading"},
	"-- require_no_new_builtin_roles":                      {"site_user_grants WRITE", "site_user_grants WHERE role IN ('viewer', 'author', 'reviewer', 'garden_admin')", "remove viewer, author, reviewer or garden_admin grants before downgrading"},
	"-- require_main_unshared_media":                       {"private_file_versions WRITE, gardens READ", "private_file_versions JOIN gardens ON gardens.site_id = private_file_versions.site_id AND gardens.garden_id = private_file_versions.garden_id WHERE private_file_versions.all_gardens OR gardens.main_slot IS NULL", "unshare media files and move non-main garden media files before downgrading"},
	"-- require_main_unshared_forms":                       {"public_forms WRITE, gardens READ", "public_forms JOIN gardens ON gardens.site_id = public_forms.site_id AND gardens.garden_id = public_forms.garden_id WHERE public_forms.all_gardens OR gardens.main_slot IS NULL", "unshare forms and move non-main garden forms before downgrading"},
	"-- require_main_unshared_sections":                    {"section_public_approvals WRITE, gardens READ", "section_public_approvals JOIN gardens ON gardens.site_id = section_public_approvals.site_id AND gardens.garden_id = section_public_approvals.garden_id WHERE section_public_approvals.all_gardens OR gardens.main_slot IS NULL", "unshare reusable sections and move non-main garden reusable sections before downgrading"},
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
	if spec, ok := strings.CutPrefix(strings.TrimSpace(marker), "-- drop_fk "); ok {
		parts := strings.Fields(spec)
		if len(parts) == 2 {
			return d.dropForeignKeyByReference(parts[0], parts[1])
		}
	}
	for _, statement := range splitMigrationStatements(script) {
		if err := d.Driver.Run(strings.NewReader(statement)); err != nil {
			return err
		}
	}
	return nil
}

// runGuardedDDL keeps the check and the DDL on one locked connection, so no writer can add a
// row between them. Pure DML guards (locks == "") run inside a serializable transaction so
// multi-table UPDATE statements avoid MySQL LOCK TABLES alias/FK restrictions across versions.
func (d mysqlMigrationDriver) runGuardedDDL(guard mysqlDowngradeGuard, ddl string) error {
	if guard.locks == "" {
		tx, err := d.db.BeginTx(d.ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
		if err != nil {
			return err
		}
		defer tx.Rollback()
		var used bool
		if err := tx.QueryRowContext(d.ctx, "SELECT EXISTS (SELECT 1 FROM "+guard.selection+")").Scan(&used); err != nil {
			return err
		}
		if used {
			return errors.New(guard.message)
		}
		if _, err := tx.ExecContext(d.ctx, ddl); err != nil {
			return err
		}
		return tx.Commit()
	}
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

func (d mysqlMigrationDriver) dropForeignKeyByReference(table, refTable string) error {
	rows, err := d.db.QueryContext(d.ctx, `SELECT DISTINCT CONSTRAINT_NAME
		FROM information_schema.KEY_COLUMN_USAGE
		WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME=? AND REFERENCED_TABLE_NAME=?`, table, refTable)
	if err != nil {
		return err
	}
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return err
		}
		names = append(names, name)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(names) == 0 {
		return fmt.Errorf("foreign key from %s to %s not found", table, refTable)
	}
	for _, name := range names {
		stmt := fmt.Sprintf("ALTER TABLE %s DROP FOREIGN KEY %s;", quoteMigrationIdentifier(table), quoteMigrationIdentifier(name))
		if _, err := d.db.ExecContext(d.ctx, stmt); err != nil {
			return err
		}
	}
	return nil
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
	if err := s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM storage_upgrades WHERE upgrade_key=? AND completed_at IS NOT NULL"), searchKeywordsUpgradeKey).Scan(&complete); err != nil {
		return errors.New("read keyword search upgrade journal failed; run migrate")
	}
	if complete != 1 {
		return errors.New("keyword search upgrade incomplete; run migrate offline before serving")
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
