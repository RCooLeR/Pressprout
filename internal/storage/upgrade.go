package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

const hybridUpgradeKey = "hybrid-v1"
const hybridUpgradeBatch = 64

// UpgradeHybrid is an offline, resumable data upgrade. Legacy tables are never
// changed or removed. Run it through Migrate with writers stopped. CheckSchema
// blocks this binary until all definitions, revisions and public facts agree.
func (s *Store) UpgradeHybrid(ctx context.Context) (err error) {
	version, dirty, count, err := readCoreJournal(ctx, s.db)
	if err != nil {
		return err
	}
	if count != 1 {
		return errors.New("invalid migration journal")
	}
	if err = checkCoreVersion(version, dirty); err != nil {
		return err
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	if err = s.lockProvision(ctx, conn); err != nil {
		discardConnection(conn)
		conn.Close()
		return err
	}
	defer s.closeUpgradeSession(conn, &err)
	var completed sql.NullTime
	err = conn.QueryRowContext(ctx, "SELECT completed_at FROM storage_upgrades WHERE upgrade_key='hybrid-v1'").Scan(&completed)
	if err == nil && completed.Valid {
		return nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		if _, err = conn.ExecContext(ctx, "INSERT INTO storage_upgrades(upgrade_key,completed_at) VALUES('hybrid-v1',NULL)"); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	rows, err := conn.QueryContext(ctx, "SELECT type_id FROM content_types ORDER BY type_id")
	if err != nil {
		return err
	}
	ids := []uuid.UUID{}
	for rows.Next() {
		var id uuid.NullUUID
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id.UUID)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err = s.upgradeHybridType(ctx, conn, id); err != nil {
			return fmt.Errorf("hybrid type upgrade: %w", err)
		}
	}
	if err = s.provisionPoint("upgrade.verified"); err != nil {
		return err
	}
	_, err = conn.ExecContext(ctx, s.bind("UPDATE storage_upgrades SET completed_at=? WHERE upgrade_key='hybrid-v1'"), s.now().UTC().Truncate(time.Microsecond))
	if err != nil {
		return err
	}
	return s.provisionPoint("upgrade.ready")
}

func (s *Store) upgradeHybridType(ctx context.Context, c *sql.Conn, id uuid.UUID) error {
	var completed sql.NullTime
	var definitionsDone bool
	var cursor uuid.NullUUID
	var revision int64
	err := c.QueryRowContext(ctx, s.bind("SELECT definitions_done,last_content_id,last_revision,completed_at FROM hybrid_type_upgrades WHERE type_id=?"), s.id(id)).Scan(&definitionsDone, &cursor, &revision, &completed)
	if errors.Is(err, sql.ErrNoRows) {
		if _, err = c.ExecContext(ctx, s.bind("INSERT INTO hybrid_type_upgrades(type_id,last_revision,definitions_done) VALUES(?,0,FALSE)"), s.id(id)); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if completed.Valid {
		return nil
	}
	definitions, err := s.upgradeLegacyDefinitions(ctx, c, id, definitionsDone)
	if err != nil {
		return err
	}
	if err = s.provisionPoint("upgrade.definitions"); err != nil {
		return err
	}
	articleExists, err := s.legacyTableExists(ctx, c, articleTable(id))
	if err != nil {
		return err
	}
	metadataExists, err := s.legacyTableExists(ctx, c, metadataTable(id))
	if err != nil {
		return err
	}
	if !articleExists || !metadataExists {
		var identities int
		if err = c.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM content_items WHERE type_id=?"), s.id(id)).Scan(&identities); err != nil {
			return err
		}
		if identities != 0 {
			return errors.New("legacy snapshot tables are incomplete for a populated type")
		}
	} else {
		for _, table := range s.typeTables(id) {
			_, inspectErr := s.inspectTable(ctx, c, table)
			if inspectErr != nil && table.step == "articles" && strings.Contains(inspectErr.Error(), ".title") {
				table.columns[4].sqlType = "VARCHAR(1024)"
				_, inspectErr = s.inspectTable(ctx, c, table)
			}
			if inspectErr != nil {
				return fmt.Errorf("legacy source definition: %w", inspectErr)
			}
		}
		for {
			snaps, err := s.legacySnapshotBatch(ctx, c, id, cursor, revision)
			if err != nil {
				return err
			}
			if len(snaps) == 0 {
				break
			}
			tx, err := c.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
			if err != nil {
				return err
			}
			err = s.copyLegacyBatch(ctx, tx, id, snaps, definitions)
			if err != nil {
				tx.Rollback()
				return err
			}
			last := snaps[len(snaps)-1]
			if _, err = tx.ExecContext(ctx, s.bind("UPDATE hybrid_type_upgrades SET last_content_id=?,last_revision=? WHERE type_id=?"), s.id(last.ContentID), last.Revision, s.id(id)); err != nil {
				tx.Rollback()
				return err
			}
			if err = tx.Commit(); err != nil {
				return err
			}
			cursor = uuid.NullUUID{UUID: last.ContentID, Valid: true}
			revision = last.Revision
			if err = s.provisionPoint("upgrade.batch"); err != nil {
				return err
			}
		}
		var oldCount, newCount int64
		if err = c.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+articleTable(id)).Scan(&oldCount); err != nil {
			return err
		}
		if err = c.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM article_revisions WHERE type_id=?"), s.id(id)).Scan(&newCount); err != nil {
			return err
		}
		if oldCount != newCount {
			return errors.New("legacy/shared revision counts differ")
		}
	}
	for _, pointer := range []string{"draft", "public"} {
		query := "SELECT COUNT(*) FROM content_items i LEFT JOIN article_revisions a ON a.content_id=i.content_id AND a.type_id=i.type_id AND a.revision=i.draft_revision WHERE i.type_id=? AND i.draft_revision>0 AND a.content_id IS NULL"
		if pointer == "public" {
			query = "SELECT COUNT(*) FROM published_items p LEFT JOIN article_revisions a ON a.content_id=p.content_id AND a.type_id=p.type_id AND a.revision=p.revision WHERE p.type_id=? AND a.content_id IS NULL"
		}
		var broken int
		if err = c.QueryRowContext(ctx, s.bind(query), s.id(id)).Scan(&broken); err != nil {
			return err
		}
		if broken != 0 {
			return fmt.Errorf("legacy %s pointer has no retained revision", pointer)
		}
	}
	_, err = c.ExecContext(ctx, s.bind("UPDATE hybrid_type_upgrades SET completed_at=? WHERE type_id=?"), s.now().UTC().Truncate(time.Microsecond), s.id(id))
	if err != nil {
		return err
	}
	return s.provisionPoint("upgrade.type")
}

func (s *Store) upgradeLegacyDefinitions(ctx context.Context, c *sql.Conn, id uuid.UUID, done bool) (map[int64][]FieldDefinition, error) {
	tx, err := c.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, s.bind("SELECT schema_version,definition FROM schema_versions WHERE type_id=? ORDER BY schema_version"), s.id(id))
	if err != nil {
		return nil, err
	}
	definitions := map[int64][]FieldDefinition{}
	var originalDefinition []byte
	for rows.Next() {
		var version int64
		var raw []byte
		if err = rows.Scan(&version, &raw); err != nil {
			rows.Close()
			return nil, err
		}
		var fields []FieldDefinition
		if err = json.Unmarshal(raw, &fields); err != nil {
			rows.Close()
			return nil, err
		}
		if !done {
			if version == 1 {
				originalDefinition = append([]byte(nil), raw...)
			}
			for i := range fields {
				fields[i].Filterable = true
			}
		}
		if err = validateFields(fields); err != nil {
			rows.Close()
			return nil, err
		}
		definitions[version] = fields
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	if !done {
		if len(originalDefinition) > 0 {
			if _, err = tx.ExecContext(ctx, s.bind("UPDATE hybrid_type_upgrades SET original_definition=? WHERE type_id=?"), string(originalDefinition), s.id(id)); err != nil {
				return nil, err
			}
		}
		for version, fields := range definitions {
			raw, err := json.Marshal(fields)
			if err != nil {
				return nil, err
			}
			if _, err = tx.ExecContext(ctx, s.bind("UPDATE schema_versions SET definition=? WHERE type_id=? AND schema_version=?"), string(raw), s.id(id), version); err != nil {
				return nil, err
			}
		}
		if _, err = tx.ExecContext(ctx, s.bind("UPDATE hybrid_type_upgrades SET definitions_done=TRUE WHERE type_id=?"), s.id(id)); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return definitions, nil
}

func (s *Store) legacyTableExists(ctx context.Context, c *sql.Conn, name string) (bool, error) {
	query := "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name=? AND table_type='BASE TABLE'"
	if s.engine == PostgreSQL {
		query = "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=current_schema() AND table_name=? AND table_type='BASE TABLE'"
	}
	var count int
	err := c.QueryRowContext(ctx, s.bind(query), name).Scan(&count)
	return count == 1, err
}

func (s *Store) legacySnapshotBatch(ctx context.Context, c *sql.Conn, id uuid.UUID, cursor uuid.NullUUID, revision int64) ([]Snapshot, error) {
	query := "SELECT content_id,revision,type_id,schema_version,title,slug,body,editor_id,created_at FROM " + articleTable(id)
	args := []any{}
	if cursor.Valid {
		query += " WHERE content_id>? OR (content_id=? AND revision>?)"
		args = append(args, s.id(cursor.UUID), s.id(cursor.UUID), revision)
	}
	query += " ORDER BY content_id,revision LIMIT 64"
	rows, err := c.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Snapshot{}
	for rows.Next() {
		var snap Snapshot
		var content, kind, editor uuid.NullUUID
		var body []byte
		if err = rows.Scan(&content, &snap.Revision, &kind, &snap.SchemaVersion, &snap.Title, &snap.Slug, &body, &editor, &snap.CreatedAt); err != nil {
			return nil, err
		}
		if !content.Valid || !kind.Valid || kind.UUID != id || !editor.Valid {
			return nil, errors.New("invalid legacy snapshot identity")
		}
		snap.ContentID, snap.TypeID, snap.EditorID = content.UUID, kind.UUID, editor.UUID
		snap.Body = body
		result = append(result, snap)
	}
	return result, rows.Err()
}

func (s *Store) copyLegacyBatch(ctx context.Context, tx *sql.Tx, id uuid.UUID, snaps []Snapshot, definitions map[int64][]FieldDefinition) error {
	var site uuid.UUID
	if err := tx.QueryRowContext(ctx, s.bind("SELECT site_id FROM content_types WHERE type_id=?"), s.id(id)).Scan(&site); err != nil {
		return err
	}
	for i := range snaps {
		snap := &snaps[i]
		fields, ok := definitions[snap.SchemaVersion]
		if !ok {
			return errors.New("legacy revision references missing schema")
		}
		values, err := s.legacyValues(ctx, tx, id, snap.ContentID, snap.Revision)
		if err != nil {
			return err
		}
		snap.Values = values
		encoded, err := encodeFieldValues(fields, values)
		if err != nil {
			return fmt.Errorf("invalid legacy fields: %w", err)
		}
		if !validJSON(snap.Body) {
			return errors.New("invalid legacy block document")
		}
		_, err = tx.ExecContext(ctx, s.bind("INSERT INTO article_revisions(content_id,revision,type_id,schema_version,title,slug,body,fields,editor_id,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)"), s.id(snap.ContentID), snap.Revision, s.id(id), snap.SchemaVersion, snap.Title, snap.Slug, string(snap.Body), string(encoded), s.id(snap.EditorID), snap.CreatedAt)
		if err != nil {
			return err
		}
		if err := s.recordRevisionReferenceUsage(ctx, tx, site, snap, fields, nil, nil); err != nil {
			return err
		}
		var selected, generation int64
		var visibility, state string
		err = tx.QueryRowContext(ctx, s.bind("SELECT p.revision,p.publication_generation,p.visibility,ct.provisioning_state FROM published_items p JOIN content_types ct ON ct.type_id=p.type_id WHERE p.content_id=? AND p.type_id=?"), s.id(snap.ContentID), s.id(id)).Scan(&selected, &generation, &visibility, &state)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if selected == snap.Revision && visibility == "public" && state == "active" {
			if err = s.replacePublishedFields(ctx, tx, snap, generation, fields); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) legacyValues(ctx context.Context, tx *sql.Tx, typeID, contentID uuid.UUID, revision int64) ([]FieldValue, error) {
	rows, err := tx.QueryContext(ctx, s.bind("SELECT "+projectionValueColumns+" FROM "+metadataTable(typeID)+" WHERE content_id=? AND revision=? ORDER BY ordinal,value_id"), s.id(contentID), revision)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []FieldValue{}
	for rows.Next() {
		v, err := scanProjectionValue(rows)
		if err != nil {
			return nil, err
		}
		values = append(values, v)
	}
	return values, rows.Err()
}
