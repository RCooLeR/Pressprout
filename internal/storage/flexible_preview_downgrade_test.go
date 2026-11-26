package storage

import (
	"strings"
	"testing"
)

// Removing the row selector while an issued row grant survives could widen
// its scope. Verify the refusal against the engine's real migration path.
func checkFlexiblePreviewDowngrade(t *testing.T, s *Store) {
	t.Helper()
	checkGuardedDowngrade(t, s, "000177_flexible_preview", "revoke flexible row preview grants")
}

// Exercise the engine's own guard on its disposable, populated database.
// An old binary cannot enforce a policy recorded by a newer schema.
func checkGuardedDowngrade(t *testing.T, s *Store, migration, message string) {
	t.Helper()
	family := "mysql"
	if s.engine == PostgreSQL {
		family = "postgres"
	}
	ddl, err := coreMigrations.ReadFile("migrations/" + family + "/" + migration + ".down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if s.engine == PostgreSQL {
		_, err = s.db.ExecContext(t.Context(), string(ddl))
	} else {
		driver := mysqlMigrationDriver{db: s.db, ctx: t.Context(), engine: s.engine}
		err = driver.Run(strings.NewReader(string(ddl)))
	}
	if err == nil || !strings.Contains(err.Error(), message) {
		t.Fatalf("%s downgrade result: %v", migration, err)
	}
}
