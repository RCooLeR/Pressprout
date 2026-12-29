package httpapi

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func usageCursor(value string) (*storage.ReferenceUsageCursor, bool) {
	if value == "" {
		return nil, true
	}
	if len(value) != base64.RawURLEncoding.EncodedLen(28) {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(value)
	if err != nil || len(raw) != 28 {
		return nil, false
	}
	return &storage.ReferenceUsageCursor{ContentID: uuid.UUID(raw[:16]),
		Revision: int64(binary.BigEndian.Uint64(raw[16:24])), Ordinal: int(binary.BigEndian.Uint32(raw[24:]))}, true
}

func nextUsageCursor(entry storage.ReferenceUse) string {
	var raw [28]byte
	copy(raw[:16], entry.ContentID[:])
	binary.BigEndian.PutUint64(raw[16:24], uint64(entry.Revision))
	binary.BigEndian.PutUint32(raw[24:], uint32(entry.Ordinal))
	return base64.RawURLEncoding.EncodeToString(raw[:])
}

func (a *API) articleReferenceUsage(w http.ResponseWriter, r *http.Request, p access.Principal) {
	status, ok := a.scopedStatus(w, r, p)
	if !ok {
		return
	}
	a.referenceUsage(w, r, p, "article", status.ContentID)
}

// Applying a replacement creates an ordinary draft. Existing public,
// scheduled, and historical revisions continue to use their exact selections.
func (a *API) referenceChange(w http.ResponseWriter, r *http.Request, p access.Principal) {
	status, ok := a.target(w, r, p)
	if !ok {
		return
	}
	if !p.Access.Item(access.Content, storage.TargetOf(status)) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot edit this source draft.")
		return
	}
	action := r.PathValue("action")
	if action != "preview" && action != "apply" {
		failure(w, storage.ErrNotFound)
		return
	}
	if action == "apply" && !condition(w, r, status.Version) {
		return
	}
	var change storage.ReferenceChange
	if !decode(w, r, &change, 4<<10) {
		return
	}
	input, preview, err := a.store.PlanReferenceChange(r.Context(), status, scope(p, access.ReadDraft), p.UserID,
		p.Access.MediaIn(a.gardenPlace(status.GardenID)), change)
	if err != nil {
		a.transitionError(w, r, status, err)
		return
	}
	owner := preview.OutputStatus
	if !p.Access.Item(access.Content, storage.TargetOf(owner)) {
		failure(w, storage.ErrNotFound)
		return
	}
	if action == "preview" {
		writeJSON(w, http.StatusOK, preview)
		return
	}
	input.Access = &p.Access
	snap, err := a.store.SaveDraft(r.Context(), input)
	if err != nil {
		a.transitionError(w, r, status, err)
		return
	}
	owner.Version, owner.DraftRevision = snap.Version, snap.Revision
	sendArticle(w, http.StatusOK, view(owner, snap))
}

func (a *API) mediaReferenceUsage(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Anywhere(access.ReadDraft) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot read draft reference usage.")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	allowPrivate := a.canReadPrivateMediaVersion(r.Context(), p, id)
	items, err := a.store.EditorialMediaSummaries(r.Context(), p.SiteID, []uuid.UUID{id}, allowPrivate)
	if err != nil {
		failure(w, err)
		return
	}
	if len(items) != 1 {
		failure(w, storage.ErrNotFound)
		return
	}
	a.referenceUsage(w, r, p, "media", id)
}

// A publisher may compare replacements for an immutable edition without
// holding the content capability. Only the existing draft-change route can save.
func (a *API) previewSelectedMedia(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Anywhere(access.ReadDraft) || !(p.Access.Anywhere(access.Content) || p.Access.Anywhere(access.Publish)) {
		problem(w, http.StatusForbidden, "forbidden", "A replacement preview requires editorial or publication access.")
		return
	}
	article, ok := pathID(w, r)
	if !ok {
		return
	}
	var in struct {
		Scope          string    `json:"scope"`
		TargetID       uuid.UUID `json:"target_id"`
		SourceRevision int64     `json:"source_revision"`
		Ordinal        *int      `json:"ordinal"`
		ReplacementID  uuid.UUID `json:"replacement_id"`
	}
	if !decode(w, r, &in, 4<<10) {
		return
	}
	if in.Ordinal == nil {
		failure(w, storage.ErrInvalid)
		return
	}
	impact, err := a.store.PreviewSelectedMedia(r.Context(), scope(p, access.ReadDraft), article, storage.SelectedMediaReplacement{
		Stage: in.Scope, TargetID: in.TargetID, Revision: in.SourceRevision, Ordinal: *in.Ordinal, ReplacementID: in.ReplacementID,
	})
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, impact)
}

func (a *API) referenceUsage(w http.ResponseWriter, r *http.Request, p access.Principal, kind string, id uuid.UUID) {
	invalid := func() {
		problem(w, http.StatusBadRequest, "reference-usage-query", "Choose draft, scheduled, public, or history usage and use the returned page cursor.")
	}
	if len(r.URL.RawQuery) > 512 {
		invalid()
		return
	}
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		invalid()
		return
	}
	for key, all := range values {
		if (key != "scope" && key != "after" && key != "limit") || len(all) != 1 || all[0] == "" {
			invalid()
			return
		}
	}
	stage := values.Get("scope")
	switch stage {
	case "":
		stage = "draft"
	case "draft", "scheduled", "public", "history":
	default:
		invalid()
		return
	}
	limit := 30
	if configured := values.Get("limit"); configured != "" {
		limit, err = strconv.Atoi(configured)
		if err != nil || limit < 1 || limit > 100 {
			invalid()
			return
		}
	}
	after, valid := usageCursor(values.Get("after"))
	if !valid {
		invalid()
		return
	}
	items, err := a.store.ReferenceUsage(r.Context(), storage.ReferenceUsageQuery{
		Scope: scope(p, access.ReadDraft), Kind: kind, Stage: stage, TargetID: id, After: after, Limit: limit + 1,
	})
	if errors.Is(err, storage.ErrInvalid) {
		invalid()
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	response := struct {
		Items []storage.ReferenceUse `json:"items"`
		Next  string                 `json:"next,omitempty"`
	}{Items: items}
	if len(items) > limit {
		response.Items = items[:limit]
		response.Next = nextUsageCursor(response.Items[limit-1])
	}
	writeJSON(w, http.StatusOK, response)
}
