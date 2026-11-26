package storage

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ErrForbidden means the actor's current site grant does not allow the operation.
var ErrForbidden = errors.New("site grant does not allow this operation")

// ManagedSiteUser is the operator-facing account identity and current grant.
type ManagedSiteUser struct {
	UserID                 uuid.UUID
	Username, Role, Locale string
	ObjectID               uuid.UUID
	Version                int64
}

const managedUserColumns = `user_id,username,COALESCE(custom_role,role),locale,object_id,credential_version`

func scanManagedSiteUser(row interface{ Scan(...any) error }) (ManagedSiteUser, error) {
	var user ManagedSiteUser
	var object uuid.NullUUID
	err := row.Scan(&user.UserID, &user.Username, &user.Role, &user.Locale, &object, &user.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return ManagedSiteUser{}, ErrNotFound
	}
	user.ObjectID = object.UUID
	return user, err
}

func validUserListKey(value string) bool {
	if len(value) > 64 {
		return false
	}
	for i := range len(value) {
		if value[i] < ' ' || value[i] > '~' {
			return false
		}
	}
	return true
}

func (s *Store) requireUserAdministrator(ctx context.Context, tx *sql.Tx, siteID, actorID uuid.UUID) error {
	grant, err := s.lockSiteUserGrant(ctx, tx, siteID, actorID)
	if errors.Is(err, ErrNotFound) || (err == nil && !grant.Allows("site.operate", "", uuid.Nil)) {
		return ErrForbidden
	}
	return err
}

// ListManagedSiteUsers pages live site accounts in username order without exposing verifiers.
func (s *Store) ListManagedSiteUsers(ctx context.Context, siteID, actorID uuid.UUID, after, prefix string, limit int) ([]ManagedSiteUser, error) {
	if siteID == uuid.Nil || actorID == uuid.Nil || !validUserListKey(after) || !validUserListKey(prefix) || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	query := `SELECT ` + managedUserColumns + ` FROM site_users WHERE site_id=? AND username>? AND erased_at IS NULL`
	args := []any{s.id(siteID), after}
	if prefix != "" {
		// Usernames use a binary collation. Bound the indexed range by the
		// next ASCII prefix so SQL pattern characters remain literal.
		prefix = strings.ToLower(prefix)
		last := len(prefix) - 1
		upper := prefix[:last] + string(rune(prefix[last]+1))
		query += ` AND username>=? AND username<?`
		args = append(args, prefix, upper)
	}
	query += ` ORDER BY username LIMIT ?`
	args = append(args, limit)
	var users []ManagedSiteUser
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.requireUserAdministrator(ctx, tx, siteID, actorID); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, s.bind(query), args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		users = make([]ManagedSiteUser, 0, limit)
		for rows.Next() {
			user, err := scanManagedSiteUser(rows)
			if err != nil {
				return err
			}
			users = append(users, user)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return users, nil
}

// SetManagedSiteUserGrant updates an immutable account ID and expires its sessions.
func (s *Store) SetManagedSiteUserGrant(ctx context.Context, siteID, actorID, userID uuid.UUID, expected int64, grant UserGrant) (ManagedSiteUser, error) {
	if siteID == uuid.Nil || actorID == uuid.Nil || userID == uuid.Nil || expected < 1 || expected == math.MaxInt64 ||
		(grant.Role == "admin" && (grant.Locale != "" || grant.ObjectID != uuid.Nil)) || (grant.Role == "translator" && grant.Locale == "") {
		return ManagedSiteUser{}, ErrInvalid
	}
	if grant.Locale != "" {
		locale, err := CanonicalLocale(grant.Locale)
		if err != nil || locale == "und" {
			return ManagedSiteUser{}, ErrInvalid
		}
		grant.Locale = locale
	}
	builtIn, custom, err := persistedRole(grant.Role)
	if err != nil {
		return ManagedSiteUser{}, err
	}
	var result ManagedSiteUser
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		// Match CLI grant writes and erasure. Lock before authorizing or
		// counting administrators, but advance only for an accepted change.
		var generation int64
		err := tx.QueryRowContext(ctx, s.bind(`SELECT generation FROM dependency_generations
			WHERE site_id=? AND scope='access' AND scope_key='' FOR UPDATE`), s.id(siteID)).Scan(&generation)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrForbidden
		}
		if err != nil {
			return err
		}
		if err = s.requireUserAdministrator(ctx, tx, siteID, actorID); err != nil {
			return err
		}
		site, user := s.id(siteID), s.id(userID)
		result, err = scanManagedSiteUser(tx.QueryRowContext(ctx, s.bind(`SELECT `+managedUserColumns+` FROM site_users
			WHERE site_id=? AND user_id=? AND username IS NOT NULL AND erased_at IS NULL FOR UPDATE`), site, user))
		if err != nil {
			return err
		}
		if result.Version != expected {
			return ErrConflict
		}
		if result.Role == grant.Role && result.Locale == grant.Locale && result.ObjectID == grant.ObjectID {
			return nil
		}
		if result.Role == "admin" && result.Locale == "" && result.ObjectID == uuid.Nil && grant.Role != "admin" {
			if err = s.requireOtherAdministrator(ctx, tx, site, user); err != nil {
				return err
			}
		}
		if err = s.requireSiteRole(ctx, tx, siteID, custom); errors.Is(err, ErrNotFound) {
			return ErrInvalid
		} else if err != nil {
			return err
		}
		if grant.ObjectID != uuid.Nil {
			var locale string
			err = tx.QueryRowContext(ctx, s.bind(`SELECT locale FROM content_items WHERE site_id=? AND content_id=?`), site, s.id(grant.ObjectID)).Scan(&locale)
			if errors.Is(err, sql.ErrNoRows) || (err == nil && grant.Locale != "" && grant.Locale != locale) {
				return ErrInvalid
			}
			if err != nil {
				return err
			}
		}
		if err = s.advanceAccess(ctx, tx, siteID, false); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind(`UPDATE site_users SET role=?,custom_role=?,locale=?,object_id=?,
			credential_version=credential_version+1 WHERE site_id=? AND user_id=?`), builtIn, custom, grant.Locale, s.nullableID(grant.ObjectID), site, user); err != nil {
			return err
		}
		if err = s.clearAccountPasswordReset(ctx, tx, siteID, userID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind(`DELETE FROM user_sessions WHERE site_id=? AND user_id=?`), site, user); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind(`INSERT INTO site_user_grant_changes
			(site_id,user_id,version,actor_id,changed_at,before_role,before_locale,before_object_id,after_role,after_locale,after_object_id)
			VALUES (?,?,?,?,?,?,?,?,?,?,?)`), site, user, result.Version+1, s.id(actorID), s.now().UTC().Truncate(time.Microsecond),
			result.Role, result.Locale, s.nullableID(result.ObjectID), grant.Role, grant.Locale, s.nullableID(grant.ObjectID)); err != nil {
			return err
		}
		result.Role, result.Locale, result.ObjectID = grant.Role, grant.Locale, grant.ObjectID
		result.Version++
		return nil
	})
	if err != nil {
		return ManagedSiteUser{}, err
	}
	return result, nil
}

// ManagedGrantChange records a change made through managed site access.
type ManagedGrantChange struct {
	Version       int64
	ActorID       uuid.UUID
	ChangedAt     time.Time
	Before, After UserGrant
}

// ManagedUserGrantHistory pages managed grant changes in descending version order.
func (s *Store) ManagedUserGrantHistory(ctx context.Context, siteID, actorID, userID uuid.UUID, before int64, limit int) ([]ManagedGrantChange, error) {
	if siteID == uuid.Nil || actorID == uuid.Nil || userID == uuid.Nil || before < 0 || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	site, user := s.id(siteID), s.id(userID)
	query := `SELECT version,actor_id,changed_at,before_role,before_locale,before_object_id,after_role,after_locale,after_object_id
		FROM site_user_grant_changes WHERE site_id=? AND user_id=?`
	args := []any{site, user}
	if before != 0 {
		query += ` AND version<?`
		args = append(args, before)
	}
	query += ` ORDER BY version DESC LIMIT ?`
	args = append(args, limit)
	var changes []ManagedGrantChange
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.requireUserAdministrator(ctx, tx, siteID, actorID); err != nil {
			return err
		}
		var exists bool
		err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM site_users
			WHERE site_id=? AND user_id=? AND username IS NOT NULL AND erased_at IS NULL)`), site, user).Scan(&exists)
		if err != nil {
			return err
		}
		if !exists {
			return ErrNotFound
		}
		rows, err := tx.QueryContext(ctx, s.bind(query), args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		changes = make([]ManagedGrantChange, 0, limit)
		for rows.Next() {
			var change ManagedGrantChange
			var beforeObject, afterObject uuid.NullUUID
			if err := rows.Scan(&change.Version, &change.ActorID, &change.ChangedAt, &change.Before.Role, &change.Before.Locale,
				&beforeObject, &change.After.Role, &change.After.Locale, &afterObject); err != nil {
				return err
			}
			change.ChangedAt = change.ChangedAt.UTC()
			change.Before.ObjectID, change.After.ObjectID = beforeObject.UUID, afterObject.UUID
			changes = append(changes, change)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return changes, nil
}
