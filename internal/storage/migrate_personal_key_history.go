package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Old key tables left their exact operation CHECK unnamed. Discover only one
// owned expression under the existing migration lock, including restored names.
func personalKeyLegacyOperationConstraint(ctx context.Context, db *sql.DB, engine Engine, table string) (string, error) {
	var expected string
	switch table {
	case "site_api_key_operations":
		expected = "operation_idin'article','save'"
	case "site_api_key_events":
		expected = "operation_idin'','article','save','unsupported'"
	default:
		return "", ErrInvalid
	}
	query := "SELECT cc.CONSTRAINT_NAME,cc.CHECK_CLAUSE FROM information_schema.CHECK_CONSTRAINTS cc JOIN information_schema.TABLE_CONSTRAINTS tc ON tc.CONSTRAINT_SCHEMA=cc.CONSTRAINT_SCHEMA AND tc.CONSTRAINT_NAME=cc.CONSTRAINT_NAME WHERE tc.TABLE_SCHEMA=DATABASE() AND tc.TABLE_NAME=? AND tc.CONSTRAINT_TYPE='CHECK'"
	if engine == MariaDB {
		query += " AND cc.TABLE_NAME=tc.TABLE_NAME"
	}
	rows, err := db.QueryContext(ctx, query, table)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	found := ""
	count := 0
	for rows.Next() {
		count++
		if count > 32 {
			return "", errors.New("unexpected personal key constraint inventory")
		}
		var name, clause string
		if err := rows.Scan(&name, &clause); err != nil {
			return "", err
		}
		normalized := personalKeyLegacyOperationExpression(clause)
		if normalized != expected {
			continue
		}
		if found != "" || !personalKeyHistoryConstraintName(name) {
			return "", errors.New("ambiguous personal key operation constraint")
		}
		found = name
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if found == "" {
		return "", errors.New("missing owned personal key operation constraint")
	}
	return found, nil
}

// MySQL metadata escapes every string delimiter as \\', including charset
// literals. Recognize that complete spelling, never mixed or arbitrary SQL
// escapes. Preserve literal case, whitespace and punctuation for exact matching.
func personalKeyLegacyOperationExpression(clause string) string {
	delimiter := "'"
	if strings.Contains(clause, "\\") {
		delimiter = "\\'"
	}
	var normalized strings.Builder
	for len(clause) > 0 {
		for _, cast := range []string{"::character varying[]", "::text[]", "::character varying", "::text"} {
			if strings.HasPrefix(clause, cast) {
				clause = clause[len(cast):]
				break
			}
		}
		if clause == "" {
			break
		}
		for _, prefix := range []string{"_utf8mb4", "_utf8mb3", "_binary"} {
			if len(clause) >= len(prefix)+len(delimiter) && strings.EqualFold(clause[:len(prefix)], prefix) && strings.HasPrefix(clause[len(prefix):], delimiter) {
				clause = clause[len(prefix):]
				break
			}
		}
		if strings.HasPrefix(clause, delimiter) {
			clause = clause[len(delimiter):]
			end := strings.Index(clause, delimiter)
			if end < 0 || strings.ContainsAny(clause[:end], "'\\") {
				return ""
			}
			normalized.WriteByte('\'')
			normalized.WriteString(clause[:end])
			normalized.WriteByte('\'')
			clause = clause[end+len(delimiter):]
			continue
		}
		r, size := utf8.DecodeRuneInString(clause)
		clause = clause[size:]
		if r == '\'' || r == '\\' {
			return ""
		}
		if r != '(' && r != ')' && r != '"' && r != '`' && !unicode.IsSpace(r) {
			normalized.WriteRune(unicode.ToLower(r))
		}
	}
	return normalized.String()
}
func personalKeyHistoryConstraintName(name string) bool {
	if len(name) < 1 || len(name) > 64 {
		return false
	}
	for i, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || i > 0 && c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// MariaDB names original inline CHECKs after their column but cannot DROP them
// by that metadata name. Replacing the exact owned column definition removes
// that inline check; the same ALTER adds the new named table constraint.
func mariaPersonalKeyOperationRemoval(ctx context.Context, db *sql.DB, table, name string) (string, error) {
	return mariaOwnedKeyColumnRemoval(ctx, db, table, name, "operation_id", 16)
}

func mariaOwnedKeyColumnRemoval(ctx context.Context, db *sql.DB, table, name, column string, width int) (string, error) {
	if !(column == "operation_id" && width == 16 || column == "action" && width == 32) {
		return "", ErrInvalid
	}
	var level string
	if err := db.QueryRowContext(ctx, "SELECT `LEVEL` FROM information_schema.CHECK_CONSTRAINTS WHERE CONSTRAINT_SCHEMA=DATABASE() AND TABLE_NAME=? AND CONSTRAINT_NAME=?", table, name).Scan(&level); err != nil {
		return "", err
	}
	if level == "Table" {
		return "DROP CONSTRAINT " + quoteMigrationIdentifier(name), nil
	}
	if level != "Column" || name != column {
		return "", errors.New("unexpected personal key operation constraint level")
	}
	var columnType, nullable, extra, comment, generation string
	var defaultValue, charset, collation sql.NullString
	if err := db.QueryRowContext(ctx, "SELECT COLUMN_TYPE,IS_NULLABLE,COLUMN_DEFAULT,EXTRA,COLUMN_COMMENT,CHARACTER_SET_NAME,COLLATION_NAME,COALESCE(GENERATION_EXPRESSION,'') FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME=? AND COLUMN_NAME=?", table, column).Scan(&columnType, &nullable, &defaultValue, &extra, &comment, &charset, &collation, &generation); err != nil {
		return "", err
	}
	expectedType := "varbinary(16)"
	definition := "operation_id VARBINARY(16) NOT NULL"
	if column == "action" {
		expectedType = "varbinary(32)"
		definition = "action VARBINARY(32) NOT NULL"
	}
	if columnType != expectedType || nullable != "NO" || defaultValue.Valid || extra != "" || comment != "" || charset.Valid || collation.Valid || generation != "" {
		return "", errors.New("unexpected personal key operation column definition")
	}
	return "MODIFY COLUMN " + definition, nil
}
