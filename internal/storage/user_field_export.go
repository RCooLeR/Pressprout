package storage

import (
	"context"
	"database/sql"
	"errors"

	"github.com/google/uuid"
)

// ListAccountFieldGroups pages over the current session owner's saved fields.
// Only the session chooses the account, and the page includes no value bodies.
func (s *Store) ListAccountFieldGroups(ctx context.Context, site uuid.UUID, digest [32]byte, after string, limit int) ([]UserFieldGroupSummary, error) {
	if !validUserFieldPage(site, after, limit) || digest == [32]byte{} {
		return nil, ErrInvalid
	}
	tx, user, err := s.accountFieldSnapshot(ctx, site, digest)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT g.group_key,g.title,g.version FROM user_field_editions e
		JOIN user_field_groups g ON g.site_id=e.site_id AND g.group_key=e.group_key
		WHERE e.site_id=? AND e.user_id=? AND e.group_key>? ORDER BY e.group_key LIMIT ?`), s.id(site), s.id(user), after, limit)
	if err != nil {
		return nil, err
	}
	groups, err := scanUserFieldGroupPage(rows, limit)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return groups, nil
}

// AccountFieldEdition exports one saved group belonging to the live session
// owner. Reading one document bounds the response independently of group count.
func (s *Store) AccountFieldEdition(ctx context.Context, site uuid.UUID, digest [32]byte, key string) (UserFieldEdition, error) {
	if site == uuid.Nil || digest == [32]byte{} || !ValidOptionPageKey(key) {
		return UserFieldEdition{}, ErrInvalid
	}
	tx, user, err := s.accountFieldSnapshot(ctx, site, digest)
	if err != nil {
		return UserFieldEdition{}, err
	}
	defer tx.Rollback()
	edition, err := s.readUserFieldEdition(ctx, tx, site, user, key, true)
	if err != nil {
		return UserFieldEdition{}, err
	}
	if err := tx.Commit(); err != nil {
		return UserFieldEdition{}, err
	}
	return edition, nil
}

func (s *Store) accountFieldSnapshot(ctx context.Context, site uuid.UUID, digest [32]byte) (*sql.Tx, uuid.UUID, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, uuid.Nil, err
	}
	var user uuid.UUID
	err = tx.QueryRowContext(ctx, s.bind(`SELECT u.user_id FROM user_sessions sess
		JOIN site_users u ON u.site_id=sess.site_id AND u.user_id=sess.user_id AND u.credential_version=sess.credential_version
		WHERE sess.site_id=? AND sess.token_digest=? AND sess.expires_at>?
			AND u.username IS NOT NULL AND u.erased_at IS NULL`), s.id(site), digest[:], s.now().UTC()).Scan(&user)
	if err != nil {
		_ = tx.Rollback()
		if errors.Is(err, sql.ErrNoRows) {
			err = ErrNotFound
		}
		return nil, uuid.Nil, err
	}
	return tx, user, nil
}
