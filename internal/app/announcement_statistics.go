package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/RCooLeR/consent"
	consentapi "github.com/RCooLeR/consent/httpapi"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/analytics"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type announcementRecorder interface {
	RecordAnnouncementEvent(context.Context, uuid.UUID, storage.AnnouncementEvent) error
}

func announcementEvents(site uuid.UUID, origin string, store announcementRecorder, resolve func(*http.Request) (consent.Location, error)) http.HandlerFunc {
	limit := consentapi.NewLimiter(100, 300, time.Now)
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		modules := builtinmodules.FromContext(r.Context())
		for _, module := range []string{builtinmodules.Announcements, builtinmodules.Analytics, builtinmodules.Consent} {
			if !modules.On(module) {
				publicModuleDisabled(w, module)
				return
			}
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.Header.Get("Origin") != origin || !analytics.AllowsEvent(r) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if !limit.Allow(r.Context(), r) {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || media != "application/json" || r.URL.RawQuery != "" || r.URL.ForceQuery {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		decoder.DisallowUnknownFields()
		var event storage.AnnouncementEvent
		if decoder.Decode(&event) != nil || decoder.Decode(&struct{}{}) != io.EOF {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		location, err := resolve(r)
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		err = store.RecordAnnouncementEvent(consent.WithRequestPrivacy(ctx, location, false), site, event)
		switch {
		case err == nil, errors.Is(err, storage.ErrForbidden), errors.Is(err, storage.ErrNotFound), errors.Is(err, storage.ErrModuleDisabled):
			// Do not disclose whether a consent receipt or announcement exists.
			w.WriteHeader(http.StatusNoContent)
		case errors.Is(err, storage.ErrInvalid):
			w.WriteHeader(http.StatusBadRequest)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}
}
