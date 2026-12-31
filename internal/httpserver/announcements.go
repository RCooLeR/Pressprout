package httpserver

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"html"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const AnnouncementsPrefix = "/_pressprout/announcements/"

//go:embed announcements/runtime.js
var announcementScript []byte

//go:embed announcements/style.css
var announcementStyle []byte

// Only the loader is part of the page validator. Scheduling, edits and
// dismissal must never put a visitor's choice or a draft into the HTML cache.
func addAnnouncementLoader(body *bytes.Buffer, modules builtinmodules.Set, locale string) {
	if !modules.On(builtinmodules.Announcements) {
		return
	}
	doc := body.Bytes()
	// A theme may render just a fragment. Walk backwards from the end of
	// the document to leave those responses untouched.
	for end := len(doc); end > 0; {
		i := bytes.LastIndex(doc[:end], []byte("</"))
		if i < 0 {
			return
		}
		tag, _, closed := bytes.Cut(doc[i+2:end], []byte(">"))
		end = i
		if !closed || !bytes.EqualFold(bytes.TrimSpace(tag), []byte("body")) {
			continue
		}
		suffix := bytes.Clone(doc[i:])
		body.Truncate(i)
		body.WriteString(`<script defer src="` + AnnouncementsPrefix + `runtime.js" data-locale="` + html.EscapeString(locale) + `"></script>`)
		body.Write(suffix)
		return
	}
}

func addPublicAnnouncements(body *bytes.Buffer, r *http.Request, locale string) {
	addAnnouncementLoader(body, builtinmodules.FromContext(r.Context()), locale)
}

type announcementReader interface {
	ReadAnnouncements(context.Context, uuid.UUID) (storage.Announcements, error)
}

// The public response has no drafts, other candidates, or targeting rules.
type publicAnnouncement struct {
	ID            uuid.UUID `json:"id"`
	Statistics    bool      `json:"statistics,omitempty"`
	Key           string    `json:"key"`
	Title         string    `json:"title"`
	Message       string    `json:"message"`
	LinkLabel     string    `json:"link_label"`
	LinkURL       string    `json:"link_url"`
	Placement     string    `json:"placement"`
	DelaySeconds  int       `json:"delay_seconds"`
	ExpiresInMS   int64     `json:"expires_in_ms,omitempty"`
	ShowCountdown bool      `json:"show_countdown,omitempty"`
	CloseLabel    string    `json:"close_label"`
}

func AnnouncementHandler(site uuid.UUID, store announcementReader) http.Handler {
	return AnnouncementHandlerWithCountry(site, store, nil)
}

func AnnouncementHandlerWithCountry(site uuid.UUID, store announcementReader, countryLookup func(*http.Request) string) http.Handler {
	mux := http.NewServeMux()
	asset := func(mediaType string, data []byte) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", mediaType)
			w.Header().Set("Cache-Control", "public, max-age=300")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			_, _ = w.Write(data)
		}
	}
	mux.HandleFunc("GET "+AnnouncementsPrefix+"runtime.js", asset("text/javascript; charset=utf-8", announcementScript))
	mux.HandleFunc("GET "+AnnouncementsPrefix+"style.css", asset("text/css; charset=utf-8", announcementStyle))
	mux.HandleFunc("GET "+AnnouncementsPrefix+"current", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Robots-Tag", "noindex")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		query := r.URL.Query()
		locale, err := storage.CanonicalLocale(query.Get("locale"))
		if err != nil || len(query) != 2 || len(query["locale"]) != 1 || len(query["path"]) != 1 || !storage.ValidAnnouncementPath(query.Get("path")) {
			publicError(w, r, http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), publicLookupTimeout)
		defer cancel()
		list, err := store.ReadAnnouncements(ctx, site)
		if err != nil {
			publicError(w, r, http.StatusServiceUnavailable)
			return
		}
		var country string
		if countryLookup != nil {
			country = countryLookup(r)
		}
		now := time.Now()
		item, ok := list.MatchFor(locale, query.Get("path"), country, now)
		if !ok {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		// Editing a message gives it a fresh dismissal key. Reordering or
		// changing unrelated messages leaves dismissed messages alone.
		modules := builtinmodules.FromContext(ctx)
		out := publicAnnouncement{
			ID: item.ID, Key: item.Key(), Title: item.Title, Message: item.Message,
			Statistics: modules.On(builtinmodules.Analytics) && modules.On(builtinmodules.Consent),
			LinkLabel:  item.LinkLabel, LinkURL: item.LinkURL, Placement: item.Placement,
			DelaySeconds: item.DelaySeconds, ShowCountdown: item.ShowCountdown, CloseLabel: publicText(locale, "Close"),
		}
		if !item.EndsAt.IsZero() {
			out.ExpiresInMS = max(1, item.EndsAt.Sub(now).Milliseconds())
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	})
	return mux
}
