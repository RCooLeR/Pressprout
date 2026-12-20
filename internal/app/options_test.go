package app

import (
	"bytes"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestOptionPageInput(t *testing.T) {
	valid := []byte(`{"title":"Publication options","fields":[{"id":"c6409d6e-2287-4d0b-aa36-ec0d83d121f6","key":"label","kind":"text"}]}`)
	decoded, err := decodeOptionPageInput(valid)
	if err != nil || decoded.Title != "Publication options" || len(decoded.Fields) != 1 || decoded.Fields[0].Key != "label" {
		t.Fatalf("valid option definition decoded as %+v, %v", decoded, err)
	}
	full := append(bytes.Clone(valid), bytes.Repeat([]byte{' '}, storage.MaxFieldGroupTransferBytes-len(valid))...)
	if _, err := decodeOptionPageInput(full); err != nil {
		t.Fatal(err)
	}
	for _, input := range [][]byte{
		nil, []byte(`null`), []byte(`{"title":"Page","fields":null}`), []byte(`{"fields":[]}`),
		[]byte(`{"Title":"Page","fields":[]}`), []byte(`{"title":"Page","title":"Duplicate","fields":[]}`),
		[]byte(`{"title":"Page","fields":[],"key":"file-cannot-select-the-page"}`),
		bytes.Replace(valid, []byte(`"kind":"text"`), []byte(`"kind":"text","unknown":true`), 1),
		append(append([]byte(nil), valid...), '{', '}'), append(full, ' '),
	} {
		if _, err := decodeOptionPageInput(input); err == nil {
			t.Fatal("invalid option page definition was accepted")
		}
	}
}
