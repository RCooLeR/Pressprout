package extension

import (
	"strings"
	"testing"
	"testing/fstest"
)

func TestModuleMigrationsRequireMatchingFamilyScripts(t *testing.T) {
	const id = "001-create-log"
	validPostgres := "CREATE TABLE IF NOT EXISTS {{prefix}}log (id UUID NOT NULL, PRIMARY KEY (id));"
	validMySQL := "CREATE TABLE IF NOT EXISTS {{prefix}}log (id BINARY(16) NOT NULL, PRIMARY KEY (id)) ENGINE=InnoDB DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;"
	for _, tc := range []struct {
		name, pg, my string
		steps        []string
		capability   bool
		valid        bool
	}{
		{"matching", validPostgres, validMySQL, []string{id}, true, true},
		{"missing family", validPostgres, "", []string{id}, true, false},
		{"wrong engine type", validPostgres, strings.ReplaceAll(validMySQL, "BINARY(16)", "UUID"), []string{id}, true, false},
		{"outside namespace", strings.ReplaceAll(validPostgres, "{{prefix}}", ""), validMySQL, []string{id}, true, false},
		{"multiple statements", validPostgres + " SELECT 1;", validMySQL, []string{id}, true, false},
		{"no storage capability", validPostgres, validMySQL, []string{id}, false, false},
		{"different table", validPostgres, strings.ReplaceAll(validMySQL, "{{prefix}}log", "{{prefix}}other"), []string{id}, true, false},
		{"repeated manifest step", validPostgres, validMySQL, []string{id, id}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := Manifest{ID: "test.migration", Migrations: tc.steps}
			if tc.capability {
				manifest.Capabilities = []string{ModuleStorage}
			}
			files := testManifest(t, manifest)
			if tc.pg != "" {
				files["migrations/"+id+"/postgres.sql"] = &fstest.MapFile{Data: []byte(tc.pg)}
			}
			if tc.my != "" {
				files["migrations/"+id+"/mysql.sql"] = &fstest.MapFile{Data: []byte(tc.my)}
			}
			builder := NewBuilder()
			err := builder.Module(files, nil)
			if (err == nil) != tc.valid {
				t.Fatalf("module registration: %v", err)
			}
			if !tc.valid {
				return
			}
			registry, err := builder.Build()
			if err != nil {
				t.Fatal(err)
			}
			plans := registry.MigrationPlans()
			if len(plans) != 1 || plans[0].Prefix != ModuleStoragePrefix(manifest.ID) || len(plans[0].Steps) != 1 {
				t.Fatal("registry lost its allocated migration plan")
			}
			plans[0].Steps[0].MySQL += " "
			if plans[0].Validate() == nil || registry.MigrationPlans()[0].Validate() != nil {
				t.Fatal("caller could alter compiled migration history")
			}
		})
	}
}
