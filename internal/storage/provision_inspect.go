package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

var sqlCasts = regexp.MustCompile(`::(?:character varying|timestamp with time zone|text|uuid|bigint|integer|numeric)(?:\([0-9,]+\))?`)
var binaryLiteral = regexp.MustCompile(`x'([0-9a-f]+)'`)

// MySQL exposes quoted literal delimiters escaped in CHECK_CLAUSE. This is
// catalog serialization, not an additional backslash in the SQL expression.
// Decode it only at the MySQL catalog boundary; never rewrite user values.
func mysqlCatalogCheck(v string) string { return strings.ReplaceAll(v, `\'`, `'`) }

func lowerSQLSyntax(v string) string {
	var b strings.Builder
	outside := func(part string) {
		part = strings.ToLower(part)
		part = sqlCasts.ReplaceAllString(part, "")
		part = strings.ReplaceAll(part, "_utf8mb4", "")
		part = strings.ReplaceAll(part, "`", "")
		part = strings.ReplaceAll(part, "\"", "")
		b.WriteString(part)
	}
	start := 0
	for i := 0; i < len(v); i++ {
		if v[i] != '\'' {
			continue
		}
		outside(v[start:i])
		end := i + 1
		for end < len(v) {
			if v[end] == '\'' {
				if end+1 < len(v) && v[end+1] == '\'' {
					end += 2
					continue
				}
				end++
				break
			}
			end++
		}
		b.WriteString(v[i:end])
		i = end - 1
		start = end
	}
	outside(v[start:])
	return b.String()
}

func normalizedSQL(v string) string {
	v = lowerSQLSyntax(v)
	v = binaryLiteral.ReplaceAllString(v, "0x$1")
	var b strings.Builder
	quoted := false
	for _, ch := range v {
		if ch == '\'' {
			quoted = !quoted
		}
		if !quoted && (unicode.IsSpace(ch) || ch == '(' || ch == ')') {
			continue
		}
		b.WriteRune(ch)
	}
	return b.String()
}

// Preserve boolean grouping while ignoring the redundant parentheses added by
// engine deparsers. Removing every parenthesis would accept changed checks.
func normalizedCheck(v string) string {
	v = lowerSQLSyntax(v)
	v = binaryLiteral.ReplaceAllString(v, "0x$1")
	v = strings.TrimSpace(v)
	for len(v) > 1 && v[0] == '(' {
		depth := 0
		quote := false
		end := -1
		for i, r := range v {
			if r == '\'' {
				quote = !quote
			}
			if quote {
				continue
			}
			if r == '(' {
				depth++
			}
			if r == ')' {
				depth--
				if depth == 0 {
					end = i
					break
				}
			}
		}
		if end != len(v)-1 {
			break
		}
		v = strings.TrimSpace(v[1 : len(v)-1])
	}
	for _, op := range []string{"or", "and"} {
		parts := []string{}
		depth := 0
		quote := false
		start := 0
		inBetween := false
		for i := 0; i < len(v); i++ {
			if v[i] == '\'' {
				quote = !quote
			}
			if quote {
				continue
			}
			if v[i] == '(' {
				depth++
			}
			if v[i] == ')' {
				depth--
			}
			if depth == 0 && op == "and" && i > 0 && i+7 < len(v) && v[i:i+7] == "between" && v[i-1] == ' ' && v[i+7] == ' ' {
				inBetween = true
				i += 6
				continue
			}
			if depth == 0 && i > 0 && i+len(op) < len(v) && v[i:i+len(op)] == op && v[i-1] == ' ' && v[i+len(op)] == ' ' {
				if op == "and" && inBetween {
					inBetween = false
					i += len(op) - 1
					continue
				}
				parts = append(parts, normalizedCheck(v[start:i]))
				start = i + len(op)
				i += len(op) - 1
			}
		}
		if len(parts) > 0 {
			parts = append(parts, normalizedCheck(v[start:]))
			// Flatten associative nested op[...] groups created by extra engine parentheses.
			flat := make([]string, 0, len(parts))
			prefix := op + "["
			for _, p := range parts {
				if strings.HasPrefix(p, prefix) && strings.HasSuffix(p, "]") {
					flat = append(flat, p[len(prefix):len(p)-1])
				} else {
					flat = append(flat, p)
				}
			}
			return prefix + strings.Join(flat, ",") + "]"
		}
	}
	return normalizedSQL(v)
}
func normalizedColumnType(v string) string {
	v = strings.ToLower(v)
	v = strings.ReplaceAll(v, "character varying", "varchar")
	v = strings.ReplaceAll(v, "numeric", "decimal")
	v = strings.ReplaceAll(v, "timestamp(6) with time zone", "timestamptz")
	v = strings.ReplaceAll(v, "timestamp with time zone", "timestamptz")
	v = strings.ReplaceAll(v, "tinyint(1)", "boolean")
	v = strings.ReplaceAll(v, "bigint(20)", "bigint")
	return strings.ReplaceAll(v, " ", "")
}
func (s *Store) inspectTable(ctx context.Context, c *sql.Conn, t provisionTable) (bool, error) {
	query := "SELECT column_name,column_type,is_nullable FROM information_schema.columns WHERE table_schema=DATABASE() AND table_name=? ORDER BY ordinal_position"
	if s.engine == PostgreSQL {
		query = "SELECT a.attname,pg_catalog.format_type(a.atttypid,a.atttypmod),CASE WHEN a.attnotnull THEN 'NO' ELSE 'YES' END FROM pg_catalog.pg_attribute a JOIN pg_catalog.pg_class t ON t.oid=a.attrelid JOIN pg_catalog.pg_namespace n ON n.oid=t.relnamespace WHERE n.nspname=current_schema() AND t.relname=? AND a.attnum>0 AND NOT a.attisdropped ORDER BY a.attnum"
	}
	rows, err := c.QueryContext(ctx, s.bind(query), t.name)
	if err != nil {
		return false, err
	}
	actual := []provisionColumn{}
	for rows.Next() {
		var col provisionColumn
		var nullable string
		if err = rows.Scan(&col.name, &col.sqlType, &nullable); err != nil {
			rows.Close()
			return false, err
		}
		col.nullable = nullable == "YES"
		actual = append(actual, col)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return false, err
	}
	if len(actual) == 0 {
		return false, nil
	}
	if s.engine != PostgreSQL {
		var engine, collation string
		if err = c.QueryRowContext(ctx, "SELECT engine,table_collation FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name=?", t.name).Scan(&engine, &collation); err != nil {
			return true, err
		}
		if !strings.EqualFold(engine, "InnoDB") || collation != "utf8mb4_bin" {
			return true, fmt.Errorf("schema drift: %s engine or encoding", t.name)
		}
	}
	if len(actual) != len(t.columns) {
		return true, fmt.Errorf("schema drift: %s column count", t.name)
	}
	for i, want := range t.columns {
		got := actual[i]
		if want.name != got.name || normalizedColumnType(want.sqlType) != normalizedColumnType(got.sqlType) || want.nullable != got.nullable {
			return true, fmt.Errorf("schema drift: %s.%s", t.name, want.name)
		}
	}
	for _, key := range t.keys {
		if err = s.inspectKey(ctx, c, t.name, key); err != nil {
			return true, err
		}
	}
	for name, want := range t.checks {
		var got string
		if s.engine == PostgreSQL {
			err = c.QueryRowContext(ctx, s.bind("SELECT pg_get_constraintdef(co.oid) FROM pg_constraint co JOIN pg_class t ON t.oid=co.conrelid JOIN pg_namespace n ON n.oid=t.relnamespace WHERE n.nspname=current_schema() AND t.relname=? AND co.conname=? AND co.contype='c' AND co.convalidated"), t.name, name).Scan(&got)
			got = strings.TrimPrefix(got, "CHECK ")
		} else {
			query := "SELECT cc.check_clause FROM information_schema.check_constraints cc JOIN information_schema.table_constraints tc ON cc.constraint_schema=tc.constraint_schema AND cc.constraint_name=tc.constraint_name WHERE tc.table_schema=DATABASE() AND tc.table_name=? AND tc.constraint_name=? AND tc.constraint_type='CHECK'"
			if s.engine == MySQL {
				query += " AND tc.enforced='YES'"
			}
			err = c.QueryRowContext(ctx, s.bind(query), t.name, name).Scan(&got)
		}
		if err != nil {
			return true, fmt.Errorf("inspect %s: %w", name, err)
		}
		if s.engine == MySQL {
			got = mysqlCatalogCheck(got)
		}
		if normalizedCheck(got) != normalizedCheck(want) {
			actual, expected := normalizedCheck(got), normalizedCheck(want)
			offset := 0
			for offset < len(actual) && offset < len(expected) && actual[offset] == expected[offset] {
				offset++
			}
			var actualByte, expectedByte byte
			if offset < len(actual) {
				actualByte = actual[offset]
			}
			if offset < len(expected) {
				expectedByte = expected[offset]
			}
			return true, fmt.Errorf("schema drift: check %s (normalized lengths %d/%d first differing offset %d bytes %02x/%02x)", name, len(actual), len(expected), offset, actualByte, expectedByte)
		}
	}
	return true, nil
}
func (s *Store) inspectKey(ctx context.Context, c *sql.Conn, table string, key provisionKey) error {
	if s.engine == PostgreSQL {
		var actual string
		err := c.QueryRowContext(ctx, s.bind("SELECT pg_get_constraintdef(co.oid) FROM pg_constraint co JOIN pg_class t ON t.oid=co.conrelid JOIN pg_namespace n ON n.oid=t.relnamespace WHERE n.nspname=current_schema() AND t.relname=? AND co.conname=? AND co.convalidated"), table, key.name).Scan(&actual)
		if err != nil {
			return fmt.Errorf("inspect %s: %w", key.name, err)
		}
		want := key.kind + " (" + strings.Join(key.columns, ",") + ")"
		if key.target != "" {
			want += " REFERENCES " + key.target + "(" + strings.Join(key.targetColumns, ",") + ")"
		}
		if normalizedSQL(want) != normalizedSQL(actual) {
			return fmt.Errorf("schema drift: key %s", key.name)
		}
		return nil
	}
	// MySQL names primary-key constraints PRIMARY regardless of the supplied symbol.
	name := key.name
	if key.kind == "PRIMARY KEY" {
		name = "PRIMARY"
	}
	rows, err := c.QueryContext(ctx, "SELECT k.column_name,k.referenced_table_name,k.referenced_column_name FROM information_schema.key_column_usage k JOIN information_schema.table_constraints t ON k.constraint_schema=t.constraint_schema AND k.table_name=t.table_name AND k.constraint_name=t.constraint_name WHERE k.table_schema=DATABASE() AND k.table_name=? AND k.constraint_name=? AND t.constraint_type=? ORDER BY k.ordinal_position", table, name, key.kind)
	if err != nil {
		return err
	}
	defer rows.Close()
	i := 0
	for rows.Next() {
		var column string
		var target, targetColumn sql.NullString
		if err = rows.Scan(&column, &target, &targetColumn); err != nil {
			return err
		}
		if i >= len(key.columns) || column != key.columns[i] || target.String != key.target {
			return fmt.Errorf("schema drift: key %s", key.name)
		}
		if key.target != "" && targetColumn.String != key.targetColumns[i] {
			return fmt.Errorf("schema drift: key %s", key.name)
		}
		i++
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if i != len(key.columns) {
		return fmt.Errorf("schema drift: missing key %s", key.name)
	}
	return nil
}
func (s *Store) inspectIndex(ctx context.Context, c *sql.Conn, table, name string, columns []string) (bool, error) {
	if s.engine == PostgreSQL {
		var actual string
		var valid, unique bool
		err := c.QueryRowContext(ctx, s.bind("SELECT replace(pg_get_indexdef(i.indexrelid),quote_ident(n.nspname)||'.',''),i.indisvalid,i.indisunique FROM pg_index i JOIN pg_class t ON t.oid=i.indrelid JOIN pg_namespace n ON n.oid=t.relnamespace JOIN pg_class x ON x.oid=i.indexrelid WHERE n.nspname=current_schema() AND t.relname=? AND x.relname=?"), table, name).Scan(&actual, &valid, &unique)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		want := "CREATE INDEX " + name + " ON " + table + " USING btree (" + strings.Join(columns, ",") + ")"
		if unique || normalizedSQL(want) != normalizedSQL(actual) {
			return true, fmt.Errorf("schema drift: index %s", name)
		}
		if !valid {
			return true, errInvalidProvisionIndex
		}
		return true, nil
	}
	visibility := "is_visible"
	if s.engine == MariaDB {
		visibility = "CASE WHEN ignored='NO' THEN 'YES' ELSE 'NO' END"
	}
	rows, err := c.QueryContext(ctx, "SELECT column_name,non_unique,sub_part,index_type,"+visibility+" FROM information_schema.statistics WHERE table_schema=DATABASE() AND table_name=? AND index_name=? ORDER BY seq_in_index", table, name)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	i := 0
	for rows.Next() {
		var col, kind, visible string
		var nonUnique int
		var prefix sql.NullInt64
		if err = rows.Scan(&col, &nonUnique, &prefix, &kind, &visible); err != nil {
			return true, err
		}
		if i >= len(columns) || col != columns[i] || nonUnique != 1 || prefix.Valid || kind != "BTREE" || visible != "YES" {
			return true, fmt.Errorf("schema drift: index %s", name)
		}
		i++
	}
	if err = rows.Err(); err != nil {
		return false, err
	}
	if i == 0 {
		return false, nil
	}
	if i != len(columns) {
		return true, fmt.Errorf("schema drift: index %s", name)
	}
	return true, nil
}
