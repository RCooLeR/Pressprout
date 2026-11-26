package app

import (
	"io"
	"strings"
	"testing"
)

func TestMigrateStatementTimeoutFlag(t *testing.T) {
	t.Setenv("PRESSPROUT_DB_DSN_FILE", "")
	for _, tc := range []struct {
		timeout string
		want    string
	}{
		{timeout: "0s", want: "--statement-timeout must be positive"},
		{timeout: "-1m", want: "--statement-timeout must be positive"},
		{timeout: "15m", want: "set PRESSPROUT_DB_DSN_FILE or --dsn-file"},
	} {
		err := Run(t.Context(), []string{"pressprout", "migrate", "--statement-timeout", tc.timeout}, io.Discard)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("timeout %s: got %v, want %q", tc.timeout, err, tc.want)
		}
	}
}
