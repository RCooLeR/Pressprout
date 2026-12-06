package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/presence"
	"pressprout/internal/storage"
)

// The live editing channel: who has an article open, where they are, the places they hold, and
// each saved revision, so open editors can merge it. Presence carries no field values.

const (
	liveRoute = "GET /api/v1/content/{id}/live"
	// liveStreamDuration ends a stream so the browser reconnects with a fresh session check.
	liveStreamDuration = 20 * time.Minute

	livePing         = 15 * time.Second
	liveWriteTimeout = 15 * time.Second
)

// liveAuthInterval bounds how long a stream releases changes without checking the session again.
var liveAuthInterval = 10 * time.Second

// registerEditing registers the collaboration routes. They stay registered (the route contract
// lists them) but answer 404 while collaboration is off.
func (a *API) registerEditing(off bool) {
	if !off {
		a.presence = presence.NewHub(a.store, a.siteID, 0)
	}
	a.mux.HandleFunc(liveRoute, a.auth(a.collaborative(a.liveContent)))
	a.mux.HandleFunc("POST /api/v1/content/{id}/presence", a.auth(a.collaborative(a.joinEditing)))
	a.mux.HandleFunc("PUT /api/v1/content/{id}/presence/{presence}", a.auth(a.collaborative(a.touchEditing)))
	a.mux.HandleFunc("DELETE /api/v1/content/{id}/presence/{presence}", a.auth(a.collaborative(a.leaveEditing)))
	a.mux.HandleFunc("PUT /api/v1/content/{id}/presence/{presence}/locks/{path}", a.auth(a.collaborative(a.editingLock)))
	a.mux.HandleFunc("DELETE /api/v1/content/{id}/presence/{presence}/locks/{path}", a.auth(a.collaborative(a.editingLock)))
	a.mux.HandleFunc("GET /api/v1/site/editing", a.auth(a.collaborative(a.editingSettings)))
	a.mux.HandleFunc("PUT /api/v1/site/editing", a.auth(a.collaborative(a.editingSettings)))
}

// collaboration reports whether presence, holds, live merge and exclusive editing are on. Every
// entry point asks it: the routes, the session's live_editing flag and so the desk indicators.
// Turning collaboration into a switchable module changes only this check.
func (a *API) collaboration() bool { return a.presence != nil }

// collaborative answers 404 while collaboration is off, as if the routes did not exist.
func (a *API) collaborative(next authenticated) authenticated {
	return func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		if !a.collaboration() {
			failure(w, storage.ErrNotFound)
			return
		}
		next(w, r, p)
	}
}

type editingActor struct {
	ActorID uuid.UUID `json:"actor_id"`
	Name    string    `json:"name"`
	Kind    string    `json:"kind,omitempty"`
	Client  string    `json:"client,omitempty"`
}

type editingEditor struct {
	PresenceID    uuid.UUID `json:"presence_id"`
	ActorID       uuid.UUID `json:"actor_id"`
	Name          string    `json:"name"`
	Kind          string    `json:"kind"`
	Client        string    `json:"client,omitempty"`
	Focus         string    `json:"focus,omitempty"`
	SavedRevision int64     `json:"saved_revision,omitempty"`
}

type editingLockView struct {
	Path       string     `json:"path"`
	PresenceID uuid.UUID  `json:"presence_id"`
	ActorID    uuid.UUID  `json:"actor_id"`
	TakenFrom  *uuid.UUID `json:"taken_from,omitempty"`
}

type editingPresenceEvent struct {
	Exclusive bool              `json:"exclusive"`
	Editors   []editingEditor   `json:"editors"`
	Locks     []editingLockView `json:"locks"`
}

type editingSavedEvent struct {
	Revision int64        `json:"revision"`
	Version  int64        `json:"version"`
	Actor    editingActor `json:"actor"`
}

func editingView(state presence.State) editingPresenceEvent {
	view := editingPresenceEvent{Exclusive: state.Exclusive, Editors: []editingEditor{}, Locks: []editingLockView{}}
	for _, p := range state.Presence {
		view.Editors = append(view.Editors, editingEditor{PresenceID: p.PresenceID, ActorID: p.ActorID, Name: p.Name, Kind: p.Kind,
			Client: p.Client, Focus: p.Focus, SavedRevision: p.SavedRevision})
	}
	for _, l := range state.Locks {
		view.Locks = append(view.Locks, editingLockView{Path: l.Path, PresenceID: l.PresenceID, ActorID: l.ActorID, TakenFrom: l.TakenFrom})
	}
	return view
}

// savedActor names who saved the draft revision: the agent stored with the revision ("Claude,
// on behalf of Olena"), else the integration key or agent that recorded the save, else the account.
func savedActor(state presence.State) editingActor {
	actor := editingActor{ActorID: state.EditorID, Name: state.EditorName}
	if state.EditorAgent != "" {
		actor.Kind, actor.Client = storage.EditingAgent, state.EditorAgent
		return actor
	}
	for _, p := range state.Presence {
		if p.Kind != storage.EditingDesk && p.SavedRevision == state.DraftRevision {
			actor.Kind, actor.Client = p.Kind, p.Client
			break
		}
	}
	return actor
}

// liveContent streams editing events for one article as server-sent events: "presence" with
// the complete editors and locks, "saved" for a new draft revision, "changed" for a new version
// without one, and "closed" when the session or article no longer allows the stream.
func (a *API) liveContent(w http.ResponseWriter, r *http.Request, p access.Principal) {
	status, ok := a.target(w, r, p)
	if !ok {
		return
	}
	cookie, err := r.Cookie(a.cookie)
	if err != nil {
		failure(w, access.ErrCredentials)
		return
	}
	token := cookie.Value
	sub := a.presence.Subscribe(status.ContentID)
	if sub == nil {
		w.Header().Set("Retry-After", "30")
		problem(w, http.StatusServiceUnavailable, "live-unavailable", "Live editing is busy on this server. The editor still saves and checks versions.")
		return
	}
	defer sub.Close()
	controller := http.NewResponseController(w)
	// The server's read deadline would cancel a long stream; the request has no body to read.
	_ = controller.SetReadDeadline(time.Time{})
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	write := func(event string, data any) bool {
		var body bytes.Buffer
		if event != "" {
			body.WriteString("event: " + event + "\ndata: ")
			if err := json.NewEncoder(&body).Encode(data); err != nil {
				return false
			}
			body.WriteString("\n")
		} else {
			body.WriteString(": ping\n\n")
		}
		_ = controller.SetWriteDeadline(time.Now().Add(liveWriteTimeout))
		if _, err := w.Write(body.Bytes()); err != nil {
			return false
		}
		return controller.Flush() == nil
	}
	if _, err := w.Write([]byte("retry: 3000\n\n")); err != nil {
		return
	}
	ctx := r.Context()
	ping := time.NewTicker(livePing)
	defer ping.Stop()
	checked := time.Now()
	// The session, its grant and the article's language are checked again before releasing a
	// change once the last check is older than liveAuthInterval.
	allowed := func(locale string) bool {
		if time.Since(checked) < liveAuthInterval {
			return true
		}
		current, err := a.identity.Authenticate(ctx, a.siteID, token)
		if err != nil || current.UserID != p.UserID || !current.Allows(access.ReadDraft, locale) {
			return false
		}
		checked = time.Now()
		return true
	}
	var sent *presence.State
	var view []byte
	for {
		select {
		case <-ctx.Done():
			return
		case <-ping.C:
			if !allowed(status.Locale) {
				write("closed", map[string]string{"reason": "access"})
				return
			}
			if !write("", nil) {
				return
			}
		case state := <-sub.Updates():
			if !state.Found || state.Trashed || state.Locale != status.Locale {
				write("closed", map[string]string{"reason": "unavailable"})
				return
			}
			if !allowed(state.Locale) {
				write("closed", map[string]string{"reason": "access"})
				return
			}
			if sent != nil && state.DraftRevision != sent.DraftRevision {
				if !write("saved", editingSavedEvent{Revision: state.DraftRevision, Version: state.Version, Actor: savedActor(state)}) {
					return
				}
			} else if sent != nil && state.Version != sent.Version {
				if !write("changed", map[string]int64{"version": state.Version}) {
					return
				}
			}
			next := editingView(state)
			encoded, _ := json.Marshal(next)
			if !bytes.Equal(encoded, view) {
				if !write("presence", next) {
					return
				}
				view = encoded
			}
			sent = &state
		}
	}
}

// editingTarget resolves the article and the desk session for a presence write.
func (a *API) editingTarget(w http.ResponseWriter, r *http.Request, p access.Principal) (storage.EditingSession, storage.ContentStatus, bool) {
	status, ok := a.target(w, r, p)
	if !ok {
		return storage.EditingSession{}, status, false
	}
	digest, ok := a.requestSessionDigest(w, r)
	if !ok {
		return storage.EditingSession{}, status, false
	}
	return storage.EditingSession{SiteID: a.siteID, ContentID: status.ContentID, ActorID: p.UserID, Digest: digest}, status, true
}

func editingPresenceID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("presence"))
	if err != nil || id == uuid.Nil || id.String() != r.PathValue("presence") {
		failure(w, storage.ErrNotFound)
		return uuid.Nil, false
	}
	return id, true
}

func editingFailure(w http.ResponseWriter, err error) {
	if held, ok := errors.AsType[*storage.EditingLockHeld](err); ok {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(map[string]any{"type": "urn:pressprout:problem:lock-held", "status": http.StatusConflict,
			"title":  "Another editor holds this place. Take it over to edit it.",
			"holder": editingEditor{PresenceID: held.Holder.PresenceID, ActorID: held.Holder.ActorID, Name: held.Holder.Name, Kind: held.Holder.Kind, Focus: held.Holder.Focus}})
		return
	}
	if errors.Is(err, storage.ErrNotFound) {
		problem(w, http.StatusNotFound, "presence-expired", "This editing presence has ended. Join again.")
		return
	}
	failure(w, err)
}

// joinEditing adds this desk tab to the article's presence.
func (a *API) joinEditing(w http.ResponseWriter, r *http.Request, p access.Principal) {
	session, _, ok := a.editingTarget(w, r, p)
	if !ok {
		return
	}
	joined, err := a.store.JoinEditing(r.Context(), session)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"presence_id": joined.PresenceID, "heartbeat_seconds": int(storage.EditingHeartbeat / time.Second),
		"lease_seconds": int(storage.EditingPresenceLease / time.Second), "lock_seconds": int(storage.EditingLockLease / time.Second)})
}

// touchEditing renews this tab's presence and records where it is.
func (a *API) touchEditing(w http.ResponseWriter, r *http.Request, p access.Principal) {
	session, _, ok := a.editingTarget(w, r, p)
	if !ok {
		return
	}
	id, ok := editingPresenceID(w, r)
	if !ok {
		return
	}
	var in struct {
		Focus *string `json:"focus"`
	}
	if !decode(w, r, &in, 1<<10) {
		return
	}
	focus := ""
	if in.Focus != nil {
		focus = *in.Focus
		if !storage.ValidEditingPath(focus) {
			problem(w, http.StatusUnprocessableEntity, "invalid", "Name the title, the slug, a block or a field occurrence.")
			return
		}
	}
	expires, err := a.store.TouchEditing(r.Context(), session, id, focus)
	if err != nil {
		editingFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"expires_at": expires})
}

// leaveEditing removes this tab's presence and the places it held.
func (a *API) leaveEditing(w http.ResponseWriter, r *http.Request, p access.Principal) {
	session, _, ok := a.editingTarget(w, r, p)
	if !ok {
		return
	}
	id, ok := editingPresenceID(w, r)
	if !ok {
		return
	}
	if err := a.store.LeaveEditing(r.Context(), session, id); err != nil {
		failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// editingLock takes, renews or releases a place for this tab. Taking needs the content or SEO
// capability in the article's language.
func (a *API) editingLock(w http.ResponseWriter, r *http.Request, p access.Principal) {
	session, status, ok := a.editingTarget(w, r, p)
	if !ok {
		return
	}
	id, ok := editingPresenceID(w, r)
	if !ok {
		return
	}
	path := r.PathValue("path")
	if !storage.ValidEditingPath(path) {
		problem(w, http.StatusUnprocessableEntity, "invalid", "Name the title, the slug, the article, a block or a field occurrence.")
		return
	}
	if r.Method == http.MethodDelete {
		if err := a.store.ReleaseEditingLock(r.Context(), session, id, path); err != nil {
			failure(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !p.Allows(access.Content, status.Locale) && !p.Allows(access.SEO, status.Locale) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot edit this article.")
		return
	}
	var in struct {
		TakeOver bool `json:"take_over"`
	}
	// The body is optional: a plain renewal sends none.
	if (r.ContentLength != 0 || r.Header.Get("Content-Type") != "") && !decodeJSON(w, r, &in, 1<<10, true) {
		return
	}
	lock, err := a.store.TakeEditingLock(r.Context(), session, id, path, in.TakeOver)
	if err != nil {
		editingFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": lock.Path, "presence_id": lock.PresenceID, "taken_from": lock.TakenFrom, "expires_at": lock.ExpiresAt})
}

// editingSettings reads or saves the site's editing policy. Every desk reader may read it;
// saving needs the settings capability.
func (a *API) editingSettings(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.ReadDraft, p.Locale) && !p.Allows(access.Settings, "") {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot read the editing settings.")
		return
	}
	if r.Method == http.MethodGet {
		settings, err := a.store.EditingSettings(r.Context(), a.siteID)
		if err != nil {
			failure(w, err)
			return
		}
		w.Header().Set("ETag", versionTag(settings.Version))
		writeJSON(w, http.StatusOK, settings)
		return
	}
	if !p.Allows(access.Settings, "") {
		problem(w, http.StatusForbidden, "forbidden", "Only an account with the settings capability can change editing settings.")
		return
	}
	expected, ok := requiredVersion(w, r, 0, "editing settings")
	if !ok {
		return
	}
	var in struct {
		Exclusive *bool `json:"exclusive_editing"`
	}
	if !decode(w, r, &in, 1<<10) {
		return
	}
	if in.Exclusive == nil {
		problem(w, http.StatusUnprocessableEntity, "invalid", "Choose whether exclusive editing is on.")
		return
	}
	saved, err := a.store.SetEditingSettings(r.Context(), a.siteID, expected, *in.Exclusive)
	if errors.Is(err, storage.ErrConflict) {
		w.Header().Set("ETag", versionTag(saved.Version))
		problem(w, http.StatusPreconditionFailed, "stale", "Editing settings have changed. Reload them before saving again.")
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(saved.Version))
	writeJSON(w, http.StatusOK, saved)
}
