package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode"
)

const legacyRemoteMCPScopeMarker = "DROP CHECK {{remote_mcp_legacy_scopes}}"

// v276 left this exact owned CHECK unnamed. Native restores retain the original
// engine-generated name, so resolve one exact expression rather than assuming it.
func legacyRemoteMCPScopeName(ctx context.Context, db *sql.DB, engine Engine) (string, error) {
	query := "SELECT cc.CONSTRAINT_NAME,cc.CHECK_CLAUSE FROM information_schema.CHECK_CONSTRAINTS cc JOIN information_schema.TABLE_CONSTRAINTS tc ON tc.CONSTRAINT_SCHEMA=cc.CONSTRAINT_SCHEMA AND tc.CONSTRAINT_NAME=cc.CONSTRAINT_NAME WHERE tc.TABLE_SCHEMA=DATABASE() AND tc.TABLE_NAME='remote_mcp_grants' AND tc.CONSTRAINT_TYPE='CHECK'"
	if engine == MariaDB {
		query += " AND cc.TABLE_NAME=tc.TABLE_NAME"
	}
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	found := ""
	count := 0
	for rows.Next() {
		count++
		if count > 32 {
			return "", errors.New("unexpected remote MCP scope constraint inventory")
		}
		var name, clause string
		if err := rows.Scan(&name, &clause); err != nil {
			return "", err
		}
		if !legacyRemoteMCPScopeClause(clause) {
			continue
		}
		if found != "" || !portableRemoteMCPConstraintName(name) {
			return "", errors.New("ambiguous remote MCP legacy scope constraint")
		}
		found = name
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if found == "" {
		return "", errors.New("missing owned remote MCP legacy scope constraint")
	}
	return found, nil
}
func portableRemoteMCPConstraintName(name string) bool {
	if len(name) < 1 || len(name) > 64 {
		return false
	}
	for i, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || i > 0 && c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// MySQL renders BOOLEAN truth tests as 0 <> column; MariaDB and PostgreSQL
// may retain the bare truth expression. Accept only these exact owned forms.
func legacyRemoteMCPScopeClause(clause string) bool {
	normalized := strings.Map(func(r rune) rune {
		if r == '(' || r == ')' || r == 34 || r == 96 || unicode.IsSpace(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, clause)
	return normalized == "share_textorshare_seoorshare_media" || normalized == "0<>share_textor0<>share_seoor0<>share_media" || normalized == "share_text<>0orshare_seo<>0orshare_media<>0"
}
