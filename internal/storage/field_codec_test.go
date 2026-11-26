package storage

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestFieldCodecExactTypedRoundTrip(t *testing.T) {
	text, decimal, currency, date := "", "99999999999999999999999999.123456789012", "USD", "2026-11-23"
	integer, boolean := int64(math.MaxInt64), false
	instant := time.Date(2026, 11, 23, 8, 9, 10, 123456789, time.FixedZone("offset", 9*60*60))
	reference := uuid.New()
	payloads := []FieldValue{{Kind: "text", Text: &text}, {Kind: "integer", Integer: &integer}, {Kind: "decimal", Decimal: &decimal}, {Kind: "price", Decimal: &decimal, Currency: &currency}, {Kind: "boolean", Boolean: &boolean}, {Kind: "date", Date: &date}, {Kind: "instant", Instant: &instant}, {Kind: "reference", Reference: &reference}, {Kind: "json", JSON: json.RawMessage(`{"integer":9007199254740993,"decimal":1.230000000000,"exponent":1e-20}`)}, {Kind: "json", JSON: json.RawMessage(`null`)}, {Kind: "json", State: "null"}}
	var fields []FieldDefinition
	for i := range payloads {
		payloads[i].ID = uuid.New()
		payloads[i].FieldID = uuid.New()
		payloads[i].Ordinal = int64(i)
		if payloads[i].State == "" {
			payloads[i].State = "scalar"
		}
		fields = append(fields, FieldDefinition{ID: payloads[i].FieldID, Key: payloads[i].FieldID.String(), Kind: payloads[i].Kind})
	}
	raw, err := encodeFieldValues(fields, payloads)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte(`"version":1`)) || !bytes.Contains(raw, []byte(`"value_id"`)) || bytes.Contains(raw, []byte(`"Text"`)) || bytes.Contains(raw, []byte(`"text_value":null`)) {
		t.Fatal("codec did not use compact versioned wire format")
	}
	// Native JSON databases may rewrite embedded decimal/exponent numbers.
	// The inner arbitrary JSON must be an opaque string in the wire document.
	var wire struct {
		Values []map[string]json.RawMessage `json:"values"`
	}
	if err = json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	var preserved string
	if err = json.Unmarshal(wire.Values[8]["json_value"], &preserved); err != nil || !strings.Contains(preserved, "9007199254740993") || !strings.Contains(preserved, "1.230000000000") || !strings.Contains(preserved, "1e-20") {
		t.Fatal("native JSON could reinterpret raw numeric payload", err)
	}
	decoded, err := decodeFieldValues(raw)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err = validateValues(fields, decoded)
	if err != nil {
		t.Fatal(err)
	}
	if len(decoded) != len(payloads) || *decoded[0].Text != "" || *decoded[1].Integer != math.MaxInt64 || *decoded[2].Decimal != decimal || *decoded[3].Currency != currency || *decoded[4].Boolean || *decoded[5].Date != date || *decoded[7].Reference != reference {
		t.Fatal("typed payload changed")
	}
	if !decoded[6].Instant.Equal(instant.UTC().Truncate(time.Microsecond)) || decoded[6].Instant.Location() != time.UTC {
		t.Fatal("instant codec differs from prior SQL UTC/microsecond semantics")
	}
	if string(decoded[8].JSON) != `{"decimal":1.230000000000,"exponent":1e-20,"integer":9007199254740993}` {
		t.Fatalf("raw JSON numbers changed: %s", decoded[8].JSON)
	}
	if string(decoded[9].JSON) != "null" || decoded[10].State != "null" || len(decoded[10].JSON) != 0 {
		t.Fatal("scalar JSON null and explicit field null collapsed")
	}
	for i, value := range decoded {
		if value.ID != payloads[i].ID || value.FieldID != payloads[i].FieldID || value.Ordinal != int64(i) {
			t.Fatal("stable identity or order changed")
		}
	}
	if instant.Nanosecond() != 123456789 {
		t.Fatal("encoding mutated caller instant")
	}
}

func TestFieldCodecNestedRowsAndRetainedDefinition(t *testing.T) {
	fields, values := nestedFixture(500)
	raw, err := encodeFieldValues(fields, values)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := decodeFieldValues(raw)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err = validateValues(fields, decoded)
	if err != nil {
		t.Fatal(err)
	}
	if len(decoded) != 1000 {
		t.Fatal("nested values lost")
	}
	for i := 0; i < 500; i++ {
		parent, child := decoded[i*2], decoded[i*2+1]
		if parent.ID != values[i*2+1].ID || *parent.RowID != *values[i*2+1].RowID || *child.ParentID != parent.ID || child.ID != values[i*2].ID {
			t.Fatal("nested row identity changed")
		}
	}
	newer := append([]FieldDefinition(nil), fields...)
	newer[1].Kind = "integer"
	if _, err = validateValues(newer, decoded); !errors.Is(err, ErrInvalid) {
		t.Fatal("incompatible current schema reinterpreted historical payload")
	}
	legacy, err := decodeSchemaDefinition([]byte(`[{"id":"` + fields[0].ID.String() + `","key":"rows","kind":"container","layout":"repeater"}]`))
	if err != nil || legacy[0].Filterable {
		t.Fatal("new declaration unexpectedly filterable", err)
	}
}

func BenchmarkDecodeFieldValues500Rows(b *testing.B) {
	fields, values := nestedFixture(500)
	raw, err := encodeFieldValues(fields, values)
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	for b.Loop() {
		decoded, err := decodeFieldValues(raw)
		if err != nil || len(decoded) != len(values) {
			b.Fatalf("decoded %d values: %v", len(decoded), err)
		}
	}
}

func TestFieldCodecRejectsMalformedDocuments(t *testing.T) {
	for _, raw := range []string{`null`, `[]`, `{"version":2,"values":[]}`, `{"version":1}`, `{"values":null,"version":1}`, `{"version":1,"version":1,"values":[]}`, `{"version":1,"values":[{"kind":"text","kind":"integer"}]}`, `{"version":1,"values":[{"Kind":"text"}]}`, `{"version":1,"values":[{"unknown":1}]}`, `{"version":1,"values":[{"integer_value":9223372036854775808}]}`, `{"version":1,"values":[{"integer_value":1.5}]}`, `{"version":1,"values":[{"decimal_value":1.23}]}`, `{"version":1,"values":[]} {}`, `{"version":1,"values":[{"text_value":"\ud800"}]}`} {
		if _, err := decodeFieldValues([]byte(raw)); !errors.Is(err, ErrInvalid) {
			t.Errorf("malformed document accepted: %s", raw)
		}
	}
	if values, err := decodeFieldValues([]byte(`{"values":[],"version":1}`)); err != nil || len(values) != 0 {
		t.Fatal("MySQL reordered envelope keys were rejected", err)
	}
	raw := `{"version":1,"values":[` + strings.TrimSuffix(strings.Repeat(`{},`, MaxFieldValues+1), ",") + `]}`
	if _, err := decodeFieldValues([]byte(raw)); !errors.Is(err, ErrInvalid) {
		t.Fatal("wire node count limit missing")
	}
}

func TestFieldCodecStrictWireAndIndependentPayload(t *testing.T) {
	for _, raw := range []string{
		`{"Version":1,"values":[]}`,
		`{"version":1,"valu\u0065s":[],"values":[]}`,
		`{"version":1,"values":[{"kind":"text","k\u0069nd":"integer"}]}`,
		`{"version":1,"values":[null]}`,
		`{"version":1,"values":[{"integer_value":1e0}]}`,
		"{\"version\":1,\"values\":[{\"text_value\":\"\xff\"}]}",
	} {
		if _, err := decodeFieldValues([]byte(raw)); !errors.Is(err, ErrInvalid) {
			t.Errorf("malformed document accepted: %q", raw)
		}
	}

	// Preserve UUID text decoding, offset timestamps, and opaque JSON bytes.
	raw := []byte(`{"version":1,"values":[{"value_id":"01900000000070008000000000000001","instant_value":"2026-11-23T08:09:10.123456+09:00","text_value":"keep","json_value":" { \"n\": 1.2300e-20 } "}]}`)
	values, err := decodeFieldValues(raw)
	if err != nil || len(values) != 1 {
		t.Fatalf("decoding wire value: %v", err)
	}
	clear(raw)
	value := values[0]
	wantID := uuid.MustParse("01900000-0000-7000-8000-000000000001")
	wantInstant := time.Date(2026, 11, 22, 23, 9, 10, 123456000, time.UTC)
	if value.ID != wantID || value.Instant == nil || !value.Instant.Equal(wantInstant) ||
		value.Text == nil || *value.Text != "keep" || string(value.JSON) != ` { "n": 1.2300e-20 } ` {
		t.Fatalf("decoded payload changed: %+v, JSON %q", value, value.JSON)
	}
}

func TestFieldCodecPreservesEscapedNearBoundaryPayload(t *testing.T) {
	// Control bytes were valid SQL text before the JSON layout. Their six-byte
	// escapes must not consume the old logical payload allowance.
	text := strings.Repeat("\x01", MaxSnapshotBytes-1024)
	id := uuid.New()
	fields := []FieldDefinition{{ID: id, Key: "large", Kind: "text"}}
	values := []FieldValue{{ID: uuid.New(), FieldID: id, State: "scalar", Kind: "text", Text: &text}}
	raw, err := encodeFieldValues(fields, values)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) <= MaxSnapshotBytes || len(raw) > MaxFieldsDocumentBytes {
		t.Fatal("wire ceiling did not allow bounded JSON expansion")
	}
	decoded, err := decodeFieldValues(raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = validateValues(fields, decoded); err != nil || len(decoded) != 1 || *decoded[0].Text != text {
		t.Fatal("formerly valid escaped payload lost", err)
	}
}
