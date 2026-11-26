package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
)

var scaleMySQLProfileCategories = [...]string{
	"field_insert", "field_delete", "field_update",
	"commit", "prepare", "execute",
	"field_insert", "field_delete", "field_update",
}

const (
	scaleMySQLCommit       = 3
	scaleMySQLPrepare      = 4
	scaleMySQLFirstHandler = 6
)

type scaleMySQLStatementTiming struct {
	count, picoseconds uint64
}

type scaleMySQLStatementTimings [len(scaleMySQLProfileCategories)]scaleMySQLStatementTiming

type scaleMySQLProfile struct {
	conn   *sql.Conn
	valid  bool
	reason string
	query  int
	reset  [len(scaleMySQLProfileCategories)]bool
	total  scaleMySQLStatementTimings
}

func newScaleMySQLProfile(t *testing.T, ctx context.Context, s *Store) *scaleMySQLProfile {
	t.Helper()
	profile := &scaleMySQLProfile{}
	if s.engine != MySQL || os.Getenv("PRESSPROUT_SCALE_MYSQL_PROFILE") != "1" {
		return profile
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		t.Logf("mysql publication profile unavailable reason=%s", scaleMySQLProfileError("connection", err))
		return profile
	}
	profile.conn = conn
	profile.valid = true
	return profile
}

func (p *scaleMySQLProfile) close() {
	if p.conn != nil {
		_ = p.conn.Close()
	}
}

// Digest summaries identify the projection operations. The thread summary
// includes prepared statement execution and excludes the observer itself.
// Both are scoped to the disposable fixture's database.
const scaleMySQLDigestSQL = `
	SELECT CASE
		WHEN DIGEST_TEXT REGEXP '^INSERT INTO published_field_values[[:space:](]' THEN 0
		WHEN DIGEST_TEXT REGEXP '^DELETE FROM published_field_values[[:space:]]' THEN 1
		WHEN DIGEST_TEXT REGEXP '^UPDATE published_field_values[[:space:]]' THEN 2
		END AS category, COUNT_STAR AS calls, SUM_TIMER_WAIT AS picoseconds
	FROM (
		SELECT REPLACE(DIGEST_TEXT, CHAR(96), '') AS DIGEST_TEXT, COUNT_STAR, SUM_TIMER_WAIT
		FROM performance_schema.events_statements_summary_by_digest
		WHERE SCHEMA_NAME = DATABASE()
	) AS fixture_digests`

const scaleMySQLThreadSQL = `
	SELECT CASE e.EVENT_NAME
		WHEN 'statement/sql/commit' THEN 3
		WHEN 'statement/com/Prepare' THEN 4
		WHEN 'statement/com/Execute' THEN 5
		END AS category,
		e.COUNT_STAR AS calls, e.SUM_TIMER_WAIT AS picoseconds
	FROM performance_schema.events_statements_summary_by_thread_by_event_name e
	JOIN performance_schema.threads t ON t.THREAD_ID = e.THREAD_ID
	WHERE t.PROCESSLIST_DB = DATABASE() AND t.PROCESSLIST_ID <> CONNECTION_ID()
		AND e.EVENT_NAME IN ('statement/sql/commit', 'statement/com/Prepare', 'statement/com/Execute')`

const scaleMySQLHandlerSQL = `
	SELECT 6 AS category, COUNT_INSERT AS calls, SUM_TIMER_INSERT AS picoseconds
	FROM performance_schema.table_io_waits_summary_by_table
	WHERE OBJECT_SCHEMA = DATABASE() AND OBJECT_NAME = 'published_field_values'
	UNION ALL
	SELECT 7, COUNT_DELETE, SUM_TIMER_DELETE
	FROM performance_schema.table_io_waits_summary_by_table
	WHERE OBJECT_SCHEMA = DATABASE() AND OBJECT_NAME = 'published_field_values'
	UNION ALL
	SELECT 8, COUNT_UPDATE, SUM_TIMER_UPDATE
	FROM performance_schema.table_io_waits_summary_by_table
	WHERE OBJECT_SCHEMA = DATABASE() AND OBJECT_NAME = 'published_field_values'`

const scaleMySQLProfilePrefix = "WITH classified AS ("
const scaleMySQLProfileSuffix = ") SELECT category, SUM(calls), SUM(picoseconds) FROM classified WHERE category IS NOT NULL GROUP BY category"
const scaleMySQLProfileUnion = " UNION ALL "

// A failed first read can indicate SELECT grants on only some of the summary
// tables. Keep handler measurements independently available in that case.
var scaleMySQLProfileQueries = [...]string{
	scaleMySQLProfilePrefix + scaleMySQLDigestSQL + scaleMySQLProfileUnion + scaleMySQLThreadSQL + scaleMySQLProfileUnion + scaleMySQLHandlerSQL + scaleMySQLProfileSuffix,
	scaleMySQLProfilePrefix + scaleMySQLThreadSQL + scaleMySQLProfileUnion + scaleMySQLHandlerSQL + scaleMySQLProfileSuffix,
	scaleMySQLProfilePrefix + scaleMySQLHandlerSQL + scaleMySQLProfileSuffix,
}

func (p *scaleMySQLProfile) snapshot(ctx context.Context) scaleMySQLStatementTimings {
	var timings scaleMySQLStatementTimings
	if !p.valid {
		return timings
	}
	probe, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	rows, err := p.conn.QueryContext(probe, scaleMySQLProfileQueries[p.query])
	for err != nil && p.query+1 < len(scaleMySQLProfileQueries) && p.total == (scaleMySQLStatementTimings{}) {
		p.reason = scaleMySQLProfileError("query", err)
		p.query++
		rows, err = p.conn.QueryContext(probe, scaleMySQLProfileQueries[p.query])
	}
	if err != nil {
		p.valid = false
		p.reason = scaleMySQLProfileError("query", err)
		return timings
	}
	defer rows.Close()
	for rows.Next() {
		var category int
		var timing scaleMySQLStatementTiming
		if err := rows.Scan(&category, &timing.count, &timing.picoseconds); err != nil || category < 0 || category >= len(timings) {
			p.valid = false
			p.reason = "invalid_counters"
			return timings
		}
		timings[category] = timing
	}
	if err := rows.Err(); err != nil {
		p.valid = false
		p.reason = scaleMySQLProfileError("rows", err)
	}
	return timings
}

func scaleMySQLProfileError(stage string, err error) string {
	var mysqlError *mysql.MySQLError
	if errors.As(err, &mysqlError) {
		return fmt.Sprintf("%s_mysql_%d", stage, mysqlError.Number)
	}
	return stage
}

func (p *scaleMySQLProfile) record(ctx context.Context, before scaleMySQLStatementTimings) {
	after := p.snapshot(ctx)
	if !p.valid {
		return
	}
	for category, now := range after {
		previous := before[category]
		if now.count < previous.count || now.picoseconds < previous.picoseconds {
			p.reset[category] = true
		}
		if !p.reset[category] {
			p.total[category].count += now.count - previous.count
			p.total[category].picoseconds += now.picoseconds - previous.picoseconds
		}
	}
}

func (p *scaleMySQLProfile) report(t *testing.T, mode string, samples int) {
	t.Helper()
	if p.conn == nil {
		return
	}
	if !p.valid {
		t.Logf("mysql publication profile unavailable mode=%s reason=%s", mode, p.reason)
		return
	}
	for category, timing := range p.total {
		if p.reset[category] || timing.count == 0 || timing.picoseconds == 0 || (category == scaleMySQLCommit && timing.count != uint64(samples)) {
			continue
		}
		source := "statement_digest"
		if category >= scaleMySQLCommit && category < scaleMySQLFirstHandler {
			source = "statement_thread"
		}
		if category >= scaleMySQLFirstHandler {
			source = "table_handler"
		}
		total := time.Duration(timing.picoseconds / 1000)
		t.Logf("mysql publication profile mode=%s source=%s category=%s publications=%d calls=%d server_total=%s server_avg_per_publication=%s",
			mode, source, scaleMySQLProfileCategories[category], samples, timing.count, total, total/time.Duration(samples))
	}
	t.Logf("mysql publication profile coverage mode=%s digest_inserts=%d handler_inserts=%d commits=%d prepares=%d reset_categories=%d",
		mode, p.total[0].count, p.total[scaleMySQLFirstHandler].count, p.total[scaleMySQLCommit].count, p.total[scaleMySQLPrepare].count, p.resetCount())
	if p.reason != "" {
		t.Logf("mysql publication profile reduced mode=%s reason=%s", mode, p.reason)
	}
}

func (p *scaleMySQLProfile) resetCount() int {
	count := 0
	for _, reset := range p.reset {
		if reset {
			count++
		}
	}
	return count
}
