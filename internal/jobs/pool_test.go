package jobs

import (
	"math"
	"testing"
	"time"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestJobRunDeadline(t *testing.T) {
	for _, tc := range []struct{ seconds, want int }{
		{0, 60}, {1, 1}, {4, 4}, {5, 5}, {3600, 3600}, {math.MaxInt, 3600},
	} {
		want := time.Duration(tc.want) * time.Second
		first := time.Now().Add(want)
		ctx, cancel := jobRunContext(t.Context(), storage.BackgroundJob{TimeoutSeconds: tc.seconds})
		last := time.Now().Add(want)
		deadline, ok := ctx.Deadline()
		cancel()
		if !ok || deadline.Before(first) || deadline.After(last) {
			t.Fatalf("timeout_seconds=%d produced deadline %v, want [%v, %v]", tc.seconds, deadline, first, last)
		}
	}
}
