package storage

import (
	"errors"
	"testing"
)

func TestValidateGeoIPSettings(t *testing.T) {
	got, err := ValidateGeoIPSettings(GeoIPSettings{AutoUpdate: false})
	if err != nil {
		t.Fatalf("unexpected error for disabled defaults: %v", err)
	}
	if got.Edition != DefaultGeoIPEdition || got.IntervalHours != DefaultGeoIPIntervalHours {
		t.Fatalf("unexpected defaults: %+v", got)
	}

	if _, err := ValidateGeoIPSettings(GeoIPSettings{AutoUpdate: true}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid when auto_update=true without account_id, got %v", err)
	}
	if _, err := ValidateGeoIPSettings(GeoIPSettings{AutoUpdate: true, AccountID: "not-a-number"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for non-numeric account_id, got %v", err)
	}
	if _, err := ValidateGeoIPSettings(GeoIPSettings{AutoUpdate: true, AccountID: "123456", Edition: "../evil"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for bad edition, got %v", err)
	}
	if _, err := ValidateGeoIPSettings(GeoIPSettings{AutoUpdate: true, AccountID: "123456", IntervalHours: 500}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for out-of-range interval, got %v", err)
	}
	valid, err := ValidateGeoIPSettings(GeoIPSettings{AutoUpdate: true, AccountID: " 987654 ", Edition: "GeoIP2-City", IntervalHours: 6})
	if err != nil {
		t.Fatalf("unexpected error for valid config: %v", err)
	}
	if valid.AccountID != "987654" || valid.Edition != "GeoIP2-City" || valid.IntervalHours != 6 {
		t.Fatalf("unexpected normalized config: %+v", valid)
	}
}
