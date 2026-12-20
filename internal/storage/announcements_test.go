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
