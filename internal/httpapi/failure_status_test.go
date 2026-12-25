package httpapi

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestFailureStatus(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{errors.New("unexpected details"), 500, "internal"},
		{storage.ErrWriteOutcomeUnknown, 500, "unknown-outcome"},
		{context.DeadlineExceeded, 503, "unavailable"},
		{storage.ErrRestoreMaintenance, 503, "unavailable"},
		{storage.ErrReservedPath, 422, "reserved-path"},
		{storage.ErrInvalid, 422, "invalid"},
	} {
		out := httptest.NewRecorder()
		failure(out, tc.err)
		if out.Code != tc.status || !strings.Contains(out.Body.String(), "urn:pressprout:problem:"+tc.code) || strings.Contains(out.Body.String(), "unexpected details") {
			t.Fatalf("%v: %d %s", tc.err, out.Code, out.Body)
		}
		if errors.Is(tc.err, storage.ErrReservedPath) && !strings.Contains(out.Body.String(), storage.ReservedPathMessage) {
			t.Fatalf("reserved path body missing message: %s", out.Body)
		}
	}
}
