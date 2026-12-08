package downloads

import (
	"errors"
	"time"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// StatisticsWindow uses the same half-open UTC interval for the desk and CLI.
// Using one clock reading also keeps the default span exactly seven days.
func StatisticsWindow(from, until string, now time.Time) (time.Time, time.Time, error) {
	if from == "" && until == "" {
		end := now.UTC()
		return end.Add(-7 * 24 * time.Hour), end, nil
	}
	start, startErr := time.Parse(time.RFC3339Nano, from)
	end, endErr := time.Parse(time.RFC3339Nano, until)
	start, end = start.UTC(), end.UTC()
	if startErr != nil || endErr != nil || !storage.ValidDownloadStatisticsWindow(start, end) {
		return time.Time{}, time.Time{}, errors.New("supply from and until as RFC 3339 instants, in order and at most 31 days apart")
	}
	return start, end, nil
}
