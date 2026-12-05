package storage

import (
	"io/fs"

	"github.com/golang-migrate/migrate/v4/source"
	"github.com/golang-migrate/migrate/v4/source/iofs"
)

// newCoreMigrationSource keeps the engine-specific overrides in every path
// that runs embedded migrations, including exact-version upgrade fixtures.
func newCoreMigrationSource(engine Engine) (source.Driver, error) {
	var family string
	switch engine {
	case PostgreSQL:
		family = "postgres"
	case MySQL, MariaDB:
		family = "mysql"
	default:
		return nil, ErrInvalid
	}
	return iofs.New(migrationScripts{FS: coreMigrations, engine: engine}, "migrations/"+family)
}

type migrationScripts struct {
	fs.FS
	engine Engine
}

func (s migrationScripts) Open(name string) (fs.File, error) {
	if s.engine == MariaDB {
		// MySQL has a separately named legacy CHECK. MariaDB replaces its
		// inline column CHECK when the column definition is modified.
		switch name {
		case "migrations/mysql/000065_user_custom_role.up.sql":
			name = "migrations/mariadb/000065_user_custom_role.up.sql"
		case "migrations/mysql/000065_user_custom_role.down.sql":
			name = "migrations/mariadb/000065_user_custom_role.down.sql"
		case "migrations/mysql/000109_discussion_role_capabilities.up.sql":
			name = "migrations/mariadb/000109_discussion_role_capabilities.up.sql"
		case "migrations/mysql/000109_discussion_role_capabilities.down.sql":
			name = "migrations/mariadb/000109_discussion_role_capabilities.down.sql"
		case "migrations/mysql/000160_theme_role_capability.up.sql":
			name = "migrations/mariadb/000160_theme_role_capability.up.sql"
		case "migrations/mysql/000160_theme_role_capability.down.sql":
			name = "migrations/mariadb/000160_theme_role_capability.down.sql"
		case "migrations/mysql/000176_forms_review_capability.up.sql":
			name = "migrations/mariadb/000176_forms_review_capability.up.sql"
		case "migrations/mysql/000176_forms_review_capability.down.sql":
			name = "migrations/mariadb/000176_forms_review_capability.down.sql"
		case "migrations/mysql/000239_first_grant_history.up.sql":
			name = "migrations/mariadb/000239_first_grant_history.up.sql"
		case "migrations/mysql/000239_first_grant_history.down.sql":
			name = "migrations/mariadb/000239_first_grant_history.down.sql"
		case "migrations/mysql/000249_theme_design_role_capability.up.sql":
			name = "migrations/mariadb/000249_theme_design_role_capability.up.sql"
		case "migrations/mysql/000249_theme_design_role_capability.down.sql":
			name = "migrations/mariadb/000249_theme_design_role_capability.down.sql"
		case "migrations/mysql/000311_area_role_capability_range.up.sql":
			name = "migrations/mariadb/000311_area_role_capability_range.up.sql"
		case "migrations/mysql/000311_area_role_capability_range.down.sql":
			name = "migrations/mariadb/000311_area_role_capability_range.down.sql"
		case "migrations/mysql/000321_agents_capability.up.sql":
			name = "migrations/mariadb/000321_agents_capability.up.sql"
		case "migrations/mysql/000321_agents_capability.down.sql":
			name = "migrations/mariadb/000321_agents_capability.down.sql"
		}
	}
	return s.FS.Open(name)
}
