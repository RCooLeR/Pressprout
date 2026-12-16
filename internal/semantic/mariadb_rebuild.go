package semantic

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"time"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Rebuild visits a complete scope. The writer stages changes outside the
// activation transaction, while readers continue to see the previous index.
func (i *MariaDBIndex) Rebuild(ctx context.Context, scope Scope, visit func(
	reuse func(storage.PublishedItem) (bool, error),
	put func(storage.PublishedItem, [][]float32) error,
) error) error {
	if !scope.valid() || visit == nil {
		return errIndexScope
	}
	conn, closeSession, err := i.lockedSession(ctx, strconv.FormatInt(scope.lockKey(), 16))
	if err != nil {
		return err
	}
	defer closeSession()
	if _, err := conn.ExecContext(ctx, `CREATE TEMPORARY TABLE semantic_manifest (
		content_id BINARY(16) NOT NULL PRIMARY KEY,
		revision BIGINT NOT NULL, generation BIGINT NOT NULL, field_policy_version BIGINT NOT NULL, reused BOOLEAN NOT NULL
	) ENGINE=InnoDB`); err != nil {
		return indexError(ctx, "could not prepare the MariaDB semantic index manifest")
	}
	if _, err := conn.ExecContext(ctx, `CREATE TEMPORARY TABLE semantic_stage (
		content_id BINARY(16) NOT NULL, revision BIGINT NOT NULL, generation BIGINT NOT NULL, field_policy_version BIGINT NOT NULL,
		ordinal INT NOT NULL, embedding VECTOR(`+strconv.Itoa(i.dimensions)+`) NOT NULL,
		PRIMARY KEY(content_id,ordinal)
	) ENGINE=InnoDB`); err != nil {
		return indexError(ctx, "could not prepare MariaDB semantic index staging")
	}
	build := mariaBuild{index: i, conn: conn, scope: scope}
	var failure error
	if err := visit(func(item storage.PublishedItem) (bool, error) {
		if failure != nil {
			return false, failure
		}
		retained, err := build.reuse(ctx, item)
		failure = err
		return retained, err
	}, func(item storage.PublishedItem, vectors [][]float32) error {
		if failure == nil {
			failure = build.put(ctx, item, vectors)
		}
		return failure
	}); err != nil {
		return err
	}
	if failure != nil {
		return failure
	}
	return build.activate(ctx)
}

type mariaBuild struct {
	index *MariaDBIndex
	conn  *sql.Conn
	scope Scope
}

func (b *mariaBuild) reuse(ctx context.Context, item storage.PublishedItem) (bool, error) {
	if !b.scope.accepts(item) {
		return false, errIndexItem
	}
	args := append(mariaScopeArgs(b.scope), item.ContentID[:], item.Revision, item.Generation, item.FieldPolicyVersion)
	result, err := b.conn.ExecContext(ctx, `
		INSERT INTO semantic_manifest (content_id,revision,generation,field_policy_version,reused)
		SELECT content_id,revision,generation,field_policy_version,TRUE FROM `+b.index.passages+`
		WHERE `+mariaScopeFilter+` AND content_id=? AND revision=? AND generation=? AND field_policy_version=? AND ordinal=0
	`, args...)
	if err != nil {
		return false, indexError(ctx, "could not reuse prior MariaDB semantic vectors")
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return false, indexError(ctx, "could not count prior MariaDB semantic vectors")
	}
	return rows == 1, nil
}

func (b *mariaBuild) put(ctx context.Context, item storage.PublishedItem, vectors [][]float32) error {
	if !b.scope.accepts(item) {
		return errIndexItem
	}
	if len(vectors) == 0 || len(vectors) > maxArticlePassages {
		return errIndexVector
	}
	if _, err := b.conn.ExecContext(ctx, `
		INSERT INTO semantic_manifest (content_id,revision,generation,field_policy_version,reused) VALUES (?,?,?,?,FALSE)
	`, item.ContentID[:], item.Revision, item.Generation, item.FieldPolicyVersion); err != nil {
		return indexError(ctx, "could not reserve a MariaDB semantic index article")
	}
	insert := "INSERT INTO semantic_stage (content_id,revision,generation,field_policy_version,ordinal,embedding) VALUES "
	for start := 0; start < len(vectors); start += insertBatchSize {
		end := min(start+insertBatchSize, len(vectors))
		args := make([]any, 0, 6*(end-start))
		for ordinal := start; ordinal < end; ordinal++ {
			if len(vectors[ordinal]) != b.index.dimensions {
				return errIndexVector
			}
			encoded, err := mariaUnitVector(vectors[ordinal])
			if err != nil {
				return err
			}
			args = append(args, item.ContentID[:], item.Revision, item.Generation, item.FieldPolicyVersion, ordinal, encoded)
		}
		const posting = "(?,?,?,?,?,CAST(? AS BINARY))"
		values := strings.Repeat(posting+",", end-start-1) + posting
		if _, err := b.conn.ExecContext(ctx, insert+values, args...); err != nil {
			return indexError(ctx, "could not stage MariaDB semantic vectors")
		}
	}
	return nil
}

func (b *mariaBuild) activate(ctx context.Context) error {
	tx, err := b.conn.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return indexError(ctx, "could not begin MariaDB semantic index activation")
	}
	defer tx.Rollback()
	args := mariaScopeArgs(b.scope)
	// Existing editions listed in the manifest are left physically untouched.
	if _, err := tx.ExecContext(ctx, `
		DELETE prior FROM `+b.index.passages+` AS prior
		LEFT JOIN semantic_manifest AS selected ON selected.content_id=prior.content_id
			AND selected.revision=prior.revision AND selected.generation=prior.generation AND selected.field_policy_version=prior.field_policy_version AND selected.reused
		WHERE prior.site_id=? AND prior.host_id=? AND prior.epoch=? AND prior.locale=? AND prior.profile=?
			AND selected.content_id IS NULL
	`, args...); err != nil {
		return indexError(ctx, "could not retire the old MariaDB semantic index scope")
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO `+b.index.passages+` (site_id,host_id,epoch,locale,profile,content_id,revision,generation,field_policy_version,ordinal,embedding)
		SELECT ?,?,?,?,?,content_id,revision,generation,field_policy_version,ordinal,embedding FROM semantic_stage
	`, args...); err != nil {
		return indexError(ctx, "could not activate the complete MariaDB semantic index")
	}
	// A successful empty build is ready. A future model or restore epoch
	// must complete its own build before seeking candidates.
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO `+b.index.active+` (site_id,host_id,epoch,locale,profile,completed_us)
 VALUES (?,?,?,?,?,?) ON DUPLICATE KEY UPDATE completed_us=VALUES(completed_us)
 `, append(args, time.Now().UnixMicro())...); err != nil {
		return indexError(ctx, "could not record MariaDB semantic index activation")
	}
	if err := tx.Commit(); err != nil {
		return indexError(ctx, "could not commit the MariaDB semantic index")
	}
	return nil
}
