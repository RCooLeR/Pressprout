package storage

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestAnnouncementSelection(t *testing.T) {
	start := time.Date(2026, 10, 3, 11, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	list := Announcements{Items: []Announcement{
		{Message: "Draft"},
		{Enabled: true, Message: "Offer", Locale: "uk", Path: "/uk/news", Descendants: true, StartsAt: start, EndsAt: end},
		{Enabled: true, Message: "Home", Path: "/"},
		{Enabled: true, Message: "Fallback"},
	}}
	for _, tc := range []struct {
		path, locale string
		at           time.Time
		want         string
	}{
		{"/uk/news", "uk", start, "Offer"},
		{"/uk/news/today", "uk", end.Add(-time.Nanosecond), "Offer"},
		{"/uk/newsletter", "uk", start, "Fallback"},
		{"/uk/news", "en", start, "Fallback"},
		{"/uk/news", "uk", start.Add(-time.Nanosecond), "Fallback"},
		{"/uk/news", "uk", end, "Fallback"},
		{"/", "en", end, "Home"},
		{"/other", "en", end, "Fallback"},
	} {
		if got, ok := list.Match(tc.locale, tc.path, tc.at); !ok || got.Message != tc.want {
			t.Errorf("%+v: got %q, %v", tc, got.Message, ok)
		}
	}
}

func TestAnnouncementValidation(t *testing.T) {
	good := Announcement{Placement: "bar", Message: "  Вітаємо! ", Locale: "uk-ua", LinkLabel: "Read", LinkURL: "/новини"}
	clean, err := normalizeAnnouncements([]Announcement{good})
	if err != nil || clean[0].Enabled || clean[0].Locale != "uk-UA" || clean[0].Message != "Вітаємо!" {
		t.Fatalf("normalized items: %+v, %v", clean, err)
	}
	for _, raw := range []string{"https://news.example/new?q=1#top", "/sale", "/"} {
		if !announcementLink(raw) {
			t.Errorf("refused %q", raw)
		}
	}
	for _, raw := range []string{"//other.example", "/\\other.example", "javascript:alert(1)", "https://a@b.example",
		"http://example.org", "https://:443", "/a\nb", "data:text/plain,hi", "mailto:foo@example.org"} {
		if announcementLink(raw) {
			t.Errorf("accepted link %q", raw)
		}
	}
	for _, path := range []string{"", "//", "//example.org", "/a/../b", "/bad?x", "/foo#top", "/foo\\bar", "news", "/\x00"} {
		if ValidAnnouncementPath(path) {
			t.Errorf("accepted path %q", path)
		}
	}
	for _, change := range []func(*Announcement){
		func(a *Announcement) { a.Message = " " },
		func(a *Announcement) { a.Message = strings.Repeat("字", 501) },
		func(a *Announcement) { a.LinkLabel = "" },
		func(a *Announcement) { a.LinkURL = "" },
		func(a *Announcement) { a.Locale = "no space" },
		func(a *Announcement) { a.Placement = "unknown" },
		func(a *Announcement) { a.DelaySeconds = 61 },
		func(a *Announcement) { a.Descendants = true },
		func(a *Announcement) { a.StartsAt = time.Unix(10, 0); a.EndsAt = a.StartsAt },
	} {
		item := good
		change(&item)
		if _, err := normalizeAnnouncements([]Announcement{item}); !errors.Is(err, ErrInvalid) {
			t.Errorf("accepted %+v", item)
		}
	}
	if _, err := normalizeAnnouncements(make([]Announcement, 33)); !errors.Is(err, ErrInvalid) {
		t.Fatal("accepted more than 32 messages")
	}
}

func TestAnnouncementInlineCountdownAndCountries(t *testing.T) {
	start := time.Date(2026, 10, 3, 11, 0, 0, 0, time.UTC)
	end := start.Add(2 * time.Hour)
	inline := Announcement{
		Enabled:       true,
		Placement:     "inline",
		Message:       "Launch offer",
		ShowCountdown: true,
		Countries:     []string{" ua ", "DE", "ua", "pl"},
		StartsAt:      start,
		EndsAt:        end,
	}
	clean, err := normalizeAnnouncements([]Announcement{inline})
	if err != nil {
		t.Fatalf("inline announcement rejected: %v", err)
	}
	if clean[0].Placement != "inline" || !clean[0].ShowCountdown {
		t.Fatalf("unexpected normalized fields: %+v", clean[0])
	}
	if len(clean[0].Countries) != 3 || clean[0].Countries[0] != "UA" || clean[0].Countries[1] != "DE" || clean[0].Countries[2] != "PL" {
		t.Fatalf("unexpected normalized countries: %+v", clean[0].Countries)
	}

	emptyCountries := Announcement{Placement: "inline", Message: "All", Countries: []string{}}
	cleanEmpty, err := normalizeAnnouncements([]Announcement{emptyCountries})
	if err != nil || cleanEmpty[0].Countries != nil {
		t.Fatalf("empty countries should normalize to nil: %+v, %v", cleanEmpty, err)
	}

	tooMany := make([]string, 65)
	for i := range tooMany {
		tooMany[i] = string([]byte{'A' + byte(i/26), 'A' + byte(i%26)})
	}
	for _, bad := range [][]string{
		{"U"},
		{"USA"},
		{"12"},
		{"U1"},
		{"УА"},
		{""},
		tooMany,
	} {
		item := Announcement{Placement: "inline", Message: "Test", Countries: bad}
		if _, err := normalizeAnnouncements([]Announcement{item}); !errors.Is(err, ErrInvalid) {
			t.Errorf("accepted invalid countries %q", bad)
		}
	}

	list := Announcements{Items: []Announcement{
		clean[0],
		{Enabled: true, Placement: "bar", Message: "Global fallback"},
	}}
	for _, tc := range []struct {
		country string
		want    string
	}{
		{"UA", "Launch offer"},
		{"de", "Launch offer"},
		{" pl ", "Launch offer"},
		{"US", "Global fallback"},
		{"", "Global fallback"},
	} {
		got, ok := list.MatchFor("en", "/", tc.country, start)
		if !ok || got.Message != tc.want {
			t.Errorf("MatchFor(country=%q): got %q, %v; want %q", tc.country, got.Message, ok, tc.want)
		}
	}
	if got, ok := list.Match("en", "/", start); !ok || got.Message != "Global fallback" {
		t.Fatalf("Match without country should skip country-targeted item: got %q, %v", got.Message, ok)
	}
}
