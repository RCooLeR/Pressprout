package httpapi

import (
	"net/http"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/preview"
	"pressprout/internal/storage"
)

func (a *API) issuePreview(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if a.preview == nil {
		problem(w, 503, "preview-unconfigured", "The operator has not configured the preview origin.")
		return
	}
	state, ok := a.target(w, r, p)
	if !ok {
		return
	}
	var in preview.Request
	if !decode(w, r, &in, 8<<10) {
		return
	}
	in.ContentID = state.ContentID
	// The grant is bound to this session and exact revision. A logout or a
	// revoked role must invalidate the link even on another server instance.
	cred, _ := r.Cookie(a.cookie)
	link, err := a.preview.Issue(r.Context(), cred.Value, in)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, 201, link)
}

func (a *API) revokePreview(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if a.preview == nil {
		failure(w, storage.ErrNotFound)
		return
	}
	state, ok := a.target(w, r, p)
	if !ok {
		return
	}
	id, err := uuid.Parse(r.PathValue("preview"))
	if err != nil {
		failure(w, storage.ErrNotFound)
		return
	}
	cred, _ := r.Cookie(a.cookie)
	if err := a.preview.Revoke(r.Context(), cred.Value, state.ContentID, id); err != nil {
		failure(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *API) schedule(w http.ResponseWriter, r *http.Request, p access.Principal) {
	state, ok := a.target(w, r, p)
	if !ok {
		return
	}
	if !p.Allows(access.Publish, state.Locale, state.ContentID) {
		problem(w, 403, "forbidden", "This account cannot manage publication schedules.")
		return
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		intent, err := a.store.PublicationSchedule(r.Context(), a.siteID, state.ContentID)
		if err != nil {
			failure(w, err)
			return
		}
		writeJSON(w, 200, intent)
		return
	}
	var intent storage.PublicationSchedule
	var err error
	// Cancellation targets the schedule generation. Later draft saves advance
	// the item version but leave an existing scheduled intent intact.
	if r.Method == http.MethodDelete {
		var in struct {
			ExpectedGeneration int64 `json:"expected_generation"`
		}
		if !decode(w, r, &in, 1024) {
			return
		}
		intent, err = a.store.CancelSchedule(r.Context(), a.siteID, state.ContentID, p.UserID, in.ExpectedGeneration)
	} else {
		if !condition(w, r, state.Version) {
			return
		}
		var in struct {
			Action                        string     `json:"action"`
			ExpectedGeneration            int64      `json:"expected_generation"`
			ExpectedPublicRevision        int64      `json:"expected_public_revision"`
			ExpectedPublicationGeneration int64      `json:"expected_publication_generation"`
			Revision                      int64      `json:"revision"`
			Path                          string     `json:"path"`
			Visibility                    string     `json:"visibility"`
			DueAt                         time.Time  `json:"due_at"`
			EndAt                         *time.Time `json:"end_at"`
			Timezone                      string     `json:"timezone"`
		}
		if !decode(w, r, &in, 8<<10) {
			return
		}
		intent, err = a.store.SchedulePublication(r.Context(), storage.ScheduleInput{
			PublishInput: storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: a.siteID, ContentID: state.ContentID, ActorID: p.UserID, ExpectedVersion: state.Version},
				HostID: a.hostID, Revision: in.Revision, Path: in.Path, Visibility: in.Visibility},
			DueAt: in.DueAt, EndAt: in.EndAt, Timezone: in.Timezone, Action: in.Action,
			ExpectedGeneration: in.ExpectedGeneration, ExpectedPublicRevision: in.ExpectedPublicRevision,
			ExpectedPublicationGeneration: in.ExpectedPublicationGeneration,
		})
	}
	if err != nil {
		if r.Method == http.MethodPut {
			a.transitionError(w, r, state, err)
		} else {
			failure(w, err)
		}
		return
	}
	writeJSON(w, 200, intent)
}
