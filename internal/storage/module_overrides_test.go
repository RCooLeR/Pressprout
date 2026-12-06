package storage

import (
	"database/sql"
	"errors"
	"testing"
)

func TestModuleOverrideDocument(t *testing.T) {
	const key = "library.reading-time"
	values, err := decodeModuleOverrides(sql.NullString{Valid: true, String: `{"library.reading-time":1000000}`})
	if err != nil || values[key] != 1_000_000 {
		t.Fatalf("valid override = %v, %v", values, err)
	}
	for _, raw := range []string{
		`[]`, `null`, `{}`, `{"reading-time":5}`,
		`{"library.reading-time":0}`, `{"library.reading-time":1000001}`,
		`{"library.reading-time":null}`, `{"library.reading-time":1.0}`,
		`{"library.reading-time":5,"library.reading-time":6}`,
	} {
		if _, err := decodeModuleOverrides(sql.NullString{Valid: true, String: raw}); !errors.Is(err, ErrInvalid) {
			t.Errorf("malformed override accepted: %s, %v", raw, err)
		}
	}
}
