package downloads

import (
	"testing"
	"time"
)

func TestStatisticsWindow(t *testing.T) {
	now := time.Date(2026, 11, 24, 12, 30, 0, 0, time.FixedZone("EET", 2*60*60))
	start, end, err := StatisticsWindow("", "", now)
	if err != nil || !end.Equal(now) || !start.Equal(now.Add(-7*24*time.Hour)) || end.Location() != time.UTC {
		t.Fatalf("default statistics window = [%v, %v), %v", start, end, err)
	}
	start, end, err = StatisticsWindow("2026-10-24T14:00:00+03:00", "2026-10-25T13:00:00+02:00", now)
	if err != nil || end.Sub(start) != 24*time.Hour || start.Hour() != 11 || start.Location() != time.UTC {
		t.Fatalf("window crossing a clock change = [%v, %v), %v", start, end, err)
	}
	start, end, err = StatisticsWindow("2026-03-01T00:00:00Z", "2026-04-01T00:00:00Z", now)
	if err != nil || end.Sub(start) != 31*24*time.Hour {
		t.Fatalf("longest window = [%v, %v), %v", start, end, err)
	}
	for _, bounds := range [][2]string{
		{"2026-03-01T00:00:00Z", ""},
		{"", "2026-03-01T00:00:00Z"},
		{"2026-03-01T00:00:00Z", "2026-03-01T00:00:00Z"},
		{"2026-03-01T00:00:00Z", "2026-04-01T00:00:00.000001Z"},
		{"2026-03-01", "2026-03-02"},
	} {
		if _, _, err := StatisticsWindow(bounds[0], bounds[1], now); err == nil {
			t.Errorf("accepted invalid window %q", bounds)
		}
	}
}
