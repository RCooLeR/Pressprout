package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// migrationAlterApplied reports whether an ALTER TABLE or CREATE INDEX step is already in its table.
// The server commits such a statement as a whole. A table that has only a part of it was changed by
// something else, and the upgrade stops there.
func migrationAlterApplied(ctx context.Context, db *sql.DB, source, expectedCollation string) (bool, error) {
	table, want, replaced, err := alteredObjects(source)
	if err != nil {
		return false, err
	}
	var name, ddl string
	if err := db.QueryRowContext(ctx, "SHOW CREATE TABLE "+quoteMigrationIdentifier(table)).Scan(&name, &ddl); err != nil {
		return false, err
	}
	have, err := tableObjectsInCollation(ddl, expectedCollation)
	if err != nil {
		return false, fmt.Errorf("unexpected definition of %s: %w", table, err)
	}
	for object, definition := range want {
		if strings.HasPrefix(object, "column ") {
			want[object] = inheritedColumnDefinition(definition, expectedCollation)
		}
	}
	var open string
	done := 0
	for _, object := range slices.Sorted(maps.Keys(want)) {
		if have[object] == want[object] {
			done++
			continue
		}
		if have[object] != "" && want[object] != "" && !replaced[object] {
			return false, fmt.Errorf("unexpected definition of %s: %s", table, object)
		}
		if open == "" {
			open = object
		}
	}
	if done > 0 && open != "" {
		return false, fmt.Errorf("unexpected definition of %s: only a part of the step is there, %s is not", table, open)
	}
	return open == "", nil
}

// alteredObjects reads what one ALTER TABLE or CREATE INDEX statement leaves in its table. An object
// that the statement drops has no definition. Replaced objects may differ before the step.
func alteredObjects(source string) (table string, want map[string]string, replaced map[string]bool, err error) {
	statements := splitMigrationStatements(source)
	if len(statements) != 1 {
		return "", nil, nil, errors.New("expected one statement")
	}
	statement := strings.Join(strings.Fields(lowerSQLSyntax(strings.TrimSuffix(statements[0], ";"))), " ")
	want, replaced = map[string]string{}, map[string]bool{}
	if index, ok := strings.CutPrefix(statement, "create index "); ok {
		name, rest, _ := strings.Cut(index, " on ")
		table, columns, ok := strings.Cut(rest, " (")
		if !ok {
			return "", nil, nil, fmt.Errorf("cannot read %q", statement)
		}
		want["key "+name] = tableObjectDefinition("(" + columns)
		return table, want, replaced, nil
	}
	rest, ok := strings.CutPrefix(statement, "alter table ")
	table, rest, _ = strings.Cut(rest, " ")
	if !ok || rest == "" {
		return "", nil, nil, fmt.Errorf("cannot read %q", statement)
	}
	var dropped []string
	for _, clause := range splitTopLevel(rest) {
		action, object, _ := strings.Cut(clause, " ")
		switch action {
		case "add", "modify":
			name, definition := tableObject(strings.TrimPrefix(object, "column "))
			want[name], replaced[name] = definition, action == "modify"
		case "drop":
			kind, name, _ := strings.Cut(object, " ")
			switch kind {
			case "index":
				kind = "key"
			case "constraint":
				kind = "check"
			case "foreign":
				name = strings.TrimPrefix(name, "key ")
				kind = "foreign key"
			}
			dropped = append(dropped, kind+" "+name)
		default:
			return "", nil, nil, fmt.Errorf("cannot read %q", clause)
		}
	}
	for _, name := range dropped {
		if _, added := want[name]; !added {
			want[name] = ""
		}
		replaced[name] = true
	}
	return table, want, replaced, nil
}

// tableObjects maps every column, key and constraint in the output of SHOW CREATE TABLE to its
// definition.
func tableObjects(ddl string) map[string]string {
	_, body, _ := strings.Cut(ddl, "(")
	body, _, _ = strings.Cut(body, "\n)")
	objects := map[string]string{}
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSuffix(strings.TrimSpace(line), ",")
		if line == "" {
			continue
		}
		name, definition := tableObject(lowerSQLSyntax(line))
		objects[name] = definition
	}
	return objects
}

// tableObjectsInCollation checks the inherited text semantics before removing
// a redundant column annotation printed by MySQL.
func tableObjectsInCollation(ddl, expected string) (map[string]string, error) {
	objects := tableObjects(ddl)
	if expected == "" {
		return objects, nil
	}
	_, options, ok := strings.Cut(ddl, "\n)")
	syntax, _, _ := strings.Cut(strings.ToLower(options), "'")
	collation := tableCollation.FindStringSubmatch(syntax)
	if !ok || len(collation) != 2 || collation[1] != expected {
		return nil, fmt.Errorf("expected table collation %s", expected)
	}
	for object, definition := range objects {
		if strings.HasPrefix(object, "column ") {
			objects[object] = inheritedColumnDefinition(definition, expected)
		}
	}
	return objects, nil
}

func inheritedColumnDefinition(definition, collation string) string {
	if collation != "utf8mb4_bin" {
		return definition
	}
	// Qualifiers precede any quoted default; values retain their exact spelling.
	syntax, literal, quoted := strings.Cut(definition, "'")
	if strings.Contains(syntax, " character set ") {
		syntax = strings.Replace(syntax, " character set utf8mb4 collate utf8mb4_bin ", " ", 1)
	} else {
		syntax = strings.Replace(syntax, " collate utf8mb4_bin ", " ", 1)
	}
	if quoted {
		return syntax + "'" + literal
	}
	return syntax
}

// tableObject names one line of a table definition, such as "key articles_idx", and returns the
// rest of it in the form that both servers and the migration scripts agree on.
func tableObject(line string) (name, definition string) {
	if rest, ok := strings.CutPrefix(line, "constraint "); ok {
		name, rest, _ = strings.Cut(rest, " ")
		if check, ok := strings.CutPrefix(rest, "check "); ok {
			return "check " + name, normalizedCheck(tableCheck(check))
		}
		return "foreign key " + name, tableObjectDefinition(strings.TrimPrefix(rest, "foreign key "))
	}
	if rest, ok := strings.CutPrefix(line, "primary key "); ok {
		return "primary key", tableObjectDefinition(rest)
	}
	unique := ""
	if rest, ok := strings.CutPrefix(line, "unique "); ok {
		line, unique = rest, "unique "
	}
	for _, kind := range []string{"key ", "index "} {
		if rest, ok := strings.CutPrefix(line, kind); ok {
			name, columns, _ := strings.Cut(rest, " ")
			return "key " + name, unique + tableObjectDefinition(columns)
		}
	}
	name, definition, _ = strings.Cut(line, " ")
	return "column " + name, tableObjectDefinition(definition)
}

var (
	negatedColumn      = regexp.MustCompile(`(^|\(|\bor |\band )not (\w+)`)
	tableCollation     = regexp.MustCompile(`\bcollate\s*=\s*([a-z0-9_]+)`)
	byteLengthFunction = regexp.MustCompile(`'(?:''|\\.|[^'\\])*'|\blength\s*\(`)
	zeroColumn         = regexp.MustCompile(`\(0 = (\w+)\)`)
)

// tableCheck undoes how the servers print a check: MySQL names the character set of a text, and
// "NOT column" becomes (0 = column) on MySQL and column = 0 on MariaDB.
// MySQL also prints OCTET_LENGTH as its byte-length synonym LENGTH.
func tableCheck(check string) string {
	check = strings.NewReplacer("_ascii'", "'", "_latin1'", "'", "_utf8mb4'", "'").Replace(lowerSQLSyntax(check))
	check = byteLengthFunction.ReplaceAllStringFunc(check, func(token string) string {
		if strings.HasPrefix(token, "'") {
			return token
		}
		return "octet_length("
	})
	return zeroColumn.ReplaceAllString(negatedColumn.ReplaceAllString(check, "$1$2 = 0"), "$1 = 0")
}

func tableObjectDefinition(definition string) string {
	return strings.NewReplacer(", ", ",", " (", "(", "( ", "(", " )", ")").Replace(strings.Join(strings.Fields(definition), " "))
}

// splitTopLevel splits at the commas outside parentheses and quotes.
func splitTopLevel(list string) []string {
	var parts []string
	depth, start, quoted := 0, 0, false
	for i, r := range list {
		switch {
		case r == '\'':
			quoted = !quoted
		case quoted:
		case r == '(':
			depth++
		case r == ')':
			depth--
		case r == ',' && depth == 0:
			parts = append(parts, strings.TrimSpace(list[start:i]))
			start = i + 1
		}
	}
	return append(parts, strings.TrimSpace(list[start:]))
}

// migrationReferenceDropped reports whether the table has no foreign key to the other one any more.
func migrationReferenceDropped(ctx context.Context, db *sql.DB, table, referenced string) (bool, error) {
	var count int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM information_schema.KEY_COLUMN_USAGE
		WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME=? AND REFERENCED_TABLE_NAME=?`, table, referenced).Scan(&count)
	return err == nil && count == 0, err
}

// migrationGrantsApplied reports whether step 432 or 433 has copied the role or the language of every
// account. Each is one INSERT, so a table with only some of the rows did not come from the step.
func migrationGrantsApplied(ctx context.Context, db *sql.DB, version uint) (bool, error) {
	table, source := "site_user_grants", `SELECT u.site_id, u.user_id, g.user_id AS copied FROM site_users u
		LEFT JOIN site_user_grants g ON g.site_id=u.site_id AND g.user_id=u.user_id AND g.ordinal=0
			AND g.role <=> u.role AND g.custom_role <=> u.custom_role AND g.all_gardens AND g.all_types
			AND g.all_locales=(u.locale='') AND g.ends_at IS NULL
		WHERE u.erased_at IS NULL AND (u.role IS NOT NULL OR u.custom_role IS NOT NULL)`
	if version == 433 {
		table, source = "site_user_grant_locales", `SELECT u.site_id, u.user_id, l.user_id AS copied FROM site_users u
			LEFT JOIN site_user_grant_locales l ON l.site_id=u.site_id AND l.user_id=u.user_id AND l.ordinal=0 AND l.locale=u.locale
			WHERE u.erased_at IS NULL AND u.locale<>'' AND (u.role IS NOT NULL OR u.custom_role IS NOT NULL)`
	}
	var accounts, copied, rows int
	if err := db.QueryRowContext(ctx, "SELECT (SELECT COUNT(*) FROM ("+source+") a), (SELECT COUNT(copied) FROM ("+source+") c), (SELECT COUNT(*) FROM "+table+")").
		Scan(&accounts, &copied, &rows); err != nil {
		return false, err
	}
	if rows == 0 {
		return accounts == 0, nil
	}
	if copied != accounts || rows != accounts {
		return false, fmt.Errorf("unexpected rows in %s: %d of %d accounts copied, %d rows in all", table, copied, accounts, rows)
	}
	return true, nil
}
