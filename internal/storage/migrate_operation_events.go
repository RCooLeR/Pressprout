package storage

import (
	"context"
	"database/sql"
	"errors"
	"github.com/golang-migrate/migrate/v4/database"
	"io"
	"strings"
)

const legacyPersonalKeyEventActions = "{{remove_legacy_personal_key_event_actions}}"
const legacyPersonalKeyActions = "'created','rotated','reduced','revoked','retired','restore_disarmed','owner_erased','read_prepared','save_committed','release_authorized','refused'"

// Resolve only the exact retained owned action CHECK under the migration lock.
// A restored name is acceptable; missing, changed or duplicate definitions fail.
func personalKeyEventActionRemoval(ctx context.Context, db *sql.DB, engine Engine) (string, error) {
	query := "SELECT cc.CONSTRAINT_NAME,cc.CHECK_CLAUSE FROM information_schema.CHECK_CONSTRAINTS cc JOIN information_schema.TABLE_CONSTRAINTS tc ON tc.CONSTRAINT_SCHEMA=cc.CONSTRAINT_SCHEMA AND tc.CONSTRAINT_NAME=cc.CONSTRAINT_NAME WHERE tc.TABLE_SCHEMA=DATABASE() AND tc.TABLE_NAME='site_api_key_events' AND tc.CONSTRAINT_TYPE='CHECK'"
	expected := "actionin" + legacyPersonalKeyActions
	if engine == MariaDB {
		query += " AND cc.TABLE_NAME=tc.TABLE_NAME"
	}
	if engine == PostgreSQL {
		query = "SELECT c.conname,pg_get_expr(c.conbin,c.conrelid) FROM pg_constraint c WHERE c.conrelid='site_api_key_events'::regclass AND c.contype='c' AND c.conkey=ARRAY[(SELECT attnum FROM pg_attribute WHERE attrelid=c.conrelid AND attname='action')]::smallint[]"
		expected = "action=anyarray[" + legacyPersonalKeyActions + "]"
	}
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return "", err
	}
	found := ""
	count := 0
	for rows.Next() {
		count++
		if count > 32 {
			rows.Close()
			return "", errors.New("unexpected personal key event CHECK inventory")
		}
		var name, clause string
		if err := rows.Scan(&name, &clause); err != nil {
			rows.Close()
			return "", err
		}
		if personalKeyLegacyOperationExpression(clause) != expected {
			continue
		}
		if found != "" || !personalKeyHistoryConstraintName(name) {
			rows.Close()
			return "", errors.New("ambiguous owned personal key event action CHECK")
		}
		found = name
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return "", err
	}
	if found == "" {
		return "", errors.New("missing owned personal key event action CHECK")
	}
	if engine == MariaDB {
		return mariaOwnedKeyColumnRemoval(ctx, db, "site_api_key_events", found, "action", 32)
	}
	if engine == PostgreSQL {
		return "DROP CONSTRAINT \"" + found + "\"", nil
	}
	return "DROP CHECK " + quoteMigrationIdentifier(found), nil
}

type keyEventMigrationDriver struct {
	database.Driver
	db     *sql.DB
	ctx    context.Context
	engine Engine
}

func (d keyEventMigrationDriver) Run(reader io.Reader) error {
	raw, err := io.ReadAll(reader)
	if err != nil {
		return err
	}
	script := string(raw)
	if strings.Contains(script, legacyPersonalKeyEventActions) {
		removal, err := personalKeyEventActionRemoval(d.ctx, d.db, d.engine)
		if err != nil {
			return err
		}
		script = strings.Replace(script, legacyPersonalKeyEventActions, removal, 1)
	}
	return d.Driver.Run(strings.NewReader(script))
}
