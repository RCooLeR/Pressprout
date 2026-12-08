package storage

import (
	"context"
	"database/sql"
	jsonv2 "encoding/json/v2"
	"fmt"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/pkg/extension"
)

const maxModuleOverrides = 64
const maxModuleOverrideBytes = maxModuleOverrides * 80

func decodeModuleOverrides(raw sql.NullString) (map[string]int64, error) {
	if !raw.Valid {
		return nil, nil
	}
	if len(raw.String) > maxModuleOverrideBytes {
		return nil, fmt.Errorf("%w: module overrides exceed size limit", ErrInvalid)
	}
	// The strict decoder rejects duplicate keys and malformed UTF-8 while
	// reading the bounded integer map directly, including on a cold render.
	var values map[string]int64
	if err := jsonv2.Unmarshal([]byte(raw.String), &values); err != nil || len(values) == 0 || len(values) > maxModuleOverrides {
		return nil, fmt.Errorf("%w: invalid revision module overrides", ErrInvalid)
	}
	for key, value := range values {
		if err := validateModuleOverride(key, &value); err != nil {
			return nil, err
		}
	}
	return values, nil
}

func validateModuleOverride(key string, value *int64) error {
	if !extension.ValidProjectionFieldID(key) {
		return fmt.Errorf("%w: invalid module override key", ErrInvalid)
	}
	if value != nil && (*value < extension.MinProjectionFieldValue || *value > extension.MaxProjectionFieldValue) {
		return fmt.Errorf("%w: module override is outside the supported range", ErrInvalid)
	}
	return nil
}

func (s *Store) applyModuleOverrides(ctx context.Context, tx *sql.Tx, typeID uuid.UUID, values map[string]int64, patch map[string]*int64) (map[string]int64, error) {
	if len(patch) == 0 {
		return values, nil
	}
	if len(patch) > maxModuleOverrides {
		return nil, fmt.Errorf("%w: too many module override changes", ErrInvalid)
	}
	for key, value := range patch {
		if err := validateModuleOverride(key, value); err != nil {
			return nil, err
		}
	}
	var typeKey string
	if err := tx.QueryRowContext(ctx, s.bind("SELECT api_key FROM content_types WHERE type_id=?"), s.id(typeID)).Scan(&typeKey); err != nil {
		return nil, err
	}
	if err := s.validateModuleOverrides(ctx, tx, typeKey, patch); err != nil {
		return nil, err
	}
	if values == nil {
		values = make(map[string]int64, len(patch))
	}
	for key, value := range patch {
		if value == nil {
			delete(values, key)
		} else {
			values[key] = *value
		}
	}
	if len(values) > maxModuleOverrides {
		return nil, fmt.Errorf("%w: too many module overrides", ErrInvalid)
	}
	if len(values) == 0 {
		return nil, nil
	}
	return values, nil
}
