package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/go-sql-driver/mysql"
)

// SHOW CREATE moves column checks to the end on MySQL and adds
// dialect-specific names; source checks can span several lines.
// Compare the full ordered columns and the set of keys and checks.
func migrationTableApplied(ctx context.Context, db *sql.DB, table, source string) (bool, error) {
	var name, ddl string
	err := db.QueryRowContext(ctx, "SHOW CREATE TABLE "+table).Scan(&name, &ddl)
	var absent *mysql.MySQLError
	if errors.As(err, &absent) && absent.Number == 1146 {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	want := mysqlTableShape(source)
	have := mysqlTableShape(ddl)
	if name != table || want == "" || have != want {
		return false, fmt.Errorf("unexpected definition of %s", table)
	}
	return true, nil
}

var quotedDefault = regexp.MustCompile(`default '(\d+)'`)

func mysqlTableShape(ddl string) string {
	_, body, ok := strings.Cut(ddl, "(")
	if !ok {
		return ""
	}
	body, options, ok := strings.Cut(body, "\n)")
	options = strings.ToLower(strings.TrimSpace(options))
	if !ok || !strings.HasPrefix(options, "engine=innodb") {
		return ""
	}
	// MySQL may repeat the table collation on each inherited VARCHAR.
	// Only remove the redundant annotation when the table declares it.
	binaryText := strings.Contains(options, "collate=utf8mb4_bin")
	var columns, constraints []string
	for _, line := range mysqlTableDefinitions(body) {
		line = strings.TrimSuffix(strings.TrimSpace(line), ",")
		if line == "" {
			continue
		}
		line = lowerSQLSyntax(line)
		if strings.HasPrefix(line, "index ") {
			line = "key " + strings.TrimPrefix(line, "index ")
		}
		if strings.HasPrefix(line, "constraint ") {
			_, line, _ = strings.Cut(strings.TrimPrefix(line, "constraint "), " ")
		}
		if i := strings.Index(line, "check ("); i >= 0 {
			check := strings.ReplaceAll(line[i+6:], "_ascii'", "'")
			constraints = append(constraints, "check "+normalizedCheck(check))
			line = strings.TrimSpace(line[:i])
		}
		if line == "" {
			continue
		}
		switch {
		case strings.HasPrefix(line, "primary key "), strings.HasPrefix(line, "foreign key "), strings.HasPrefix(line, "key "), strings.HasPrefix(line, "unique key "):
			// InnoDB adds the supporting index for the page-tree foreign key.
			if normalizedSQL(line) != "keytranslation_group_idtranslation_group_id" {
				constraints = append(constraints, strings.NewReplacer(", ", ",", " (", "(").Replace(strings.Join(strings.Fields(line), " ")))
			}
		default:
			if binaryText {
				line = strings.Replace(line, " collate utf8mb4_bin ", " ", 1)
			}
			line = strings.NewReplacer("bigint(20)", "bigint", "int(11)", "int", "smallint(6)", "smallint", " default null", "").Replace(line)
			// MySQL quotes a default number, and neither server prints the NULL of a nullable column.
			line = quotedDefault.ReplaceAllString(line, "default $1")
			if !strings.HasSuffix(line, " not null") {
				line = strings.TrimSuffix(line, " null")
			}
			columns = append(columns, strings.Join(strings.Fields(line), " "))
		}
	}
	slices.Sort(constraints)
	return strings.Join(append(columns, constraints...), "\n")
}

// mysqlTableDefinitions separates columns and constraints without splitting
// multiline checks, decimal types, or commas inside quoted defaults.
func mysqlTableDefinitions(body string) []string {
	var out []string
	start, depth := 0, 0
	var quote byte
	for i := 0; i < len(body); i++ {
		c := body[i]
		if quote != 0 {
			if c == '\\' {
				i++
				continue
			}
			if c == quote {
				if i+1 < len(body) && body[i+1] == quote {
					i++
				} else {
					quote = 0
				}
			}
			continue
		}
		switch c {
		case '\'', '"', '`':
			quote = c
		case '(':
			depth++
		case ')':
			depth--
			if depth < 0 {
				return nil
			}
		case ',':
			if depth == 0 {
				if strings.TrimSpace(body[start:i]) == "" {
					return nil
				}
				out = append(out, body[start:i])
				start = i + 1
			}
		}
	}
	if quote != 0 || depth != 0 || strings.TrimSpace(body[start:]) == "" {
		return nil
	}
	return append(out, body[start:])
}
