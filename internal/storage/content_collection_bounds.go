package storage

import (
	"encoding/json"
	"errors"
)

const ContentCollectionResponseLimit = 8 << 20

var ErrContentCollectionTooLarge = errors.New("content collection exceeds response bound")

// Charge each child before retaining it. Native list hydration must reject a
// whole oversized response rather than accumulate or silently truncate metadata.
type contentCollectionBudget struct{ remaining int }

func (b *contentCollectionBudget) admit(value any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	required := len(encoded) + 1
	if required > b.remaining {
		return ErrContentCollectionTooLarge
	}
	b.remaining -= required
	return nil
}
func appendCollectionValue[T any](budget *contentCollectionBudget, items *[]T, value T) error {
	if err := budget.admit(value); err != nil {
		return err
	}
	*items = append(*items, value)
	return nil
}
