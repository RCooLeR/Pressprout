package storage

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestPhysicalTypeNames(t *testing.T) {
	id := uuid.MustParse("01940000-1234-7890-abcd-123456789abc")
	for _, engine := range []Engine{PostgreSQL, MySQL, MariaDB} {
		s := &Store{engine: engine}
		tables := s.typeTables(id)
		for _, table := range tables {
			if len(table.name) != 44 || !regexp.MustCompile(`^ct_[0-9a-f]{32}_(articles|metadata)$`).MatchString(table.name) {
				t.Fatalf("invalid physical name %q", table.name)
			}
			for _, key := range table.keys {
				if len(key.name) > 63 {
					t.Fatalf("oversized constraint %s", key.name)
				}
			}
			for name := range table.checks {
				if len(name) > 63 {
					t.Fatalf("oversized check %s", name)
				}
			}
			if !strings.Contains(table.ddl, "FOREIGN KEY") {
				t.Fatal("missing referential constraints")
			}
		}
		if tables[0].ddl != s.typeTables(id)[0].ddl || tables[1].ddl != s.typeTables(id)[1].ddl {
			t.Fatal("nondeterministic journal input")
		}
		if !strings.Contains(tables[1].ddl, "FOREIGN KEY (content_id,revision,parent_value_id)") {
			t.Fatal("parent FK omits snapshot scope")
		}
		if !strings.Contains(tables[0].ddl, "FOREIGN KEY (type_id,schema_version)") {
			t.Fatal("schema FK omits type scope")
		}
	}
}

func TestProvisionRejectsInvalidRegistryBeforeConnection(t *testing.T) {
	s := &Store{}
	valid := TypeDefinition{TypeID: uuid.New(), SiteID: uuid.New(), Namespace: "content", Key: "pages", Label: "Pages"}
	for _, mutate := range []func(*TypeDefinition){func(v *TypeDefinition) { v.TypeID = uuid.Nil }, func(v *TypeDefinition) { v.Key = strings.Repeat("x", 65) }, func(v *TypeDefinition) { v.Namespace = "bad\x00key" }, func(v *TypeDefinition) { v.Label = "\xff" }} {
		value := valid
		mutate(&value)
		if err := s.ProvisionType(context.Background(), value); !errors.Is(err, ErrInvalid) {
			t.Fatalf("expected invalid, got %v", err)
		}
	}
}

func TestCheckInspectionPreservesBooleanGrouping(t *testing.T) {
	if normalizedCheck("state = 'SCALAR'") == normalizedCheck("state = 'scalar'") {
		t.Fatal("inspection ignores case-sensitive payload literals")
	}
	if normalizedCheck("a = 1 AND (b = 2 OR c = 3)") == normalizedCheck("(a = 1 AND b = 2) OR c = 3") {
		t.Fatal("inspection ignores boolean grouping")
	}
	if normalizedCheck("((state)::text = 'scalar'::text) AND (ordinal >= 0)") != normalizedCheck("state = 'scalar' AND ordinal >= 0") {
		t.Fatal("engine redundant grouping or casts changed signature")
	}
}

func TestMySQLCatalogCheckEscapedDelimiters(t *testing.T) {
	// Captures the CHECK_CLAUSE serialization observed on MySQL 8.4.11 and
	// preserves the expression's boolean structure and literal case.
	actual := `(((` + "`state`" + ` = _utf8mb4\'scalar\') and (` + "`row_id`" + ` is null)) or ((` + "`kind`" + ` = _utf8mb4\'price\') and (` + "`currency`" + ` is not null)))`
	want := `(state = 'scalar' AND row_id IS NULL) OR (kind = 'price' AND currency IS NOT NULL)`
	if normalizedCheck(mysqlCatalogCheck(actual)) != normalizedCheck(want) {
		t.Fatal("MySQL escaped catalog literals differ from the generated check")
	}
	if normalizedCheck(mysqlCatalogCheck(actual)) == normalizedCheck(`state = 'scalar' AND (row_id IS NULL OR kind = 'price') AND currency IS NOT NULL`) {
		t.Fatal("catalog decoding lost boolean grouping")
	}
	if normalizedCheck(mysqlCatalogCheck(actual)) == normalizedCheck(strings.ReplaceAll(want, "'scalar'", "'SCALAR'")) {
		t.Fatal("catalog decoding lost literal case")
	}

	// MySQL 000491 BETWEEN ... AND ... deparsed with extra parentheses around BETWEEN.
	betweenActual := `((json_type(` + "`locales`" + `) = _utf8mb4\'ARRAY\') and (json_length(` + "`locales`" + `) between 1 and 100))`
	betweenWant := `json_type(locales) = 'ARRAY' AND json_length(locales) BETWEEN 1 AND 100`
	if normalizedCheck(mysqlCatalogCheck(betweenActual)) != normalizedCheck(betweenWant) {
		t.Fatalf("BETWEEN check mismatch:\ngot:  %s\nwant: %s", normalizedCheck(mysqlCatalogCheck(betweenActual)), normalizedCheck(betweenWant))
	}
}
