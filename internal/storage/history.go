package storage

import (
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// HistoryPage continues a newest-first list with a stable tie-breaker for
// entries recorded in the same database microsecond.
type HistoryPage[T any] struct {
	Items []T    `json:"items"`
	Next  string `json:"next,omitempty"`
}

// InventoryPageSize bounds one management response. A lookahead row supplies
// the continuation without a second count query.
const InventoryPageSize = 100

func inventoryPage[T any](items []T, cursor func(T) string) HistoryPage[T] {
	if len(items) <= InventoryPageSize {
		return HistoryPage[T]{Items: items}
	}
	return HistoryPage[T]{Items: items[:InventoryPageSize], Next: cursor(items[InventoryPageSize-1])}
}

func historyCursor(at time.Time, id uuid.UUID) string {
	return strconv.FormatInt(at.UnixMicro(), 10) + "_" + id.String()
}

func parseHistoryCursor(value string) (time.Time, uuid.UUID, error) {
	stamp, key, ok := strings.Cut(value, "_")
	micros, err := strconv.ParseInt(stamp, 10, 64)
	id, idErr := uuid.Parse(key)
	at := time.UnixMicro(micros).UTC()
	if !ok || err != nil || idErr != nil || id == uuid.Nil || at.Year() < 1000 || at.Year() > 9999 || historyCursor(at, id) != value {
		return time.Time{}, uuid.Nil, ErrInvalid
	}
	return at, id, nil
}
