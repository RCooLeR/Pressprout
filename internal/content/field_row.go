package content

import (
	"encoding/json"
	"errors"

	"github.com/google/uuid"
)

// FieldRowBinding selects a root flexible row in the block's own revision.
type FieldRowBinding struct {
	FieldID uuid.UUID `json:"field_id"`
	RowID   uuid.UUID `json:"row_id"`
}

func prepareFieldRowBlock(raw json.RawMessage) (Block, error) {
	var envelope blockEnvelope
	if err := decodeObject(raw, &envelope); err != nil || envelope.Version != 1 || len(envelope.Children) != 0 {
		return Block{}, errors.New("expected a version 1 field-row block without children")
	}
	var binding FieldRowBinding
	if err := decodeObject(envelope.Attrs, &binding); err != nil || binding.FieldID == uuid.Nil || binding.RowID == uuid.Nil {
		return Block{}, errors.New("attrs: expected field_id and row_id")
	}
	return Block{ID: envelope.ID.String(), Type: "field-row", FieldRow: &binding}, nil
}
