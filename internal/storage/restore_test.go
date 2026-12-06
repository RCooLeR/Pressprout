package storage

import (
	"strconv"
	"strings"
	"testing"
)

// A restore creates its guard table from the baseline before the native import, so the statements
// must be found for every engine, and no later migration may change the table.
func TestRestoreStateStatements(t *testing.T) {
	for _, engine := range []Engine{PostgreSQL, MySQL, MariaDB} {
		statements, err := restoreStateStatements(engine)
		if err != nil {
			t.Fatalf("%s: %v", engine, err)
		}
		ddl := strings.Join(statements, "\n")
		for _, want := range []string{"singleton", "site_id", "cache_epoch", "runtime_digest", "phase", "PRIMARY KEY", "'restoring','verified','ready'"} {
			if !strings.Contains(strings.ReplaceAll(ddl, ", ", ","), want) {
				t.Errorf("%s restore state DDL lacks %s:\n%s", engine, want, ddl)
			}
		}
	}
	for _, family := range []string{"postgres", "mysql", "mariadb"} {
		entries, err := coreMigrations.ReadDir("migrations/" + family)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			prefix, _, _ := strings.Cut(entry.Name(), "_")
			version, err := strconv.Atoi(prefix)
			if err != nil {
				t.Fatalf("unnumbered migration %s/%s", family, entry.Name())
			}
			if version <= coreBaselineVersion {
				continue
			}
			body, err := coreMigrations.ReadFile("migrations/" + family + "/" + entry.Name())
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(body), restoreStateTable) {
				t.Errorf("%s/%s changes %s; restoreStateStatements must apply it too", family, entry.Name(), restoreStateTable)
			}
		}
	}
}
