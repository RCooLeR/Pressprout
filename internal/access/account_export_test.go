package access

import (
	"errors"
	"testing"

	"github.com/google/uuid"
)

func TestExportAccountRejectsMalformedCredentials(t *testing.T) {
	service := New(nil)
	if _, err := service.ExportAccount(t.Context(), uuid.New(), "malformed"); !errors.Is(err, ErrCredentials) {
		t.Fatalf("malformed account export credential: %v", err)
	}
	if _, err := service.ExportAccount(t.Context(), uuid.Nil, rawBase64.EncodeToString(make([]byte, 32))); !errors.Is(err, ErrCredentials) {
		t.Fatalf("account export without a site: %v", err)
	}
}
