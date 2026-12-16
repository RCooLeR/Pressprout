package semantic

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"math"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Scope isolates an index by serving host, locale, embedding profile and
// restore epoch. Ordinary installations use the zero epoch.
type Scope struct {
	SiteID, HostID, Epoch uuid.UUID
	Locale, Profile       string
}

type Index struct {
	pool   *pgxpool.Pool
	writer *pgx.ConnConfig
	closed atomic.Bool
}

const (
	maxDimensions      = 4096
	maxArticlePassages = 32_768 // Allows 8 MiB of text plus passage boundaries.
	maxNearest         = 100
	insertBatchSize    = 32

	indexScopeFilter = `site_id=$1 AND host_id=$2 AND epoch=$3 AND locale=$4 AND profile=$5`
	indexSchemaLock  = int64(0x70727373656d616e)
)

var (
	errIndexScope  = errors.New("invalid semantic index scope")
	errIndexItem   = errors.New("invalid published item for semantic index")
	errIndexVector = errors.New("invalid semantic embedding")
	errIndexSearch = errors.New("invalid semantic search bounds")
)

// OpenIndex parses a dedicated PostgreSQL DSN without connecting.
func OpenIndex(dsn string) (*Index, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, errors.New("missing secondary PostgreSQL vector index DSN")
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("invalid secondary PostgreSQL vector index DSN")
	}
	config.MinConns, config.MinIdleConns = 0, 0
	pool, err := pgxpool.NewWithConfig(context.Background(), config)
	if err != nil {
		return nil, errors.New("could not open secondary PostgreSQL vector index")
	}
	return &Index{pool: pool, writer: config.ConnConfig.Copy()}, nil
}

func (i *Index) Close() error {
	i.closed.Store(true)
	i.pool.Close()
	return nil
}

// Prepare creates only the index-owned schema. An operator must already have
// installed pgvector in public on the separate PostgreSQL database.
func (i *Index) Prepare(ctx context.Context) error {
	tx, err := i.pool.Begin(ctx)
	if err != nil {
		return indexError(ctx, "could not connect to the secondary PostgreSQL vector index")
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_catalog.pg_advisory_xact_lock($1)`, indexSchemaLock); err != nil {
		return indexError(ctx, "could not lock semantic index schema")
	}
	var vector, core bool
	err = tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT FROM pg_catalog.pg_extension e
			JOIN pg_catalog.pg_namespace n ON n.oid=e.extnamespace
			WHERE e.extname='vector' AND n.nspname='public'
		), pg_catalog.to_regclass('public.article_revisions') IS NOT NULL
	`).Scan(&vector, &core)
	if err != nil {
		return indexError(ctx, "could not inspect the secondary PostgreSQL vector database")
	}
	if core {
		return errors.New("the semantic index requires a separate PostgreSQL database from the core store")
	}
	if !vector {
		return errors.New("the secondary PostgreSQL database requires the vector extension in public")
	}
	if _, err := tx.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS pressprout_semantic`); err != nil {
		return indexError(ctx, "could not create the semantic index schema")
	}
	if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS pressprout_semantic.active_scopes (
		site_id uuid NOT NULL, host_id uuid NOT NULL, epoch uuid NOT NULL,
		locale text NOT NULL, profile text NOT NULL,
		PRIMARY KEY (site_id, host_id, epoch, locale, profile)
	)`); err != nil {
		return indexError(ctx, "could not prepare the semantic index activation records")
	}
	if _, err := tx.Exec(ctx, `ALTER TABLE pressprout_semantic.active_scopes ADD COLUMN IF NOT EXISTS completed_us BIGINT`); err != nil {
		return indexError(ctx, "could not prepare semantic build history")
	}
	if _, err := tx.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS pressprout_semantic.passages (
			site_id uuid NOT NULL, host_id uuid NOT NULL, epoch uuid NOT NULL,
			locale text NOT NULL, profile text NOT NULL, content_id uuid NOT NULL,
			revision bigint NOT NULL, generation bigint NOT NULL, ordinal integer NOT NULL,
			embedding public.vector NOT NULL,
			PRIMARY KEY (site_id,host_id,epoch,locale,profile,content_id,ordinal)
		)
	`); err != nil {
		return indexError(ctx, "could not prepare the semantic index table")
	}
	if _, err := tx.Exec(ctx, `ALTER TABLE pressprout_semantic.passages ADD COLUMN IF NOT EXISTS field_policy_version BIGINT NOT NULL DEFAULT 0`); err != nil {
		return indexError(ctx, "could not prepare semantic field-policy versioning")
	}
	if err := tx.Commit(ctx); err != nil {
		return indexError(ctx, "could not commit the semantic index schema")
	}
	return nil
}

func (scope Scope) valid() bool {
	locale, err := storage.CanonicalLocale(scope.Locale)
	return err == nil && locale == scope.Locale &&
		scope.SiteID != uuid.Nil && scope.HostID != uuid.Nil &&
		len(scope.Profile) > 0 && len(scope.Profile) <= 256 &&
		utf8.ValidString(scope.Profile) && !strings.ContainsRune(scope.Profile, 0)
}

func (scope Scope) arguments() []any {
	return []any{scope.SiteID, scope.HostID, scope.Epoch, scope.Locale, scope.Profile}
}

func (scope Scope) lockKey() int64 {
	data := make([]byte, 0, 49+len(scope.Locale)+len(scope.Profile))
	data = append(data, scope.SiteID[:]...)
	data = append(data, scope.HostID[:]...)
	data = append(data, scope.Epoch[:]...)
	data = append(data, scope.Locale...)
	data = append(data, 0)
	data = append(data, scope.Profile...)
	hash := sha256.Sum256(data)
	return int64(binary.BigEndian.Uint64(hash[:]))
}

func indexError(ctx context.Context, operation string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// SQL errors can contain connection details or rejected vector text.
	return errors.New(operation)
}

func (scope Scope) accepts(item storage.PublishedItem) bool {
	return item.ContentID != uuid.Nil && item.Revision > 0 && item.Generation > 0 && item.FieldPolicyVersion >= 0 &&
		item.SiteID == scope.SiteID && item.HostID == scope.HostID && item.Locale == scope.Locale
}

// Rebuild visits a complete scope. The visitor calls its arguments
// synchronously inside this call, with either successful reuse or one put
// for each included article. Returning an error keeps the old index intact.
func (i *Index) Rebuild(ctx context.Context, scope Scope, visit func(
	reuse func(storage.PublishedItem) (bool, error),
	put func(storage.PublishedItem, [][]float32) error,
) error) error {
	if !scope.valid() || visit == nil {
		return errIndexScope
	}
	if i.closed.Load() {
		return errors.New("the semantic index is closed")
	}
	// Own the writer session separately from the query pool. The session
	// lock and temporary stage disappear together, including on failure.
	conn, err := pgx.ConnectConfig(ctx, i.writer.Copy())
	if err != nil {
		return indexError(ctx, "could not connect to the secondary PostgreSQL vector index")
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		_ = conn.Close(cleanup)
	}()
	if _, err := conn.Exec(ctx, `SELECT pg_catalog.pg_advisory_lock($1)`, scope.lockKey()); err != nil {
		return indexError(ctx, "could not lock the semantic index scope")
	}
	if _, err := conn.Exec(ctx, `
		CREATE TEMP TABLE semantic_stage (
			content_id uuid NOT NULL, revision bigint NOT NULL, generation bigint NOT NULL, field_policy_version bigint NOT NULL,
			ordinal integer NOT NULL, embedding public.vector NOT NULL,
			PRIMARY KEY(content_id,ordinal)
		) ON COMMIT PRESERVE ROWS;
		CREATE TEMP TABLE semantic_manifest (
			content_id uuid PRIMARY KEY, revision bigint NOT NULL, generation bigint NOT NULL, field_policy_version bigint NOT NULL,
			reused boolean NOT NULL
		) ON COMMIT PRESERVE ROWS
	`); err != nil {
		return indexError(ctx, "could not prepare semantic index staging")
	}
	build := indexBuild{conn: conn, scope: scope}
	if err := visit(func(item storage.PublishedItem) (bool, error) {
		if build.failure != nil {
			return false, build.failure
		}
		reused, err := build.reuse(ctx, item)
		build.failure = err
		return reused, err
	}, func(item storage.PublishedItem, vectors [][]float32) error {
		if build.failure == nil {
			build.failure = build.put(ctx, item, vectors)
		}
		return build.failure
	}); err != nil {
		return err
	}
	if build.failure != nil {
		return build.failure
	}
	return build.activate(ctx)
}

type indexBuild struct {
	conn      *pgx.Conn
	scope     Scope
	dimension int
	failure   error
}

func (b *indexBuild) setDimension(dimension int) error {
	if dimension < 1 || dimension > maxDimensions || (b.dimension != 0 && dimension != b.dimension) {
		return errIndexVector
	}
	b.dimension = dimension
	return nil
}

func (b *indexBuild) reuse(ctx context.Context, item storage.PublishedItem) (bool, error) {
	if !b.scope.accepts(item) {
		return false, errIndexItem
	}
	var dimension int
	args := append(b.scope.arguments(), item.ContentID, item.Revision, item.Generation, item.FieldPolicyVersion)
	err := b.conn.QueryRow(ctx, `
		WITH candidate AS (
			SELECT content_id,revision,generation,field_policy_version,public.vector_dims(embedding) AS dimension
			FROM pressprout_semantic.passages
			WHERE `+indexScopeFilter+` AND content_id=$6 AND revision=$7 AND generation=$8 AND field_policy_version=$9 AND ordinal=0
		), retained AS (
			INSERT INTO pg_temp.semantic_manifest (content_id,revision,generation,field_policy_version,reused)
			SELECT content_id,revision,generation,field_policy_version,true FROM candidate
			RETURNING content_id
		)
		SELECT dimension FROM candidate JOIN retained USING (content_id)
	`, args...).Scan(&dimension)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, indexError(ctx, "could not reuse prior semantic vectors")
	}
	if err := b.setDimension(dimension); err != nil {
		return false, err
	}
	return true, nil
}

func (b *indexBuild) put(ctx context.Context, item storage.PublishedItem, vectors [][]float32) error {
	if !b.scope.accepts(item) {
		return errIndexItem
	}
	if len(vectors) == 0 || len(vectors) > maxArticlePassages {
		return errIndexVector
	}
	if _, err := b.conn.Exec(ctx, `
		INSERT INTO pg_temp.semantic_manifest (content_id,revision,generation,field_policy_version,reused) VALUES ($1,$2,$3,$4,false)
	`, item.ContentID, item.Revision, item.Generation, item.FieldPolicyVersion); err != nil {
		return indexError(ctx, "could not reserve a semantic index article")
	}
	formatted := make([]string, 0, insertBatchSize)
	for start := 0; start < len(vectors); start += insertBatchSize {
		formatted = formatted[:0]
		for _, vector := range vectors[start:min(start+insertBatchSize, len(vectors))] {
			if err := b.setDimension(len(vector)); err != nil {
				return err
			}
			literal, err := unitVector(vector)
			if err != nil {
				return err
			}
			formatted = append(formatted, literal)
		}
		if _, err := b.conn.Exec(ctx, `
			INSERT INTO pg_temp.semantic_stage (content_id,revision,generation,field_policy_version,ordinal,embedding)
			SELECT $1::uuid,$2::bigint,$3::bigint,$4::bigint,$5::integer+ordinality::integer-1,value::public.vector
			FROM unnest($6::text[]) WITH ORDINALITY AS batch(value,ordinality)
		`, item.ContentID, item.Revision, item.Generation, item.FieldPolicyVersion, start, formatted); err != nil {
			return indexError(ctx, "could not stage semantic vectors")
		}
	}
	return nil
}

func (b *indexBuild) activate(ctx context.Context) error {
	tx, err := b.conn.Begin(ctx)
	if err != nil {
		return indexError(ctx, "could not begin semantic index activation")
	}
	defer tx.Rollback(ctx)
	args := b.scope.arguments()
	// A retained edition is left physically untouched. Replacement and
	// removal happen in the same transaction as insertion of newly staged rows.
	if _, err := tx.Exec(ctx, `
		DELETE FROM pressprout_semantic.passages AS previous WHERE `+indexScopeFilter+`
		AND NOT EXISTS (
			SELECT FROM pg_temp.semantic_manifest AS selected
			WHERE selected.reused AND selected.content_id=previous.content_id
			AND selected.revision=previous.revision AND selected.generation=previous.generation AND selected.field_policy_version=previous.field_policy_version
		)
	`, args...); err != nil {
		return indexError(ctx, "could not retire the old semantic index scope")
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO pressprout_semantic.passages (site_id,host_id,epoch,locale,profile,content_id,revision,generation,field_policy_version,ordinal,embedding)
		SELECT $1::uuid,$2::uuid,$3::uuid,$4::text,$5::text,content_id,revision,generation,field_policy_version,ordinal,embedding
		FROM pg_temp.semantic_stage
	`, args...); err != nil {
		return indexError(ctx, "could not activate the complete semantic index")
	}
	// A completed empty locale is distinct from a restore or a model switch
	// whose new profile has never completed a build.
	if _, err := tx.Exec(ctx, `INSERT INTO pressprout_semantic.active_scopes (site_id,host_id,epoch,locale,profile,completed_us)
 VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT (site_id,host_id,epoch,locale,profile) DO UPDATE SET completed_us=EXCLUDED.completed_us`, append(args, time.Now().UnixMicro())...); err != nil {
		return indexError(ctx, "could not record semantic index activation")
	}
	if err := tx.Commit(ctx); err != nil {
		return indexError(ctx, "could not commit the semantic index")
	}
	return nil
}

func (i *Index) lastBuild(ctx context.Context, scope Scope) (int64, error) {
	var stamp int64
	err := i.pool.QueryRow(ctx, `SELECT COALESCE(completed_us,0) FROM pressprout_semantic.active_scopes WHERE `+indexScopeFilter, scope.arguments()...).Scan(&stamp)
	return stamp, err
}

// Ready lets a reader skip model inference before the first successful build,
// after restore, or when the secondary database is unreachable.
func (i *Index) Ready(ctx context.Context, scope Scope) (bool, error) {
	if !scope.valid() {
		return false, errIndexScope
	}
	var ready bool
	err := i.pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pressprout_semantic.active_scopes WHERE `+indexScopeFilter+`)`, scope.arguments()...).Scan(&ready)
	if err != nil {
		return false, indexError(ctx, "could not read semantic index activation")
	}
	return ready, nil
}

// Nearest returns only immutable article coordinates. The caller resolves
// these against the authoritative publication store before displaying them.
func (i *Index) Nearest(ctx context.Context, scope Scope, query []float32, limit int, maxDistance float64) ([]storage.PublishedItem, error) {
	if !scope.valid() {
		return nil, errIndexScope
	}
	if limit < 1 || limit > maxNearest || math.IsNaN(maxDistance) || maxDistance < 0 || maxDistance > 2 {
		return nil, errIndexSearch
	}
	literal, err := unitVector(query)
	if err != nil {
		return nil, err
	}
	args := append(scope.arguments(), literal, len(query), maxDistance, limit)
	// Keep the text-to-vector cast in an uncorrelated subquery so PostgreSQL
	// evaluates it once, including when reusing a generic prepared plan.
	rows, err := i.pool.Query(ctx, `
		SELECT content_id,revision,generation,field_policy_version FROM (
			SELECT content_id,revision,generation,field_policy_version,
				min(embedding OPERATOR(public.<=>) (SELECT $6::text::public.vector)) AS distance
			FROM pressprout_semantic.passages
			WHERE `+indexScopeFilter+` AND public.vector_dims(embedding)=$7
			GROUP BY content_id,revision,generation,field_policy_version
		) ranked
		WHERE distance <= $8
		ORDER BY distance,content_id
		LIMIT $9
	`, args...)
	if err != nil {
		return nil, indexError(ctx, "could not query the semantic index")
	}
	defer rows.Close()
	items := make([]storage.PublishedItem, 0, limit)
	for rows.Next() {
		var item storage.PublishedItem
		if err := rows.Scan(&item.ContentID, &item.Revision, &item.Generation, &item.FieldPolicyVersion); err != nil {
			return nil, indexError(ctx, "could not read semantic index candidates")
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		return nil, indexError(ctx, "could not read semantic index candidates")
	}
	return items, nil
}

func vectorNorm(vector []float32) (float64, error) {
	if len(vector) == 0 || len(vector) > maxDimensions {
		return 0, errIndexVector
	}
	var squared float64
	for _, value := range vector {
		n := float64(value)
		squared += n * n
	}
	if squared == 0 || math.IsInf(squared, 0) || math.IsNaN(squared) {
		return 0, errIndexVector
	}
	// Cosine is scale-invariant. Normalizing avoids overflow or underflow
	// in the database's float32 arithmetic for otherwise finite inputs.
	return math.Sqrt(squared), nil
}

func unitVector(vector []float32) (string, error) {
	norm, err := vectorNorm(vector)
	if err != nil {
		return "", err
	}
	literal := make([]byte, 0, 8*len(vector))
	literal = append(literal, '[')
	for n, value := range vector {
		if n > 0 {
			literal = append(literal, ',')
		}
		literal = strconv.AppendFloat(literal, float64(value)/norm, 'g', -1, 32)
	}
	return string(append(literal, ']')), nil
}
