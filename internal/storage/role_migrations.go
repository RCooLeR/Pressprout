package storage

import (
	"io/fs"
	"strings"

	"github.com/golang-migrate/migrate/v4/source"
	"github.com/golang-migrate/migrate/v4/source/iofs"
)

// newCoreMigrationSource keeps the engine-specific overrides in every path that runs embedded
// migrations.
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

// migrationScripts serves MariaDB a script of the same name under migrations/mariadb when one
// exists, such as the baseline generated from MariaDB's own schema; MySQL scripts otherwise.
type migrationScripts struct {
	fs.FS
	engine Engine
}

func (s migrationScripts) Open(name string) (fs.File, error) {
	if s.engine == MariaDB && strings.HasPrefix(name, "migrations/mysql/") {
		if file, err := s.FS.Open("migrations/mariadb/" + strings.TrimPrefix(name, "migrations/mysql/")); err == nil {
			return file, nil
		}
	}
	return s.FS.Open(name)
}
