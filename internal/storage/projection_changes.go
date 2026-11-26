package storage

import (
	"bytes"
	"strings"

	"github.com/google/uuid"
)

// sparseProjectionChanges identifies scalar payloads to replace in already
// validated projections. A coordinate change requires rebuilding the tree.
func sparseProjectionChanges(previous, next []FieldValue) (changed []FieldValue, eligible bool) {
	if len(previous) != len(next) {
		return nil, false
	}

	byID := make(map[uuid.UUID]int, len(previous))
	for i, value := range previous {
		if _, exists := byID[value.ID]; value.ID == uuid.Nil || exists {
			return nil, false
		}
		byID[value.ID] = i
	}

	// Limit both the fraction replaced and the number of IDs bound by the
	// leaf delete. Broad edits use the existing batched replacement path.
	limit := min(100, max(1, len(next)/8))
	for _, value := range next {
		i, exists := byID[value.ID]
		if !exists {
			return nil, false
		}
		delete(byID, value.ID)
		prior := previous[i]
		if prior.FieldID != value.FieldID || prior.Ordinal != value.Ordinal ||
			prior.State != value.State || prior.Kind != value.Kind ||
			!sameProjectionPointer(prior.ParentID, value.ParentID) ||
			!sameProjectionPointer(prior.RowID, value.RowID) ||
			!sameProjectionPointer(prior.Layout, value.Layout) {
			return nil, false
		}
		if sameProjectionPayload(prior, value) {
			continue
		}
		if value.State != "scalar" || value.Kind == "container" || len(changed) == limit {
			return nil, false
		}
		changed = append(changed, value)
	}
	return changed, true
}

func sameProjectionPayload(a, b FieldValue) bool {
	sameInstant := a.Instant == b.Instant ||
		(a.Instant != nil && b.Instant != nil && a.Instant.Equal(*b.Instant))
	sameDecimal := sameProjectionPointer(a.Decimal, b.Decimal) ||
		(a.Decimal != nil && b.Decimal != nil && projectionDecimal(*a.Decimal) == projectionDecimal(*b.Decimal))
	return sameInstant && sameDecimal &&
		sameProjectionPointer(a.Text, b.Text) &&
		sameProjectionPointer(a.Integer, b.Integer) &&
		sameProjectionPointer(a.Boolean, b.Boolean) &&
		sameProjectionPointer(a.Date, b.Date) &&
		sameProjectionPointer(a.Reference, b.Reference) &&
		sameProjectionPointer(a.Currency, b.Currency) &&
		bytes.Equal(a.JSON, b.JSON)
}

func sameProjectionPointer[T comparable](a, b *T) bool {
	return a == b || (a != nil && b != nil && *a == *b)
}

// SQL DECIMAL can pad the fractional part and normalize negative zero.
func projectionDecimal(value string) string {
	if dot := strings.IndexByte(value, '.'); dot >= 0 {
		fraction := strings.TrimRight(value[dot+1:], "0")
		if fraction == "" {
			value = value[:dot]
		} else {
			value = value[:dot+1+len(fraction)]
		}
	}
	if value == "-0" {
		return "0"
	}
	return value
}
