package storage

import (
	"fmt"
	"strings"

	"github.com/google/uuid"
)

type provisionColumn struct {
	name, sqlType string
	nullable      bool
}
type provisionKey struct {
	name, kind    string
	columns       []string
	target        string
	targetColumns []string
}
type provisionTable struct {
	name, step, ddl string
	columns         []provisionColumn
	keys            []provisionKey
	checks          map[string]string
}

var filterColumns = []struct{ name, short string }{{"integer_value", "int"}, {"decimal_value", "decimal"}, {"boolean_value", "bool"}, {"date_value", "date"}, {"instant_value", "instant"}, {"reference_value", "ref"}}

func (s *Store) typeTables(id uuid.UUID) []provisionTable {
	uid, instant, boolean, body := "BINARY(16)", "DATETIME(6)", "BOOLEAN", "LONGTEXT"
	if s.engine == PostgreSQL {
		uid, instant, boolean, body = "UUID", "TIMESTAMP(6) WITH TIME ZONE", "BOOLEAN", "TEXT"
	}
	a := provisionTable{name: articleTable(id), step: "articles", checks: map[string]string{}}
	a.columns = []provisionColumn{{"content_id", uid, false}, {"revision", "BIGINT", false}, {"type_id", uid, false}, {"schema_version", "BIGINT", false}, {"title", "VARCHAR(255)", false}, {"slug", "VARCHAR(512)", false}, {"body", body, false}, {"editor_id", uid, false}, {"created_at", instant, false}}
	a.keys = []provisionKey{{a.name + "_pkey", "PRIMARY KEY", []string{"content_id", "revision"}, "", nil}, {a.name + "_item_fkey", "FOREIGN KEY", []string{"content_id", "type_id"}, "content_items", []string{"content_id", "type_id"}}, {a.name + "_schema_fkey", "FOREIGN KEY", []string{"type_id", "schema_version"}, "schema_versions", []string{"type_id", "schema_version"}}}
	discriminator := "'" + id.String() + "'"
	if s.engine != PostgreSQL {
		discriminator = "X'" + strings.ReplaceAll(id.String(), "-", "") + "'"
	}
	a.checks[a.name+"_type_check"] = "type_id = " + discriminator
	a.checks[a.name+"_rev_check"] = "revision > 0"
	m := provisionTable{name: metadataTable(id), step: "metadata", checks: map[string]string{}}
	m.columns = []provisionColumn{{"content_id", uid, false}, {"revision", "BIGINT", false}, {"value_id", uid, false}, {"field_id", uid, false}, {"parent_value_id", uid, true}, {"row_id", uid, true}, {"ordinal", "BIGINT", false}, {"state", "VARCHAR(16)", false}, {"kind", "VARCHAR(32)", false}, {"layout", "VARCHAR(64)", true}, {"text_value", body, true}, {"integer_value", "BIGINT", true}, {"decimal_value", "DECIMAL(38,12)", true}, {"boolean_value", boolean, true}, {"date_value", "DATE", true}, {"instant_value", instant, true}, {"reference_value", uid, true}, {"json_value", body, true}, {"currency", "VARCHAR(3)", true}}
	m.keys = []provisionKey{{m.name + "_pkey", "PRIMARY KEY", []string{"content_id", "revision", "value_id"}, "", nil}, {m.name + "_article_fkey", "FOREIGN KEY", []string{"content_id", "revision"}, a.name, []string{"content_id", "revision"}}, {m.name + "_parent_fkey", "FOREIGN KEY", []string{"content_id", "revision", "parent_value_id"}, m.name, []string{"content_id", "revision", "value_id"}}}
	payloads := []string{"text_value", "integer_value", "decimal_value", "boolean_value", "date_value", "instant_value", "reference_value", "json_value"}
	empty := make([]string, len(payloads))
	cases := make([]string, len(payloads))
	for i, p := range payloads {
		empty[i] = p + " IS NULL"
		cases[i] = "CASE WHEN " + p + " IS NULL THEN 0 ELSE 1 END"
	}
	noPayload := strings.Join(empty, " AND ")
	m.checks[m.name+"_shape_check"] = "(state = 'null' AND row_id IS NULL AND layout IS NULL AND currency IS NULL AND " + noPayload + ") OR (state = 'container' AND row_id IS NOT NULL AND layout IS NOT NULL AND currency IS NULL AND " + noPayload + ") OR (state = 'scalar' AND row_id IS NULL AND layout IS NULL AND (" + strings.Join(cases, " + ") + ") = 1 AND ((kind = 'text' AND text_value IS NOT NULL) OR (kind = 'integer' AND integer_value IS NOT NULL) OR ((kind = 'decimal' OR kind = 'price') AND decimal_value IS NOT NULL) OR (kind = 'boolean' AND boolean_value IS NOT NULL) OR (kind = 'date' AND date_value IS NOT NULL) OR (kind = 'instant' AND instant_value IS NOT NULL) OR (kind = 'reference' AND reference_value IS NOT NULL) OR (kind = 'json' AND json_value IS NOT NULL)) AND ((kind = 'price' AND currency IS NOT NULL) OR (kind <> 'price' AND currency IS NULL)))"
	m.checks[m.name+"_order_check"] = "ordinal >= 0"
	m.checks[m.name+"_bool_check"] = "boolean_value IS NULL OR boolean_value = FALSE OR boolean_value = TRUE"
	if s.engine != PostgreSQL {
		m.checks[m.name+"_bool_check"] = "boolean_value IS NULL OR boolean_value = 0 OR boolean_value = 1"
	}
	for _, t := range []*provisionTable{&a, &m} {
		parts := []string{}
		for _, c := range t.columns {
			part := c.name + " " + c.sqlType
			if !c.nullable {
				part += " NOT NULL"
			}
			parts = append(parts, part)
		}
		for _, k := range t.keys {
			part := "CONSTRAINT " + k.name + " " + k.kind + " (" + strings.Join(k.columns, ",") + ")"
			if k.target != "" {
				part += " REFERENCES " + k.target + " (" + strings.Join(k.targetColumns, ",") + ")"
			}
			parts = append(parts, part)
		}
		// Fixed ordering keeps the journal checksum stable across processes.
		for _, suffix := range []string{"_type_check", "_rev_check", "_shape_check", "_order_check", "_bool_check"} {
			name := t.name + suffix
			if check, ok := t.checks[name]; ok {
				parts = append(parts, "CONSTRAINT "+name+" CHECK ("+check+")")
			}
		}
		t.ddl = fmt.Sprintf("CREATE TABLE %s (%s)", t.name, strings.Join(parts, ","))
		if s.engine != PostgreSQL {
			t.ddl += " ENGINE=InnoDB DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_bin"
		}
	}
	return []provisionTable{a, m}
}
