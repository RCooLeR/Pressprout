package httpapi

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func calendarCursor(after string) (*storage.EditorialCalendarCursor, bool) {
	if after == "" {
		return nil, true
	}
	if len(after) != base64.RawURLEncoding.EncodedLen(24) {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(after)
	if err != nil || len(raw) != 24 {
		return nil, false
	}
	return &storage.EditorialCalendarCursor{DueAt: time.UnixMicro(int64(binary.BigEndian.Uint64(raw[:8]))).UTC(),
		ScheduleID: uuid.UUID(raw[8:])}, true
}

func encodeCalendarCursor(item storage.EditorialCalendarItem) string {
	var raw [24]byte
	binary.BigEndian.PutUint64(raw[:8], uint64(item.DueAt.UnixMicro()))
	copy(raw[8:], item.ScheduleID[:])
	return base64.RawURLEncoding.EncodeToString(raw[:])
}

func (a *API) editorialCalendar(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Anywhere(access.ReadDraft) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot read drafts in the editorial calendar.")
		return
	}
	values, err := url.ParseQuery(r.URL.RawQuery)
	invalid := func() {
		problem(w, http.StatusBadRequest, "editorial-calendar-query", "Choose a valid time zone and date range of at most 62 days.")
	}
	if err != nil || len(r.URL.RawQuery) > 1024 {
		invalid()
		return
	}
	for key, all := range values {
		switch key {
		case "from", "through", "timezone", "state", "locale", "mine", "limit", "after":
			if len(all) == 1 && all[0] != "" {
				continue
			}
		}
		invalid()
		return
	}
	q := storage.EditorialCalendarQuery{
		Scope: scope(p, access.ReadDraft), From: values.Get("from"), Through: values.Get("through"), Timezone: values.Get("timezone"),
		State: values.Get("state"), Limit: 31,
	}
	if q.State == "" {
		q.State = "pending"
	}
	if value := values.Get("limit"); value != "" {
		limit, err := strconv.Atoi(value)
		if err != nil || limit < 1 || limit > 100 {
			invalid()
			return
		}
		q.Limit = limit + 1
	}
	if locale := values.Get("locale"); locale != "" {
		valid, err := storage.CanonicalLocale(locale)
		if err != nil {
			invalid()
			return
		}
		if !p.Access.Item(access.ReadDraft, storage.Target{Locale: valid}) {
			problem(w, http.StatusForbidden, "forbidden", "This account cannot read drafts in that locale.")
			return
		}
		q.Scope.Locale = valid
	}
	switch values.Get("mine") {
	case "":
	case "1":
		q.OwnerID = p.UserID
	default:
		invalid()
		return
	}
	var valid bool
	q.After, valid = calendarCursor(values.Get("after"))
	if !valid {
		invalid()
		return
	}
	items, err := a.store.EditorialCalendar(r.Context(), q)
	if errors.Is(err, storage.ErrInvalid) {
		invalid()
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	response := struct {
		Items []storage.EditorialCalendarItem `json:"items"`
		Next  string                          `json:"next,omitempty"`
	}{Items: items}
	if len(items) == q.Limit {
		response.Items = items[:q.Limit-1]
		response.Next = encodeCalendarCursor(response.Items[len(response.Items)-1])
	}
	writeJSON(w, http.StatusOK, response)
}
