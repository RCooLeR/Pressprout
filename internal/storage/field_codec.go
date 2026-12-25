package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

// Version one is a compact typed wire document, separate from public Go JSON.
// Its ceiling allows worst-case six-byte JSON escapes for the original logical
// 8MiB payload plus bounded UUID/key/type overhead for 10,000 values. MySQL-family
// deployments must configure max_allowed_packet to admit this bounded envelope.
const MaxFieldsDocumentBytes = 6*MaxSnapshotBytes + 1024*MaxFieldValues

// Native JSON engines can re-escape strings and add spaces between tokens.
// Bound the engine representation separately from the canonical write limit.
const retainedJSONExpansion = 4

type fieldDocument struct {
	Version int              `json:"version"`
	Values  []wireFieldValue `json:"values"`
}

type wireFieldValue struct {
	ID        uuid.UUID  `json:"value_id"`
	FieldID   uuid.UUID  `json:"field_id"`
	ParentID  *uuid.UUID `json:"parent_value_id,omitempty"`
	RowID     *uuid.UUID `json:"row_id,omitempty"`
	Ordinal   int64      `json:"ordinal,omitempty"`
	State     string     `json:"state"`
	Kind      string     `json:"kind"`
	Layout    *string    `json:"layout,omitempty"`
	Text      *string    `json:"text_value,omitempty"`
	Integer   *int64     `json:"integer_value,omitempty"`
	Decimal   *string    `json:"decimal_value,omitempty"`
	Boolean   *bool      `json:"boolean_value,omitempty"`
	Date      *string    `json:"date_value,omitempty"`
	Instant   *time.Time `json:"instant_value,omitempty"`
	Reference *uuid.UUID `json:"reference_value,omitempty"`
	JSON      *string    `json:"json_value,omitempty"`
	Currency  *string    `json:"currency,omitempty"`
}

// rowQueryer permits historical decoding on the caller's transaction, including
// publication, without opening a second connection or reading an active schema.
type rowQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func decodeSchemaDefinition(raw []byte) ([]FieldDefinition, error) {
	if len(raw) > retainedJSONExpansion*MaxJSONBytes || !utf8.Valid(raw) || !validUnicodeEscapes(raw) {
		return nil, fmt.Errorf("%w: invalid retained schema encoding or size", ErrInvalid)
	}
	var fields []FieldDefinition
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, fmt.Errorf("%w: malformed retained schema", ErrInvalid)
	}
	if err := validateFields(fields); err != nil {
		return nil, err
	}
	// A byte of decoded text can take at most six bytes in the Go encoding.
	// Also reserve space for always-emitted members legacy JSON could omit:
	// the parent UUID, and the UUIDs/strings within a nonzero editor tab.
	const implicitFieldBytes = 192
	if len(raw) <= (MaxJSONBytes-implicitFieldBytes*len(fields))/6 {
		return fields, nil
	}
	canonical, err := json.Marshal(fields)
	if err != nil || len(canonical) > MaxJSONBytes {
		return nil, fmt.Errorf("%w: retained schema exceeds the canonical encoding limit", ErrInvalid)
	}
	return fields, nil
}

func (s *Store) retainedSchema(ctx context.Context, q rowQueryer, typeID uuid.UUID, version int64) ([]FieldDefinition, error) {
	if typeID == uuid.Nil || version < 1 {
		return nil, ErrInvalid
	}
	var raw []byte
	const query = "SELECT definition FROM schema_versions WHERE type_id=? AND schema_version=?"
	started := time.Now()
	err := q.QueryRowContext(ctx, s.bind(query), s.id(typeID), version).Scan(&raw)
	diagnostics.SQL(ctx, "retained_schema", query, started)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return decodeSchemaDefinition(raw)
}

func (s *Store) decodeRevisionFields(ctx context.Context, q rowQueryer, typeID uuid.UUID, version int64, raw []byte) ([]FieldValue, error) {
	values, _, err := s.decodeRevisionFieldsWithSchema(ctx, q, typeID, version, raw)
	return values, err
}

func (s *Store) decodeRevisionFieldsWithSchema(ctx context.Context, q rowQueryer, typeID uuid.UUID, version int64, raw []byte) ([]FieldValue, []FieldDefinition, error) {
	fields, err := s.retainedSchema(ctx, q, typeID, version)
	if err != nil {
		return nil, nil, err
	}
	values, err := decodeFieldValues(raw)
	if err != nil {
		return nil, nil, err
	}
	ordered, err := validateValues(fields, values)
	if err != nil {
		return nil, nil, err
	}
	return ordered, fields, nil
}

// encodeFields validates the complete tree and preserves exact integer and
// decimal payloads. Instants use the same UTC microseconds as the SQL codec.
func encodeFields(fields []FieldDefinition, values []FieldValue) ([]byte, []FieldValue, error) {
	ordered, err := validateValues(fields, values)
	if err != nil {
		return nil, nil, err
	}
	if ordered == nil {
		ordered = []FieldValue{}
	}
	for i := range ordered {
		if ordered[i].Instant != nil {
			instant := ordered[i].Instant.UTC().Truncate(time.Microsecond)
			ordered[i].Instant = &instant
		}
	}
	wire := make([]wireFieldValue, len(ordered))
	for i, value := range ordered {
		wire[i] = wireFieldValue{ID: value.ID, FieldID: value.FieldID, ParentID: value.ParentID, RowID: value.RowID, Ordinal: value.Ordinal, State: value.State, Kind: value.Kind, Layout: value.Layout, Text: value.Text, Integer: value.Integer, Decimal: value.Decimal, Boolean: value.Boolean, Date: value.Date, Instant: value.Instant, Reference: value.Reference, Currency: value.Currency}
		if len(value.JSON) > 0 {
			payload := string(value.JSON)
			wire[i].JSON = &payload
		}
	}
	raw, err := json.Marshal(fieldDocument{Version: 1, Values: wire})
	if err != nil {
		return nil, nil, fmt.Errorf("%w: field encoding failed", ErrInvalid)
	}
	if len(raw) > MaxFieldsDocumentBytes {
		return nil, nil, fmt.Errorf("%w: encoded field document exceeds limit", ErrInvalid)
	}
	return raw, ordered, nil
}

// encodeFieldValues is shared by the legacy backfill and normal draft writes.
func encodeFieldValues(fields []FieldDefinition, values []FieldValue) ([]byte, error) {
	raw, _, err := encodeFields(fields, values)
	return raw, err
}

// decodeFieldValues parses the persisted array without generic float64 values.
// The caller must validateValues against its retained schema before using it.
func decodeFieldValues(raw []byte) ([]FieldValue, error) {
	if len(raw) == 0 || len(raw) > MaxFieldsDocumentBytes {
		return nil, fmt.Errorf("%w: malformed field document", ErrInvalid)
	}
	var document struct {
		Version int                `json:"version"`
		Values  decodedFieldValues `json:"values"`
	}
	if jsonv2.Unmarshal(raw, &document, jsonv2.RejectUnknownMembers(true)) != nil || document.Version != 1 || document.Values == nil {
		return nil, fmt.Errorf("%w: malformed field document", ErrInvalid)
	}
	return document.Values, nil
}

// decodedFieldValues checks the occurrence limit before decoding each object.
// The decoder rejects duplicate names and invalid Unicode in the wire document.
type decodedFieldValues []FieldValue

var wireFieldDecodeOptions = jsonv2.JoinOptions(
	jsonv2.RejectUnknownMembers(true),
	// Keep the v1 wire decoder's time parsing, which receives the raw JSON.
	jsonv2.WithUnmarshalers(jsonv2.UnmarshalFunc(func(raw []byte, instant *time.Time) error {
		return instant.UnmarshalJSON(raw)
	})),
)

func (values *decodedFieldValues) UnmarshalJSONFrom(decoder *jsontext.Decoder) error {
	if token, err := decoder.ReadToken(); err != nil || token.Kind() != '[' {
		return ErrInvalid
	}
	result := make([]FieldValue, 0)
	var wire wireFieldValue
	for kind := decoder.PeekKind(); kind != ']'; kind = decoder.PeekKind() {
		if len(result) == MaxFieldValues || kind != '{' {
			return ErrInvalid
		}
		wire = wireFieldValue{}
		if err := jsonv2.UnmarshalDecode(decoder, &wire, wireFieldDecodeOptions); err != nil {
			return err
		}
		value := FieldValue{
			ID: wire.ID, FieldID: wire.FieldID, ParentID: wire.ParentID, RowID: wire.RowID,
			Ordinal: wire.Ordinal, State: wire.State, Kind: wire.Kind, Layout: wire.Layout,
			Text: wire.Text, Integer: wire.Integer, Decimal: wire.Decimal, Boolean: wire.Boolean,
			Date: wire.Date, Instant: wire.Instant, Reference: wire.Reference, Currency: wire.Currency,
		}
		if wire.JSON != nil {
			value.JSON = json.RawMessage(*wire.JSON)
		}
		if len(result) == cap(result) {
			grown := make([]FieldValue, len(result), min(MaxFieldValues, max(16, 2*cap(result))))
			copy(grown, result)
			result = grown
		}
		result = append(result, value)
	}
	if _, err := decoder.ReadToken(); err != nil {
		return err
	}
	*values = result
	return nil
}
