package semantic

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/go-sql-driver/mysql"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// MariaDBIndex is a secondary index using MariaDB's native VECTOR type.
type MariaDBIndex struct {
	queries    *sql.DB
	connector  driver.Connector
	dimensions int
	passages   string
	active     string
	closed     atomic.Bool
}

const mariaScopeFilter = "site_id=? AND host_id=? AND epoch=? AND locale=? AND profile=?"

// OpenMariaDBIndex parses a dedicated MariaDB DSN without connecting.
func OpenMariaDBIndex(dsn string, dimensions int) (*MariaDBIndex, error) {
	if dimensions < 1 || dimensions > maxDimensions {
		return nil, errIndexVector
	}
	config, err := mysql.ParseDSN(dsn)
	if err != nil || strings.TrimSpace(dsn) == "" {
		return nil, errors.New("invalid secondary MariaDB vector index DSN")
	}
	switch strings.ToLower(config.DBName) {
	case "", "information_schema", "mysql", "performance_schema", "sys":
		return nil, errors.New("the secondary MariaDB vector index requires a dedicated database in its DSN")
	}
	connector, err := mysql.NewConnector(config)
	if err != nil {
		return nil, errors.New("invalid secondary MariaDB vector index DSN")
	}
	suffix := strconv.Itoa(dimensions)
	return &MariaDBIndex{
		queries: sql.OpenDB(connector), connector: connector,
		dimensions: dimensions,
		passages:   "pressprout_semantic_passages_" + suffix,
		active:     "pressprout_semantic_active_scopes_" + suffix,
	}, nil
}

func (i *MariaDBIndex) Close() error {
	i.closed.Store(true)
	return i.queries.Close()
}

// Prepare checks the actual server and creates only index-owned tables.
func (i *MariaDBIndex) Prepare(ctx context.Context) error {
	conn, closeSession, err := i.lockedSession(ctx, "schema")
	if err != nil {
		return err
	}
	defer closeSession()
	var version string
	var core bool
	err = conn.QueryRowContext(ctx, `SELECT VERSION(), EXISTS (
		SELECT 1 FROM information_schema.tables WHERE table_schema=DATABASE()
		AND table_name IN ('article_revisions','content_items','schema_migrations')
	)`).Scan(&version, &core)
	if err != nil {
		return indexError(ctx, "could not inspect the secondary MariaDB vector database")
	}
	if core {
		return errors.New("the semantic index requires a separate MariaDB database from the core store")
	}
	if !strings.Contains(strings.ToLower(version), "mariadb") {
		return errors.New("the secondary MariaDB vector index requires a MariaDB server with native VECTOR support")
	}
	probe := fmt.Sprintf(`CREATE TEMPORARY TABLE semantic_vector_probe (embedding VECTOR(%d) NOT NULL) ENGINE=InnoDB`, i.dimensions)
	if _, err := conn.ExecContext(ctx, probe); err != nil {
		return indexError(ctx, "could not create a native VECTOR table in the secondary MariaDB database")
	}
	var distance float64
	axis := make([]byte, 8)
	binary.LittleEndian.PutUint32(axis, math.Float32bits(1))
	if err := conn.QueryRowContext(ctx, `SELECT VEC_DISTANCE_COSINE(CAST(? AS BINARY),CAST(? AS BINARY))`, axis, axis).
		Scan(&distance); err != nil || distance != 0 {
		return indexError(ctx, "the secondary MariaDB database requires native VECTOR cosine distance")
	}
	const scopeColumns = `site_id BINARY(16) NOT NULL, host_id BINARY(16) NOT NULL, epoch BINARY(16) NOT NULL,
		locale VARBINARY(255) NOT NULL, profile VARBINARY(256) NOT NULL`
	if _, err := conn.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS `+i.active+` (`+scopeColumns+`,
		PRIMARY KEY(site_id,host_id,epoch,locale,profile)
	) ENGINE=InnoDB`); err != nil {
		return indexError(ctx, "could not prepare the MariaDB semantic index activation records")
	}
	if _, err := conn.ExecContext(ctx, "ALTER TABLE "+i.active+" ADD COLUMN IF NOT EXISTS completed_us BIGINT"); err != nil {
		return indexError(ctx, "could not prepare MariaDB semantic build history")
	}
	query := fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (%s,
		content_id BINARY(16) NOT NULL, revision BIGINT NOT NULL, generation BIGINT NOT NULL,
		ordinal INT NOT NULL, embedding VECTOR(%d) NOT NULL,
		PRIMARY KEY(site_id,host_id,epoch,locale,profile,content_id,ordinal)
	) ENGINE=InnoDB`, i.passages, scopeColumns, i.dimensions)
	if _, err := conn.ExecContext(ctx, query); err != nil {
		return indexError(ctx, "could not prepare the MariaDB semantic index table")
	}
	if _, err := conn.ExecContext(ctx, `ALTER TABLE `+i.passages+` ADD COLUMN IF NOT EXISTS field_policy_version BIGINT NOT NULL DEFAULT 0`); err != nil {
		return indexError(ctx, "could not prepare MariaDB semantic field-policy versioning")
	}
	return nil
}

func mariaScopeArgs(scope Scope) []any {
	return []any{scope.SiteID[:], scope.HostID[:], scope.Epoch[:], []byte(scope.Locale), []byte(scope.Profile)}
}

// Each build or schema preparation owns a physical session. Closing it
// releases the named lock and drops all temporary tables, even on cancellation.
func (i *MariaDBIndex) lockedSession(ctx context.Context, purpose string) (*sql.Conn, func(), error) {
	if i.closed.Load() {
		return nil, nil, errors.New("the semantic index is closed")
	}
	db := sql.OpenDB(i.connector)
	db.SetMaxIdleConns(0)
	conn, err := db.Conn(ctx)
	if err != nil {
		_ = db.Close()
		return nil, nil, indexError(ctx, "could not connect to the secondary MariaDB vector index")
	}
	closeSession := func() {
		_ = conn.Close()
		_ = db.Close()
	}
	var database string
	var caseMode int
	if err := conn.QueryRowContext(ctx, "SELECT DATABASE(),@@lower_case_table_names").Scan(&database, &caseMode); err != nil {
		closeSession()
		return nil, nil, indexError(ctx, "could not identify the MariaDB semantic database")
	}
	if caseMode != 0 {
		database = strings.ToLower(database)
	}
	lockHash := sha256.Sum256([]byte("pressprout.semantic\x00" + database + "\x00" + i.passages + "\x00" + purpose))
	lockName := hex.EncodeToString(lockHash[:])
	for {
		var acquired sql.NullInt64
		err := conn.QueryRowContext(ctx, "SELECT GET_LOCK(?,1)", lockName).Scan(&acquired)
		if err != nil || !acquired.Valid {
			closeSession()
			return nil, nil, indexError(ctx, "could not lock the MariaDB semantic index")
		}
		if acquired.Int64 == 1 {
			return conn, closeSession, nil
		}
	}
}

func (i *MariaDBIndex) lastBuild(ctx context.Context, scope Scope) (int64, error) {
	var stamp int64
	err := i.queries.QueryRowContext(ctx, "SELECT COALESCE(completed_us,0) FROM "+i.active+" WHERE "+mariaScopeFilter, mariaScopeArgs(scope)...).Scan(&stamp)
	return stamp, err
}

func (i *MariaDBIndex) Ready(ctx context.Context, scope Scope) (bool, error) {
	if !scope.valid() {
		return false, errIndexScope
	}
	var ready bool
	err := i.queries.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM "+i.active+" WHERE "+mariaScopeFilter+")",
		mariaScopeArgs(scope)...).Scan(&ready)
	if err != nil {
		return false, indexError(ctx, "could not read MariaDB semantic index activation")
	}
	return ready, nil
}

func (i *MariaDBIndex) Nearest(ctx context.Context, scope Scope, query []float32, limit int, maxDistance float64) ([]storage.PublishedItem, error) {
	if !scope.valid() {
		return nil, errIndexScope
	}
	if limit < 1 || limit > maxNearest || math.IsNaN(maxDistance) || maxDistance < 0 || maxDistance > 2 {
		return nil, errIndexSearch
	}
	if len(query) != i.dimensions {
		return nil, errIndexVector
	}
	vector, err := mariaUnitVector(query)
	if err != nil {
		return nil, err
	}
	args := append([]any{vector}, mariaScopeArgs(scope)...)
	args = append(args, maxDistance, limit)
	rows, err := i.queries.QueryContext(ctx, `
		SELECT content_id,revision,generation,field_policy_version FROM (
			SELECT content_id,revision,generation,field_policy_version,
				MIN(VEC_DISTANCE_COSINE(embedding,CAST(? AS BINARY))) AS distance
			FROM `+i.passages+` WHERE `+mariaScopeFilter+`
			GROUP BY content_id,revision,generation,field_policy_version
		) ranked
		WHERE distance <= ?
		ORDER BY distance,content_id
		LIMIT ?
	`, args...)
	if err != nil {
		return nil, indexError(ctx, "could not query the MariaDB semantic index")
	}
	defer rows.Close()
	items := make([]storage.PublishedItem, 0, limit)
	for rows.Next() {
		var item storage.PublishedItem
		if err := rows.Scan(&item.ContentID, &item.Revision, &item.Generation, &item.FieldPolicyVersion); err != nil {
			return nil, indexError(ctx, "could not read MariaDB semantic index candidates")
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		return nil, indexError(ctx, "could not read MariaDB semantic index candidates")
	}
	return items, nil
}

// MariaDB's native VECTOR input is packed little-endian float32, so exact
// distance scans do not have to parse a decimal vector for each passage.
func mariaUnitVector(vector []float32) ([]byte, error) {
	norm, err := vectorNorm(vector)
	if err != nil {
		return nil, err
	}
	encoded := make([]byte, 4*len(vector))
	for n, value := range vector {
		normalized := float32(float64(value) / norm)
		binary.LittleEndian.PutUint32(encoded[4*n:], math.Float32bits(normalized))
	}
	return encoded, nil
}
