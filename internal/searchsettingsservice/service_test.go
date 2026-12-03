package searchsettingsservice

import (
	"errors"
	"strings"
	"testing"

	"pressprout/internal/storage"
)

func TestSearchSettingsResponseBound(t *testing.T) {
	if _, err := EncodeAndFence(t.Context(), Service{}, Result[string]{Data: strings.Repeat("x", ResultBodyLimit)}); !errors.Is(err, storage.ErrInvalid) {
		t.Fatal("oversized Search response bypassed the bound")
	}
}
