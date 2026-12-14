package storage

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestValidateRecaptchaSettings(t *testing.T) {
	if got, err := ValidateRecaptchaSettings(RecaptchaSettings{}); err != nil || got.Enabled || got.SiteKey != "" {
		t.Fatalf("disabled defaults = %+v, %v", got, err)
	}
	if _, err := ValidateRecaptchaSettings(RecaptchaSettings{Enabled: true}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("enabled without a site key: %v", err)
	}
	for _, key := range []string{"short", "6LeIxAcTAAAAAJcZVRqyHh71UMIEGNQ_MXjiZKh!", "6LeIxAcTAAAAAJcZ VRqyHh71UMIEGNQ_MXjiZKhI", strings.Repeat("a", MaxRecaptchaSiteKey+1)} {
		if _, err := ValidateRecaptchaSettings(RecaptchaSettings{SiteKey: key}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("site key %q accepted: %v", key, err)
		}
	}
	got, err := ValidateRecaptchaSettings(RecaptchaSettings{Enabled: true, SiteKey: " 6LeIxAcTAAAAAJcZVRqyHh71UMIEGNQ_MXjiZKhI\n"})
	if err != nil || !got.Enabled || got.SiteKey != "6LeIxAcTAAAAAJcZVRqyHh71UMIEGNQ_MXjiZKhI" {
		t.Fatalf("normalized settings = %+v, %v", got, err)
	}
	// A key can be kept while protection is off, so turning it back on needs no retyping.
	if _, err := ValidateRecaptchaSettings(RecaptchaSettings{SiteKey: "6LeIxAcTAAAAAJcZVRqyHh71UMIEGNQ_MXjiZKhI"}); err != nil {
		t.Fatalf("disabled settings with a key: %v", err)
	}
}

func TestStorageRecaptchaSettingsContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	site := uuid.MustParse("4b5e0b0e-6f53-4d1e-9a2c-6b1c0f1d2e31")
	if got, err := s.ReadRecaptchaSettings(ctx, site); err != nil || got.Version != 0 || got.Enabled {
		t.Fatalf("unsaved settings = %+v, %v", got, err)
	}
	key := "6LeIxAcTAAAAAJcZVRqyHh71UMIEGNQ_MXjiZKhI"
	first, err := s.SaveRecaptchaSettings(ctx, site, 0, RecaptchaSettings{Enabled: true, SiteKey: key})
	if err != nil || first.Version != 1 {
		t.Fatalf("first save = %+v, %v", first, err)
	}
	if _, err := s.SaveRecaptchaSettings(ctx, site, 0, RecaptchaSettings{SiteKey: key}); !errors.Is(err, ErrConflict) {
		t.Fatalf("second create: %v", err)
	}
	if _, err := s.SaveRecaptchaSettings(ctx, site, 7, RecaptchaSettings{SiteKey: key}); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale update: %v", err)
	}
	second, err := s.SaveRecaptchaSettings(ctx, site, 1, RecaptchaSettings{SiteKey: key})
	if err != nil || second.Version != 2 || second.Enabled {
		t.Fatalf("update = %+v, %v", second, err)
	}
	read, err := s.ReadRecaptchaSettings(ctx, site)
	if err != nil || read.Version != 2 || read.Enabled || read.SiteKey != key || !read.UpdatedAt.Equal(second.UpdatedAt) {
		t.Fatalf("read back = %+v, %v (want %+v)", read, err, second)
	}
}
