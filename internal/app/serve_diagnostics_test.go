package app

import (
	"io"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// Verify that invalid retention settings fail at the operator entry point
// before opening a database connection or binding a listener.
func TestServeValidatesTraceRetention(t *testing.T) {
	base := []string{"pressprout", "serve", "--site-id", uuid.NewString(), "--host-id", uuid.NewString()}
	for _, test := range []struct {
		flag, value, want string
	}{
		{"--trace-capacity", "0", "trace-capacity"},
		{"--trace-capacity", "4097", "trace-capacity"},
		{"--trace-retention", "0s", "trace-retention"},
		{"--trace-retention", "-1s", "trace-retention"},
		{"--trace-retention", "90s", "1 and 1440 whole minutes"},
		{"--trace-retention", "48h", "1 and 1440 whole minutes"},
		{"--trace-retention", "24h", "listen and ops-listen"},
	} {
		if err := Run(t.Context(), append(base, "--listen=", test.flag, test.value), io.Discard); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s %s: want a setting error, got %v", test.flag, test.value, err)
		}
	}
}
