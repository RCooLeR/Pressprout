package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type announcementFixture struct{ storage.Announcements }

func (f *announcementFixture) ReadAnnouncements(context.Context, uuid.UUID) (storage.Announcements, error) {
	return f.Announcements, nil
}

func TestAnnouncementLoaderNeedsClosingBody(t *testing.T) {
	const fragment = "<section><p>News</p></section>"
	body := bytes.NewBufferString(fragment)
	addAnnouncementLoader(body, builtinmodules.Everything(), "en")
	if body.String() != fragment {
		t.Fatalf("loader changed a fragment: %s", body)
	}
	body = bytes.NewBufferString("<HTML><BODY>İstanbul</BODY ></HTML>")
	addAnnouncementLoader(body, builtinmodules.Everything(), "en")
	if !strings.Contains(body.String(), "İstanbul<script ") || !strings.HasSuffix(body.String(), "</script></BODY ></HTML>") {
		t.Fatalf("loader misplaced: %s", body)
	}
}

func TestAnnouncementsStayOutOfCachedHTML(t *testing.T) {
	body := bytes.NewBufferString("<html><body>Résumé</body></html>")
	before := body.String()
	addAnnouncementLoader(body, builtinmodules.Defaults(), "uk")
	if body.String() != before {
		t.Fatal("disabled module changed the page")
	}
	addAnnouncementLoader(body, builtinmodules.Everything(), "uk")
	if !strings.HasSuffix(body.String(), `Résumé<script defer src="/_pressprout/announcements/runtime.js" data-locale="uk"></script></body></html>`) {
		t.Fatalf("loader in %s", body)
	}
	store := &announcementFixture{}
	store.Items = []storage.Announcement{
		{Message: "private draft"},
		{Enabled: true, Message: "Hello", Locale: "uk", Path: "/новини", Placement: "bar"},
		{Enabled: true, Message: "lower priority", Locale: "uk"},
	}
	handler := AnnouncementHandler(uuid.New(), store)
	get := func(query string, status int) publicAnnouncement {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, AnnouncementsPrefix+"current?"+query, nil))
		if w.Code != status || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("%s: %d %v", query, w.Code, w.Header())
		}
		var out publicAnnouncement
		if status == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
			for _, field := range []string{"private draft", "lower priority", `"path"`, `"locale"`, `"enabled"`} {
				if strings.Contains(w.Body.String(), field) {
					t.Fatalf("public response leaked %q", field)
				}
			}
		}
		return out
	}
	get("path=/&locale=en", 204)
	get("path=//&locale=uk", 400)
	get("path=/&locale=uk&locale=en", 400)
	const query = "path=/новини&locale=uk"
	first := get(query, 200)
	if first.Message != "Hello" || first.Key == "" || first.CloseLabel != "Закрити" {
		t.Fatalf("public selection %+v", first)
	}
	store.Items[1].Message = "Updated"
	if second := get(query, 200); second.Key == first.Key || second.Message != "Updated" {
		t.Fatalf("fresh selection %+v", second)
	}
	store.Items = nil
	get(query, 204)
}

func TestAnnouncementHandlerWithCountryAndCountdown(t *testing.T) {
	store := &announcementFixture{}
	ends := time.Now().Add(90 * time.Minute)
	store.Items = []storage.Announcement{
		{
			ID:            uuid.New(),
			Enabled:       true,
			Message:       "EU Flash Sale",
			Placement:     "inline",
			ShowCountdown: true,
			Countries:     []string{"DE", "UA"},
			EndsAt:        ends,
		},
		{
			ID:        uuid.New(),
			Enabled:   true,
			Message:   "Global Notice",
			Placement: "bar",
		},
	}

	country := ""
	handler := AnnouncementHandlerWithCountry(uuid.New(), store, func(*http.Request) string { return country })
	fetch := func() (publicAnnouncement, string) {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, AnnouncementsPrefix+"current?path=/&locale=en", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		var out publicAnnouncement
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out, w.Body.String()
	}

	country = "ua"
	got, raw := fetch()
	if got.Message != "EU Flash Sale" || got.Placement != "inline" || !got.ShowCountdown || got.ExpiresInMS <= 0 {
		t.Fatalf("country-matched response: %+v", got)
	}
	if strings.Contains(raw, `"countries"`) {
		t.Fatalf("public response leaked targeting countries: %s", raw)
	}

	country = "US"
	got, _ = fetch()
	if got.Message != "Global Notice" || got.ShowCountdown {
		t.Fatalf("non-matching country should receive fallback: %+v", got)
	}

	country = ""
	got, _ = fetch()
	if got.Message != "Global Notice" {
		t.Fatalf("unknown country should receive fallback: %+v", got)
	}

	if !strings.Contains(string(announcementScript), "data-pressprout-announcement-slot") ||
		!strings.Contains(string(announcementScript), "clearInterval(countdownInterval)") {
		t.Fatal("runtime.js missing inline slot or countdown cleanup")
	}
	if !strings.Contains(string(announcementStyle), ".inline") || !strings.Contains(string(announcementStyle), ".countdown") {
		t.Fatal("style.css missing inline or countdown styles")
	}
}
