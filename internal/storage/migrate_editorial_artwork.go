package storage

import (
	"context"
	"errors"
	"strings"
)

func (d mysqlMigrationDriver) dropEditorialScopeCheck(name string) string {
	if d.engine == MariaDB {
		return "DROP CONSTRAINT " + quoteMigrationIdentifier(name)
	}
	return "DROP CHECK " + quoteMigrationIdentifier(name)
}

func (d mysqlMigrationDriver) addEditorialMCPArtwork(script string) error {
	// The original grant scope check was unnamed. Native restores can carry
	// the source server's generated name.
	query := `SELECT t.CONSTRAINT_NAME
		FROM information_schema.TABLE_CONSTRAINTS t
		JOIN information_schema.CHECK_CONSTRAINTS c
		  ON c.CONSTRAINT_SCHEMA=t.CONSTRAINT_SCHEMA AND c.CONSTRAINT_NAME=t.CONSTRAINT_NAME`
	if d.engine == MariaDB {
		query += " AND c.TABLE_NAME=t.TABLE_NAME"
	}
	query += ` WHERE t.TABLE_SCHEMA=DATABASE() AND t.TABLE_NAME='editorial_mcp_connections'
		AND c.CHECK_CLAUSE LIKE '%share_text%' AND c.CHECK_CLAUSE LIKE '%share_seo%'
		AND c.CHECK_CLAUSE LIKE '%share_media%'`
	var name string
	if err := d.db.QueryRowContext(d.ctx, query).Scan(&name); err != nil {
		return err
	}
	sql := strings.Replace(script, "{{drop_scope_check}}", d.dropEditorialScopeCheck(name), 1)
	return d.Driver.Run(strings.NewReader(sql))
}

func (d mysqlMigrationDriver) removeEditorialMCPArtwork(script string) error {
	conn, err := d.db.Conn(d.ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(d.ctx, "LOCK TABLES editorial_mcp_connections WRITE"); err != nil {
		return err
	}
	defer conn.ExecContext(context.WithoutCancel(d.ctx), "UNLOCK TABLES")
	var used bool
	if err := conn.QueryRowContext(d.ctx, "SELECT EXISTS (SELECT 1 FROM editorial_mcp_connections WHERE share_artwork OR artwork_decision<>'')").Scan(&used); err != nil {
		return err
	}
	if used {
		return errors.New("retained editorial artwork connections require a verified pre-update backup")
	}
	sql := strings.ReplaceAll(script, "{{drop_scope_check}}", d.dropEditorialScopeCheck("editorial_mcp_scope"))
	sql = strings.ReplaceAll(sql, "{{drop_decision_check}}", d.dropEditorialScopeCheck("editorial_mcp_artwork_decision"))
	_, err = conn.ExecContext(d.ctx, sql)
	return err
}
