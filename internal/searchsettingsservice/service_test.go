package searchsettingsservice

import (
	"errors"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestSearchSettingsResponseRequiresAuthority(t *testing.T) {
	for _, service := range []Service{{}, {Store: &storage.Store{}}} {
		if _, err := EncodeAndFence(t.Context(), service, Result[string]{Data: strings.Repeat("x", ResultBodyLimit)}); !errors.Is(err, storage.ErrEditorialCredentials) {
			t.Fatalf("oversized Search response disclosed its bound without authority: %v", err)
		}
	}
}
