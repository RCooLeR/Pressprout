package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"

	"github.com/google/uuid"
)

// UserFieldGroupSummary identifies a site-owned private user field group.
type UserFieldGroupSummary struct {
	Key     string `json:"key"`
	Title   string `json:"title"`
	Version int64  `json:"version"`
}

// UserFieldGroupDefinition is shared by all accounts on the site.
type UserFieldGroupDefinition struct {
	UserFieldGroupSummary
	Fields []FieldDefinition `json:"fields"`
}

// UserFieldEdition contains one live account's saved values. Version zero
// identifies an edition that has never been saved.
type UserFieldEdition struct {
	Group   UserFieldGroupDefinition `json:"group"`
	UserID  uuid.UUID                `json:"user_id"`
	Version int64                    `json:"version"`
	Values  []FieldValue             `json:"values"`
}

const readUserFieldGroup = `SELECT title,version,definition FROM user_field_groups WHERE site_id=? AND group_key=?`

func userFieldGroup(key string) UserFieldGroupDefinition {
	return UserFieldGroupDefinition{UserFieldGroupSummary: UserFieldGroupSummary{Key: key}}
}

func scanUserFieldGroup(key string, row *sql.Row) (UserFieldGroupDefinition, error) {
	group := userFieldGroup(key)
	var raw []byte
	err := row.Scan(&group.Title, &group.Version, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return UserFieldGroupDefinition{}, ErrNotFound
	}
	if err != nil {
		return UserFieldGroupDefinition{}, err
	}
	group.Fields, err = decodePrivateFieldDefinition(raw)
	return group, err
}

// DefineUserFieldGroup creates or updates an operator-owned definition.
// A schema change must preserve every live account's saved values.
func (s *Store) DefineUserFieldGroup(ctx context.Context, site uuid.UUID, expected int64,
	def UserFieldGroupDefinition) (UserFieldGroupDefinition, error) {
	if site == uuid.Nil || !ValidOptionPageKey(def.Key) || !validOptionPageTitle(def.Title) ||
		expected < 0 || expected == math.MaxInt64 {
		return UserFieldGroupDefinition{}, ErrInvalid
	}
	if def.Fields == nil {
		def.Fields = []FieldDefinition{}
	}
	raw, err := encodePrivateFieldDefinition(def.Fields)
	if err != nil {
		return UserFieldGroupDefinition{}, err
	}
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		def.Version = expected + 1
		if expected == 0 {
			_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO user_field_groups(site_id,group_key,title,version,definition)
				VALUES (?,?,?,?,?)`), s.id(site), def.Key, def.Title, def.Version, string(raw))
			if uniqueViolation(err) {
				return ErrConflict
			}
			return err
		}
		current, err := scanUserFieldGroup(def.Key,
			tx.QueryRowContext(ctx, s.bind(readUserFieldGroup+` FOR UPDATE`), s.id(site), def.Key))
		if errors.Is(err, ErrNotFound) || (err == nil && current.Version != expected) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		old, err := json.Marshal(current.Fields)
		if err != nil {
			return err
		}
		if !bytes.Equal(old, raw) {
			if err := s.verifyCompatibleUserFieldEditions(ctx, tx, site, def); err != nil {
				return err
			}
		} else if current.Title == def.Title {
			def.Version = expected
			return nil
		}
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE user_field_groups SET title=?,version=?,definition=? WHERE site_id=? AND group_key=?`),
			def.Title, def.Version, string(raw), s.id(site), def.Key)
		return err
	})
	if err != nil {
		return UserFieldGroupDefinition{}, err
	}
	return def, nil
}

func (s *Store) verifyCompatibleUserFieldEditions(ctx context.Context, tx *sql.Tx, site uuid.UUID, def UserFieldGroupDefinition) error {
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT e.fields FROM user_field_editions e
		JOIN site_users u ON u.site_id=e.site_id AND u.user_id=e.user_id AND u.erased_at IS NULL AND u.username IS NOT NULL
		WHERE e.site_id=? AND e.group_key=? ORDER BY e.user_id`), s.id(site), def.Key)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return err
		}
		if _, err := decodePrivateFieldValues(def.Fields, raw); err != nil {
			return fmt.Errorf("%w: user field group %q is incompatible with a saved edition", ErrConflict, def.Key)
		}
	}
	return rows.Err()
}

// ListUserFieldGroups pages over the site's definitions in key order.
func (s *Store) ListUserFieldGroups(ctx context.Context, site uuid.UUID, after string, limit int) ([]UserFieldGroupSummary, error) {
	if !validUserFieldPage(site, after, limit) {
		return nil, ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT group_key,title,version FROM user_field_groups
		WHERE site_id=? AND group_key>? ORDER BY group_key LIMIT ?`), s.id(site), after, limit)
	if err != nil {
		return nil, err
	}
	return scanUserFieldGroupPage(rows, limit)
}

func validUserFieldPage(site uuid.UUID, after string, limit int) bool {
	return site != uuid.Nil && (after == "" || ValidOptionPageKey(after)) && limit >= 1 && limit <= 101
}

func scanUserFieldGroupPage(rows *sql.Rows, limit int) ([]UserFieldGroupSummary, error) {
	defer rows.Close()
	groups := make([]UserFieldGroupSummary, 0, limit)
	for rows.Next() {
		var group UserFieldGroupSummary
		if err := rows.Scan(&group.Key, &group.Title, &group.Version); err != nil {
			return nil, err
		}
		groups = append(groups, group)
	}
	return groups, rows.Err()
}

// UserFieldEdition reads the current definition and one live account's values.
func (s *Store) UserFieldEdition(ctx context.Context, site, user uuid.UUID, key string) (UserFieldEdition, error) {
	if site == uuid.Nil || user == uuid.Nil || !ValidOptionPageKey(key) {
		return UserFieldEdition{}, ErrInvalid
	}
	return s.readUserFieldEdition(ctx, s.db, site, user, key, false)
}

func (s *Store) readUserFieldEdition(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, site, user uuid.UUID, key string, savedOnly bool) (UserFieldEdition, error) {
	query := `SELECT g.title,g.version,g.definition,e.version,e.fields FROM user_field_groups g
		JOIN site_users u ON u.site_id=g.site_id AND u.user_id=? AND u.erased_at IS NULL AND u.username IS NOT NULL
		LEFT JOIN user_field_editions e ON e.site_id=g.site_id AND e.group_key=g.group_key AND e.user_id=u.user_id
		WHERE g.site_id=? AND g.group_key=?`
	if savedOnly {
		query += ` AND e.version IS NOT NULL`
	}
	edition := UserFieldEdition{Group: userFieldGroup(key), UserID: user, Values: []FieldValue{}}
	var definition, values []byte
	var version sql.NullInt64
	err := db.QueryRowContext(ctx, s.bind(query), s.id(user), s.id(site), key).
		Scan(&edition.Group.Title, &edition.Group.Version, &definition, &version, &values)
	if errors.Is(err, sql.ErrNoRows) {
		return UserFieldEdition{}, ErrNotFound
	}
	if err != nil {
		return UserFieldEdition{}, err
	}
	edition.Group.Fields, err = decodePrivateFieldDefinition(definition)
	if err == nil && version.Valid {
		edition.Version = version.Int64
		edition.Values, err = decodePrivateFieldValues(edition.Group.Fields, values)
	}
	if err != nil {
		return UserFieldEdition{}, err
	}
	return edition, nil
}

// SaveUserFieldEdition revalidates and locks the live operator session, checks
// both versions and holds the subject's user row against concurrent erasure.
func (s *Store) SaveUserFieldEdition(ctx context.Context, site, actor uuid.UUID, digest [32]byte, user uuid.UUID, key string,
	expected, schemaVersion int64, values []FieldValue) (UserFieldEdition, error) {
	if site == uuid.Nil || actor == uuid.Nil || user == uuid.Nil || digest == [32]byte{} || !ValidOptionPageKey(key) ||
		expected < 0 || expected == math.MaxInt64 || schemaVersion < 1 {
		return UserFieldEdition{}, ErrInvalid
	}
	share := " FOR SHARE"
	if s.engine != PostgreSQL {
		share = " LOCK IN SHARE MODE"
	}
	edition := UserFieldEdition{UserID: user, Version: expected + 1}
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, _, err := s.lockSessionGrant(ctx, tx, site, actor, digest)
		if errors.Is(err, ErrNotFound) || (err == nil && !grant.Allows("site.operate", "", uuid.Nil)) {
			return ErrForbidden
		}
		if err != nil {
			return err
		}
		group, err := scanUserFieldGroup(key, tx.QueryRowContext(ctx, s.bind(readUserFieldGroup+share), s.id(site), key))
		if err != nil {
			return err
		}
		if group.Version != schemaVersion {
			return ErrConflict
		}
		var found int
		err = tx.QueryRowContext(ctx, s.bind(`SELECT 1 FROM site_users
			WHERE site_id=? AND user_id=? AND erased_at IS NULL AND username IS NOT NULL`+share), s.id(site), s.id(user)).Scan(&found)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		const keyWhere = ` WHERE site_id=? AND user_id=? AND group_key=?`
		edition.Group = group
		edition.Values, err = s.savePrivateFieldValues(ctx, tx, privateFieldEditionStatements{
			version: `SELECT version FROM user_field_editions` + keyWhere,
			insert:  `INSERT INTO user_field_editions(site_id,user_id,group_key,version,fields) VALUES (?,?,?,?,?)`,
			update:  `UPDATE user_field_editions SET version=?,fields=?` + keyWhere,
		}, []any{s.id(site), s.id(user), key}, expected, group.Fields, values)
		return err
	})
	if err != nil {
		return UserFieldEdition{}, err
	}
	return edition, nil
}

// VerifyUserFields rejects invalid records and any edition retained for a
// missing or erased account before a native restore can release maintenance.
func (s *Store) VerifyUserFields(ctx context.Context) error {
	var orphan bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM user_field_editions e
		LEFT JOIN user_field_groups g ON g.site_id=e.site_id AND g.group_key=e.group_key
		LEFT JOIN site_users u ON u.site_id=e.site_id AND u.user_id=e.user_id AND u.erased_at IS NULL AND u.username IS NOT NULL
		WHERE g.site_id IS NULL OR u.user_id IS NULL)`).Scan(&orphan); err != nil {
		return err
	}
	if orphan {
		return errors.New("retained user field edition has no matching group or live account")
	}
	rows, err := s.db.QueryContext(ctx, `SELECT g.site_id,g.group_key,g.title,g.version,g.definition,e.version,e.fields
		FROM user_field_groups g LEFT JOIN user_field_editions e ON e.site_id=g.site_id AND e.group_key=g.group_key
		ORDER BY g.site_id,g.group_key,e.user_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var lastSite uuid.UUID
	var lastKey string
	var fields []FieldDefinition
	for rows.Next() {
		var site uuid.UUID
		var key, title string
		var groupVersion int64
		var editionVersion sql.NullInt64
		var definition, values []byte
		if err := rows.Scan(&site, &key, &title, &groupVersion, &definition, &editionVersion, &values); err != nil {
			return err
		}
		if site != lastSite || key != lastKey {
			if site == uuid.Nil || !ValidOptionPageKey(key) || !validOptionPageTitle(title) || groupVersion < 1 {
				return errors.New("invalid retained user field group identity or version")
			}
			fields, err = decodePrivateFieldDefinition(definition)
			if err != nil {
				return fmt.Errorf("invalid retained user field group definition: %w", err)
			}
			lastSite, lastKey = site, key
		}
		if editionVersion.Valid {
			if editionVersion.Int64 < 1 {
				return errors.New("invalid retained user field edition version")
			}
			if _, err := decodePrivateFieldValues(fields, values); err != nil {
				return fmt.Errorf("invalid retained user field values: %w", err)
			}
		}
	}
	return rows.Err()
}
