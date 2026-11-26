package extension

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"regexp"
	"slices"
	"strings"
)

// ModuleMigrationPlan selects a registered module's ordered, upgrade-only DDL.
type ModuleMigrationPlan struct {
	ModuleID string
	Prefix   string
	Steps    []ModuleMigration
}

// ModuleMigration pins both database families together in one history entry.
// MariaDB uses the MySQL script.
type ModuleMigration struct {
	ID         string
	PostgreSQL string
	MySQL      string
	Digest     [32]byte
}

type ModuleMigrationTable struct {
	Name        string
	SQL         string
	Columns     []ModuleMigrationColumn
	PrimaryKey  []string
	ForeignKeys []ModuleMigrationForeignKey
	Checks      map[string]string
}

type ModuleMigrationColumn struct {
	Name, Type, Collation string
	Nullable              bool
}

type ModuleMigrationForeignKey struct {
	Name, Target           string
	Columns, TargetColumns []string
}

type ModuleMigrationCopy struct {
	Name, SQL, Consumer string
	Columns, Conflict   []string
}

type ModuleMigrationAddColumn struct {
	Name, SQL string
	Column    ModuleMigrationColumn
}

const placeholderPrefix = "{{prefix}}"

var (
	migrationIDPattern         = regexp.MustCompile(`^[0-9]{3}-[a-z0-9]+(?:-[a-z0-9]+)*$`)
	migrationNamePattern       = regexp.MustCompile(`^[a-z][a-z0-9_]{0,24}$`)
	migrationCreatePattern     = regexp.MustCompile(`(?is)^CREATE\s+TABLE\s+IF\s+NOT\s+EXISTS\s+\{\{prefix\}\}([a-z][a-z0-9_]{0,24})\s*\((.*)\)\s*(.*?)\s*;$`)
	migrationPrimaryKeyPattern = regexp.MustCompile(`(?i)^PRIMARY\s+KEY\s*\(([a-z0-9_,\s]+)\)$`)
	migrationTypePattern       = regexp.MustCompile(`(?i)^(bigint|boolean|text|date|varchar\([0-9]{1,4}\)|decimal\([0-9]{1,2},[0-9]{1,2}\))$`)
	migrationPGTypePattern     = regexp.MustCompile(`(?i)^(uuid|bytea|jsonb?|timestamptz)$`)
	migrationMYTypePattern     = regexp.MustCompile(`(?i)^(mediumtext|longtext|datetime(?:\(6\))?|(?:var)?binary\([0-9]{1,4}\))$`)
	migrationForeignKeyPattern = regexp.MustCompile(`(?i)^CONSTRAINT\s+\{\{prefix\}\}([a-z0-9_]+)\s+FOREIGN\s+KEY\s*\(([a-z0-9_,\s]+)\)\s+REFERENCES\s+(content_items)\s*\(([a-z0-9_,\s]+)\)$`)
	migrationCheckPattern      = regexp.MustCompile(`(?i)^CONSTRAINT\s+\{\{prefix\}\}([a-z0-9_]+)\s+CHECK\s*\(([a-z0-9_]+\s*(?:>|>=|=|<|<=)\s*[0-9]+)\)$`)
	migrationCopyPattern       = regexp.MustCompile(`(?is)^INSERT\s+INTO\s+\{\{prefix\}\}([a-z0-9_]+)\s*\(([a-z0-9_,\s]+)\)\s+SELECT\s+([a-z0-9_,\s]+)\s+FROM\s+module_projections\s+WHERE\s+consumer\s*=\s*'([a-z0-9.-]+)'\s+(.*?)\s*;$`)
	migrationPGConflict        = regexp.MustCompile(`(?i)^ON\s+CONFLICT\s*\(([a-z0-9_,\s]+)\)\s+DO\s+NOTHING$`)
	migrationMYConflict        = regexp.MustCompile(`(?i)^ON\s+DUPLICATE\s+KEY\s+UPDATE\s+([a-z0-9_]+)\s*=\s*\{\{prefix\}\}([a-z0-9_]+)\.([a-z0-9_]+)$`)
	migrationAddColumnPattern  = regexp.MustCompile(`(?is)^ALTER\s+TABLE\s+\{\{prefix\}\}([a-z0-9_]+)\s+ADD\s+COLUMN\s+(.+?)\s*;$`)
)

// ModuleStoragePrefix allocates stable SQL names independently of a module's
// package version and cannot collide with core or editorial table names.
func ModuleStoragePrefix(moduleID string) string {
	sum := sha256.Sum256([]byte(moduleID))
	return "m_" + hex.EncodeToString(sum[:12]) + "_"
}

// MigrationPlans returns independent declarations in registry dependency order.
func (r *Registry) MigrationPlans() []ModuleMigrationPlan {
	plans := slices.Clone(r.migrations)
	for i := range plans {
		plans[i].Steps = slices.Clone(plans[i].Steps)
	}
	return plans
}

func readModuleMigrations(files fs.FS, manifest Manifest) (ModuleMigrationPlan, error) {
	var plan ModuleMigrationPlan
	if len(manifest.Migrations) == 0 {
		return plan, nil
	}
	if !slices.Contains(manifest.Capabilities, ModuleStorage) || len(manifest.Migrations) > 32 {
		return plan, errors.New("migrations require module.storage and allow up to 32 ordered steps")
	}
	plan.ModuleID, plan.Prefix = manifest.ID, ModuleStoragePrefix(manifest.ID)
	for i, id := range manifest.Migrations {
		if !validMigrationID(id, i+1) {
			return ModuleMigrationPlan{}, errors.New("migration IDs must use consecutive numbered names starting at 001")
		}
		pg, err := readModuleScript(files, id, "postgres")
		if err != nil {
			return ModuleMigrationPlan{}, err
		}
		my, err := readModuleScript(files, id, "mysql")
		if err != nil {
			return ModuleMigrationPlan{}, err
		}
		plan.Steps = append(plan.Steps, ModuleMigration{ID: id, PostgreSQL: pg, MySQL: my, Digest: moduleMigrationDigest(id, pg, my)})
	}
	return plan, plan.Validate()
}

func validMigrationID(id string, position int) bool {
	return len(id) <= 64 && migrationIDPattern.MatchString(id) && strings.HasPrefix(id, fmt.Sprintf("%03d-", position))
}

func readModuleScript(files fs.FS, step, family string) (string, error) {
	const limit = 64 << 10
	file, err := files.Open("migrations/" + step + "/" + family + ".sql")
	if err != nil {
		return "", fmt.Errorf("migration %s requires a %s script", step, family)
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || len(raw) > limit {
		return "", fmt.Errorf("migration %s cannot read %s script within 64 KiB", step, family)
	}
	return strings.TrimSpace(strings.ReplaceAll(string(raw), "\r\n", "\n")), nil
}

func moduleMigrationDigest(step, postgres, mysql string) [32]byte {
	return sha256.Sum256([]byte(step + "\x00" + postgres + "\x00" + mysql))
}

// ValidateHistory checks the identifiers and expected fingerprints used in
// journal reads. Registry construction has already verified the script bytes.
func (p ModuleMigrationPlan) ValidateHistory() error {
	if !namePattern.MatchString(p.ModuleID) || strings.HasPrefix(p.ModuleID, "core.") ||
		len(p.ModuleID) > 48 || p.Prefix != ModuleStoragePrefix(p.ModuleID) || len(p.Steps) == 0 || len(p.Steps) > 32 {
		return errors.New("invalid module migration plan")
	}
	for i, step := range p.Steps {
		if !validMigrationID(step.ID, i+1) || step.Digest == ([32]byte{}) {
			return errors.New("invalid module migration sequence or digest")
		}
	}
	return nil
}

// Validate checks an externally handed-off plan before any database changes.
func (p ModuleMigrationPlan) Validate() error {
	if err := p.ValidateHistory(); err != nil {
		return err
	}
	tables := map[string]ModuleMigrationTable{}
	for _, step := range p.Steps {
		if step.Digest != moduleMigrationDigest(step.ID, step.PostgreSQL, step.MySQL) {
			return fmt.Errorf("migration %s script digest differs from its declaration", step.ID)
		}
		if step.IsCopy() {
			pg, err := step.Copy(p.Prefix, true)
			if err != nil {
				return fmt.Errorf("migration %s PostgreSQL: %w", step.ID, err)
			}
			my, err := step.Copy(p.Prefix, false)
			if err != nil {
				return fmt.Errorf("migration %s MySQL family: %w", step.ID, err)
			}
			table, ok := tables[pg.Name]
			var columns []string
			for _, column := range table.Columns {
				columns = append(columns, column.Name)
			}
			if !ok || my.Name != pg.Name || my.Consumer != pg.Consumer || !strings.HasPrefix(pg.Consumer, p.ModuleID+".") ||
				!slices.Equal(pg.Conflict, table.PrimaryKey) || !slices.Equal(pg.Columns, columns) ||
				!slices.Equal(pg.Columns, my.Columns) || !slices.Contains(table.PrimaryKey, my.Conflict[0]) {
				return fmt.Errorf("migration %s must copy this module's legacy projections into its declared table", step.ID)
			}
			continue
		}
		if step.IsAddColumn() {
			pg, err := step.AddColumn(p.Prefix, true)
			if err != nil {
				return fmt.Errorf("migration %s PostgreSQL: %w", step.ID, err)
			}
			my, err := step.AddColumn(p.Prefix, false)
			if err != nil {
				return fmt.Errorf("migration %s MySQL family: %w", step.ID, err)
			}
			table, ok := tables[pg.Name]
			if !ok || pg.Name != my.Name || pg.Column.Name != my.Column.Name || len(table.Columns) >= 32 ||
				slices.ContainsFunc(table.Columns, func(column ModuleMigrationColumn) bool { return column.Name == pg.Column.Name }) {
				return fmt.Errorf("migration %s must add one matching new column to an owned table", step.ID)
			}
			table.Columns = append(table.Columns, pg.Column)
			tables[pg.Name] = table
			continue
		}
		pg, err := step.Table(p.Prefix, true)
		if err != nil {
			return fmt.Errorf("migration %s PostgreSQL: %w", step.ID, err)
		}
		my, err := step.Table(p.Prefix, false)
		if err != nil {
			return fmt.Errorf("migration %s MySQL family: %w", step.ID, err)
		}
		if _, exists := tables[pg.Name]; pg.Name != my.Name || exists || !slices.Equal(pg.PrimaryKey, my.PrimaryKey) || len(pg.Columns) != len(my.Columns) {
			return fmt.Errorf("migration %s must create one new matching table on both families", step.ID)
		}
		for i, column := range pg.Columns {
			if column.Name != my.Columns[i].Name || column.Nullable != my.Columns[i].Nullable {
				return fmt.Errorf("migration %s columns differ across families", step.ID)
			}
		}
		tables[pg.Name] = pg
	}
	return nil
}

// Table parses the supported repeatable DDL and derives its catalog checks.
func (m ModuleMigration) Table(prefix string, postgres bool) (ModuleMigrationTable, error) {
	var table ModuleMigrationTable
	script := m.MySQL
	if postgres {
		script = m.PostgreSQL
	}
	header := migrationCreatePattern.FindStringSubmatch(script)
	if len(script) > 64<<10 || len(header) == 0 || strings.Count(script, ";") != 1 || strings.IndexByte(script, 0) >= 0 ||
		!migrationNamePattern.MatchString(header[1]) || header[1] == "schema_migrations" {
		return table, errors.New("expected one prefixed CREATE TABLE IF NOT EXISTS statement")
	}
	engine := strings.ToLower(strings.Join(strings.Fields(header[3]), " "))
	if (postgres && engine != "") || (!postgres && engine != "engine=innodb default character set utf8mb4 collate utf8mb4_bin") {
		return table, errors.New("incorrect table options for migration engine")
	}
	table.Name = prefix + header[1]
	parts, err := splitModuleTableParts(header[2])
	if err != nil {
		return table, err
	}
	columns, constraints := make(map[string]bool), make(map[string]bool)
	table.Checks = make(map[string]string)
	for _, part := range parts {
		if match := migrationForeignKeyPattern.FindStringSubmatch(part); len(match) != 0 {
			name := prefix + match[1]
			child, parent := moduleColumnList(match[2]), moduleColumnList(match[4])
			if !migrationNamePattern.MatchString(match[1]) || constraints[name] || len(child) != len(parent) {
				return table, errors.New("invalid module foreign key")
			}
			for _, column := range child {
				if _, exists := columns[column]; !exists {
					return table, errors.New("foreign key must use declared columns")
				}
			}
			constraints[name] = true
			table.ForeignKeys = append(table.ForeignKeys, ModuleMigrationForeignKey{name, match[3], child, parent})
			continue
		}
		if match := migrationCheckPattern.FindStringSubmatch(part); len(match) != 0 {
			name := prefix + match[1]
			if !migrationNamePattern.MatchString(match[1]) || constraints[name] {
				return table, errors.New("invalid module check constraint")
			}
			constraints[name] = true
			table.Checks[name] = match[2]
			continue
		}
		if match := migrationPrimaryKeyPattern.FindStringSubmatch(part); len(match) != 0 {
			if table.PrimaryKey != nil {
				return table, errors.New("repeated primary key")
			}
			for _, column := range strings.Split(match[1], ",") {
				column = strings.TrimSpace(column)
				if nullable, ok := columns[column]; !ok || nullable || slices.Contains(table.PrimaryKey, column) {
					return table, errors.New("primary key must use declared, distinct, non-null columns")
				}
				table.PrimaryKey = append(table.PrimaryKey, column)
			}
			continue
		}
		column, err := moduleMigrationColumn(part, postgres)
		if err != nil || table.PrimaryKey != nil {
			return table, errors.New("unsupported module column definition")
		}
		if _, exists := columns[column.Name]; exists {
			return table, errors.New("repeated module column")
		}
		columns[column.Name] = column.Nullable
		table.Columns = append(table.Columns, column)
	}
	if len(table.PrimaryKey) == 0 || len(table.Columns) > 32 {
		return table, errors.New("module table requires a primary key and at most 32 columns")
	}
	table.SQL = strings.ReplaceAll(script, placeholderPrefix, prefix)
	return table, nil
}

func moduleMigrationColumn(part string, postgres bool) (ModuleMigrationColumn, error) {
	var column ModuleMigrationColumn
	words := strings.Fields(part)
	if len(words) < 2 || len(words) > 6 || !migrationNamePattern.MatchString(words[0]) {
		return column, errors.New("unsupported module column definition")
	}
	engineTypes := migrationMYTypePattern
	if postgres {
		engineTypes = migrationPGTypePattern
	}
	if !migrationTypePattern.MatchString(words[1]) && !engineTypes.MatchString(words[1]) {
		return column, errors.New("unsupported module column definition")
	}
	options := words[2:]
	collation := ""
	if len(options) >= 2 && strings.EqualFold(options[0], "COLLATE") {
		collation = options[1]
		if (postgres && collation != `"C"`) || (!postgres && collation != "utf8mb4_bin") {
			return column, errors.New("unsupported module column collation")
		}
		options = options[2:]
	}
	if len(options) > 0 && !strings.EqualFold(strings.Join(options, " "), "NOT NULL") {
		return column, errors.New("module column accepts only an optional NOT NULL clause")
	}
	return ModuleMigrationColumn{words[0], words[1], collation, len(options) == 0}, nil
}

func (m ModuleMigration) IsAddColumn() bool {
	return strings.HasPrefix(strings.ToUpper(m.PostgreSQL), "ALTER")
}

// AddColumn parses a portable additive expansion of an existing owned table.
func (m ModuleMigration) AddColumn(prefix string, postgres bool) (ModuleMigrationAddColumn, error) {
	var step ModuleMigrationAddColumn
	script := m.MySQL
	if postgres {
		script = m.PostgreSQL
	}
	parts := migrationAddColumnPattern.FindStringSubmatch(script)
	if len(script) > 64<<10 || len(parts) == 0 || strings.Count(script, ";") != 1 || !migrationNamePattern.MatchString(parts[1]) {
		return step, errors.New("expected one namespaced ALTER TABLE ADD COLUMN statement")
	}
	column, err := moduleMigrationColumn(parts[2], postgres)
	if err != nil || !column.Nullable {
		return step, errors.New("module additions require a nullable column without a default")
	}
	return ModuleMigrationAddColumn{prefix + parts[1], strings.ReplaceAll(script, placeholderPrefix, prefix), column}, nil
}

func (m ModuleMigration) IsCopy() bool {
	return strings.HasPrefix(strings.ToUpper(m.PostgreSQL), "INSERT")
}

func (m ModuleMigration) Copy(prefix string, postgres bool) (ModuleMigrationCopy, error) {
	var step ModuleMigrationCopy
	script := m.MySQL
	if postgres {
		script = m.PostgreSQL
	}
	parts := migrationCopyPattern.FindStringSubmatch(script)
	if len(script) > 64<<10 || len(parts) == 0 || strings.Count(script, ";") != 1 || !migrationNamePattern.MatchString(parts[1]) {
		return step, errors.New("expected a single repeatable legacy projection copy")
	}
	step.Name, step.Consumer = prefix+parts[1], parts[4]
	step.Columns = moduleColumnList(parts[2])
	if !slices.Equal(step.Columns, moduleColumnList(parts[3])) {
		return step, errors.New("legacy copy must preserve source columns")
	}
	if postgres {
		conflict := migrationPGConflict.FindStringSubmatch(parts[5])
		if len(conflict) == 0 {
			return step, errors.New("legacy copy must keep every existing destination row")
		}
		step.Conflict = moduleColumnList(conflict[1])
	} else {
		conflict := migrationMYConflict.FindStringSubmatch(parts[5])
		if len(conflict) == 0 || conflict[1] != conflict[3] || conflict[2] != parts[1] {
			return step, errors.New("legacy copy must retain the existing destination value on conflict")
		}
		step.Conflict = []string{conflict[1]}
	}
	step.SQL = strings.ReplaceAll(script, placeholderPrefix, prefix)
	return step, nil
}

func moduleColumnList(columns string) []string {
	result := strings.Split(columns, ",")
	for i, column := range result {
		result[i] = strings.TrimSpace(column)
	}
	return result
}

func splitModuleTableParts(body string) ([]string, error) {
	var parts []string
	start, depth := 0, 0
	for i, c := range body {
		switch c {
		case '(':
			depth++
		case ')':
			depth--
			if depth < 0 {
				return nil, errors.New("unbalanced module table definition")
			}
		case ',':
			if depth == 0 {
				parts = append(parts, strings.TrimSpace(body[start:i]))
				start = i + 1
			}
		}
	}
	if depth != 0 {
		return nil, errors.New("unbalanced module table definition")
	}
	return append(parts, strings.TrimSpace(body[start:])), nil
}
