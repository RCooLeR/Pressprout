package content

import (
	"testing"
	"time"
)

func TestFormatDate(t *testing.T) {
	at := time.Date(2026, time.November, 1, 14, 5, 9, 0, time.UTC)
	for _, test := range []struct{ format, locale, want string }{
		{"Y-m-d", "en", "2026-11-01"},
		{"F j, Y", "en", "November 1, 2026"},
		{"jS M y", "en", "1st Nov 26"},
		{"jS M y", "en-GB", "1st Nov 26"},
		{"jS F Y", "fa", "1 نوامبر 2026"},
		{"j F Y", "uk", "1 листопада 2026"},
		{"F Y", "uk", "листопад 2026"},
		{"l, d.m.Y", "pl", "niedziela, 01.11.2026"},
		{"j F Y", "pl-PL", "1 listopada 2026"},
		{"D N", "en", "Sun 7"},
		{"g:i a", "en", "2:05 pm"},
		{"h:i:s A", "en", "02:05:09 PM"},
		{"G \\h i", "uk", "14 h 05"},
		{"H:i T P O", "en", "14:05 UTC +00:00 +0000"},
	} {
		if got := FormatDate(at, test.format, test.locale); got != test.want {
			t.Errorf("FormatDate(%q, %q) = %q, want %q", test.format, test.locale, got, test.want)
		}
	}
}

func TestSiteDates(t *testing.T) {
	dates, ok := NewSiteDates("Europe/Kyiv", "j F Y", "H:i", 1)
	if !ok {
		t.Fatal("valid settings rejected")
	}
	at := time.Date(2026, time.October, 31, 22, 30, 0, 0, time.UTC)
	uk := dates.ForLocale("uk")
	if got := uk.Date(at); got != "1 листопада 2026" {
		t.Fatalf("Date = %q", got)
	}
	if got := uk.DateTime(at); got != "1 листопада 2026 00:30" {
		t.Fatalf("DateTime = %q", got)
	}
	if got := uk.Zone(at); got != "EET" {
		t.Fatalf("Zone = %q", got)
	}
	if got := uk.Format(at, "Y"); got != "2026" || uk.Format(at, "--") != "" {
		t.Fatalf("Format = %q", got)
	}
	var zero SiteDates
	if got := zero.DateTime(at); got != "2026-10-31 22:30" {
		t.Fatalf("zero DateTime = %q", got)
	}
	for _, invalid := range [][4]any{{"Local", "Y", "H", 1}, {"UTC", "", "-", 1}, {"UTC", "Y", "H", 7}, {"Mars/Base", "Y", "H", 0}} {
		if _, ok := NewSiteDates(invalid[0].(string), invalid[1].(string), invalid[2].(string), invalid[3].(int)); ok {
			t.Errorf("accepted %v", invalid)
		}
	}
	for format, want := range map[string]bool{"Y": true, `\Y`: false, `Y\`: false, "": false, "день j": true} {
		if ValidDateFormat(format) != want {
			t.Errorf("ValidDateFormat(%q) != %v", format, want)
		}
	}
}
