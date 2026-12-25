package storage

import (
	"errors"
	"strings"
	"testing"
)

func TestMaintenanceMessageLength(t *testing.T) {
	for _, letter := range []string{"ї", "🌻"} {
		settings := DefaultOperationalSettings()
		settings.MaintenanceMessage = strings.Repeat(letter, 500)
		if got, err := ValidateOperationalSettings(settings); err != nil || got.MaintenanceMessage != settings.MaintenanceMessage {
			t.Fatalf("500 characters: %v", err)
		}
		settings.MaintenanceMessage += letter
		if _, err := ValidateOperationalSettings(settings); !errors.Is(err, ErrInvalid) {
			t.Fatalf("501 characters: %v", err)
		}
	}
}

func TestValidateOperationalSettings(t *testing.T) {
	got, err := ValidateOperationalSettings(DefaultOperationalSettings())
	if err != nil {
		t.Fatalf("unexpected error for defaults: %v", err)
	}
	if got.TraceEvery != DefaultTraceEvery || got.TraceRetentionMinutes != DefaultTraceRetentionMinutes {
		t.Fatalf("unexpected defaults: %+v", got)
	}

	if _, err := ValidateOperationalSettings(OperationalSettings{ClientIPHeader: "x-bogus", TraceRetentionMinutes: 15}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for bad client_ip_header, got %v", err)
	}
	if _, err := ValidateOperationalSettings(OperationalSettings{SearchFallbackLocale: "not_a_tag!!!", TraceRetentionMinutes: 15}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for bad search_fallback_locale, got %v", err)
	}
	if _, err := ValidateOperationalSettings(OperationalSettings{TraceEvery: -1, TraceRetentionMinutes: 15}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for negative trace_every, got %v", err)
	}
	if _, err := ValidateOperationalSettings(OperationalSettings{TraceRetentionMinutes: 0}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for zero trace_retention_minutes, got %v", err)
	}
	if _, err := ValidateOperationalSettings(OperationalSettings{TraceRetentionMinutes: 15, PublicContentSecurityPolicy: "default-src 'self'\r\nX-Evil: 1"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for CRLF in public_content_security_policy, got %v", err)
	}
	if _, err := ValidateOperationalSettings(OperationalSettings{TraceRetentionMinutes: 15, PublicContentSecurityPolicy: strings.Repeat("a", MaxPublicCSPBytes+1)}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for oversized public_content_security_policy, got %v", err)
	}

	valid, err := ValidateOperationalSettings(OperationalSettings{
		TrustedProxies:              " private, 10.0.0.1 ",
		ClientIPHeader:              "CF-Connecting-IP",
		NewsPublicationName:         " Daily Press ",
		SearchFallbackLocale:        "en",
		ContentFallbackLocale:       "uk",
		TraceEvery:                  8,
		TraceRetentionMinutes:       1440,
		MaintenanceMessage:          "Back soon",
		PublicContentSecurityPolicy: " default-src 'self'; img-src 'self' https: ",
		BackupAllowDownload:         true,
	})
	if err != nil {
		t.Fatalf("unexpected error for valid operational settings: %v", err)
	}
	if valid.ClientIPHeader != "cf-connecting-ip" || valid.NewsPublicationName != "Daily Press" || !valid.BackupAllowDownload ||
		valid.PublicContentSecurityPolicy != "default-src 'self'; img-src 'self' https:" {
		t.Fatalf("unexpected normalized values: %+v", valid)
	}
}
