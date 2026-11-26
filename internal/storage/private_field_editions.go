package storage

import (
	"context"
	"database/sql"
	"errors"
)

type privateFieldEditionStatements struct {
	version string
	insert  string
	update  string
}

// The caller locks the parent definition and the scope owner before saving.
// The edition lock and unique key also order simultaneous initial saves.
func (s *Store) savePrivateFieldValues(ctx context.Context, tx *sql.Tx, statements privateFieldEditionStatements,
	key []any, expected int64, definition []FieldDefinition, values []FieldValue) ([]FieldValue, error) {
	var current int64
	err := tx.QueryRowContext(ctx, s.bind(statements.version+` FOR UPDATE`), key...).Scan(&current)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if current != expected {
		return nil, ErrConflict
	}
	raw, ordered, err := encodeFields(definition, values)
	if err != nil {
		return nil, err
	}
	if expected == 0 {
		_, err = tx.ExecContext(ctx, s.bind(statements.insert), append(key, expected+1, string(raw))...)
		if uniqueViolation(err) {
			return nil, ErrConflict
		}
	} else {
		_, err = tx.ExecContext(ctx, s.bind(statements.update), append([]any{expected + 1, string(raw)}, key...)...)
	}
	if err != nil {
		return nil, err
	}
	return ordered, nil
}
