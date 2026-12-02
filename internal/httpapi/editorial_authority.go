package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/content"
	"pressprout/internal/storage"
)

// Private draft HEAD responses never release an encoded body, including errors.
type editorialHeadWriter struct{ http.ResponseWriter }

func (editorialHeadWriter) Write(data []byte) (int, error) { return len(data), nil }

func editorialAuthorityFailure(w http.ResponseWriter, err error) {
	w.Header().Del("ETag")
	w.Header().Del("Content-Length")
	if errors.Is(err, storage.ErrEditorialCredentials) {
		err = access.ErrCredentials
	}
	failure(w, err)
}

func (a *API) draftAuthority(w http.ResponseWriter, r *http.Request, p access.Principal) (storage.EditorialAuthority, bool) {
	digest, ok := a.requestSessionDigest(w, r)
	if !ok {
		return storage.EditorialAuthority{}, false
	}
	epoch, err := a.store.RuntimeEpoch(r.Context())
	if err != nil {
		editorialAuthorityFailure(w, err)
		return storage.EditorialAuthority{}, false
	}
	return storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: a.siteID, ActorID: p.UserID, SessionDigest: digest, ExpectedEpoch: epoch}, true
}

func (a *API) releaseDraft(w http.ResponseWriter, r *http.Request, result storage.EditorialDraftResult) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	var body bytes.Buffer
	if err := json.NewEncoder(&body).Encode(view(result.Status, result.Snapshot)); err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	// Native fields already account for sixfold text escaping and per-value
	// metadata. Allow the body and fixed article envelope alongside that bound.
	if body.Len() > storage.MaxFieldsDocumentBytes+6*storage.MaxJSONBytes+(1<<20) {
		editorialAuthorityFailure(w, storage.ErrInvalid)
		return
	}
	if err := a.store.FenceEditorialDraftRelease(r.Context(), result.Release); err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("ETag", versionTag(result.Status.Version))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body.Bytes())
	}
	a.notePersonalKeyUse(r, result.Release)
}

func (a *API) sessionDraft(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	a.authorityDraft(w, r, authority, id)
}

func (a *API) authorityDraft(w http.ResponseWriter, r *http.Request, authority storage.EditorialAuthority, id uuid.UUID) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	current, err := a.store.ReadEditorialDraft(r.Context(), authority, id)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	if r.Method != http.MethodPut {
		a.releaseDraft(w, r, current)
		return
	}
	if !current.CanEdit {
		if err := a.store.FenceEditorialDraftRelease(r.Context(), current.Release); err != nil {
			editorialAuthorityFailure(w, err)
			return
		}
		editorialAuthorityFailure(w, storage.ErrForbidden)
		return
	}
	// Verify live authority before exposing the current ETag on missing/stale CAS.
	if err := a.store.FenceEditorialDraftRelease(r.Context(), current.Release); err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	if !condition(w, r, current.Status.Version) {
		return
	}
	var in draft
	if !decode(w, r, &in, storage.MaxFieldsDocumentBytes+storage.MaxJSONBytes+(1<<20)) {
		return
	}
	if in.LayoutKey != nil {
		valid, layoutErr := a.editorialDraftLayout(r.Context(), *in.LayoutKey, current.Snapshot.LayoutKey)
		if layoutErr != nil || !valid {
			if fenceErr := a.store.FenceEditorialDraftRelease(r.Context(), current.Release); fenceErr != nil {
				editorialAuthorityFailure(w, fenceErr)
				return
			}
			if layoutErr != nil {
				editorialAuthorityFailure(w, layoutErr)
			} else {
				problem(w, 422, "invalid-layout", "Choose an article layout offered by the active theme.")
			}
			return
		}
	}
	saved, err := a.store.SaveEditorialDraft(r.Context(), authority, storage.EditorialDraftChange{ContentID: id, ExpectedVersion: current.Status.Version,
		Title: in.Title, Slug: in.Slug, Body: in.Body, Values: in.Values, TermIDs: in.TermIDs, LayoutKey: in.LayoutKey,
		FeaturedImageVersionID: in.FeaturedImage.VersionID, ModuleOverrides: in.ModuleOverrides})
	if err != nil {
		if errors.Is(err, storage.ErrConflict) {
			latest, readErr := a.store.ReadEditorialDraft(r.Context(), authority, id)
			if readErr != nil {
				editorialAuthorityFailure(w, readErr)
				return
			}
			if fenceErr := a.store.FenceEditorialDraftRelease(r.Context(), latest.Release); fenceErr != nil {
				editorialAuthorityFailure(w, fenceErr)
				return
			}
			if !condition(w, r, latest.Status.Version) {
				return
			}
		}
		editorialAuthorityFailure(w, err)
		return
	}
	a.releaseDraft(w, r, saved)
}

// Use the already prepared native snapshot for retained layouts. Theme lookup
// happens outside SQL; any data-dependent failure is fenced before release.
func (a *API) editorialDraftLayout(ctx context.Context, key, retained string) (bool, error) {
	if key == "" {
		return true, nil
	}
	if !content.ValidLayoutKey(key) {
		return false, nil
	}
	layouts, err := a.themeLayouts(ctx)
	if err != nil {
		return false, err
	}
	for _, layout := range layouts {
		if layout.Key == key {
			return true, nil
		}
	}
	return key == retained, nil
}
