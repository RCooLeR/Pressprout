package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/editorialservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type saveDraftRequest struct {
	Title           *string                                           `json:"title"`
	Slug            *string                                           `json:"slug"`
	Body            json.RawMessage                                   `json:"body"`
	Values          editorialservice.PatchValue[[]storage.FieldValue] `json:"values"`
	SetValues       []editorialservice.SetFieldValue                  `json:"set_values"`
	AddValues       []editorialservice.AddFieldValue                  `json:"add_values"`
	RemoveValues    []uuid.UUID                                       `json:"remove_values"`
	TermIDs         []uuid.UUID                                       `json:"term_ids"`
	LayoutKey       *string                                           `json:"layout_key"`
	FeaturedImage   content.FeaturedImageInput                        `json:"featured_image_version_id"`
	ModuleOverrides map[string]*int64                                 `json:"module_overrides"`
}

func writeValuePatchProblem(w http.ResponseWriter, detail *editorialservice.ValuePatchError) {
	extra := map[string]any{"reason": detail.Reason}
	if detail.Pointer != "" {
		extra["field"] = detail.Pointer
	}
	if detail.ValueID != uuid.Nil {
		extra["value_id"] = detail.ValueID
	}
	if detail.FieldID != uuid.Nil {
		extra["field_id"] = detail.FieldID
	}
	if detail.FieldKey != "" {
		extra["field_key"] = detail.FieldKey
	}
	problemWithDetails(w, 422, "invalid", detail.Error(), extra)
}

// Private draft HEAD responses never release an encoded body, including errors.
type editorialHeadWriter struct{ http.ResponseWriter }

func (editorialHeadWriter) Write(data []byte) (int, error) { return len(data), nil }

func editorialAuthorityFailure(w http.ResponseWriter, err error) {
	w.Header().Del("ETag")
	w.Header().Del("Content-Length")
	if errors.Is(err, storage.ErrEditorialCredentials) {
		err = access.ErrCredentials
	}
	if errors.Is(err, storage.ErrSharedFieldsForbidden) {
		problem(w, http.StatusForbidden, "shared-fields-forbidden", "Editing fields shared across all languages requires content access in every language of this article.")
		return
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

func (a *API) editorialService() editorialservice.Service {
	return editorialservice.Service{
		Store:        a.store,
		Layouts:      a.themeLayouts,
		SiteID:       a.siteID,
		HostID:       a.hostID,
		PublicOrigin: a.publicOrigin,
	}
}

func (a *API) releaseDraft(w http.ResponseWriter, r *http.Request, result storage.EditorialDraftResult) {
	a.releaseDraftWithAccess(w, r, result, nil)
}

func (a *API) releaseDraftWithAccess(w http.ResponseWriter, r *http.Request, result storage.EditorialDraftResult, acc *storage.Access) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	body, err := a.editorialService().EncodeAndFenceWithAccess(r.Context(), result, acc)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("ETag", versionTag(result.Status.Version))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
	a.notePersonalKeyUse(r, result.Release)
}

func (a *API) releasePatchReceipt(w http.ResponseWriter, r *http.Request, saved storage.EditorialDraftResult, summary editorialservice.ValuePatchSummary) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	service := a.editorialService()
	receipt := editorialservice.PatchReceipt{
		ContentID:     saved.Status.ContentID,
		TypeID:        saved.Status.TypeID,
		Locale:        saved.Status.Locale,
		Version:       saved.Status.Version,
		DraftRevision: saved.Snapshot.Revision,
		ETag:          versionTag(saved.Status.Version),
		PublicURL:     service.PublicURL(r.Context(), saved.Status),
		UpdatedValues: summary.UpdatedValues,
		AddedValues:   summary.AddedValues,
	}
	if summary.HasRemovals || summary.RemovedCount > 0 {
		n := summary.RemovedCount
		receipt.RemovedCount = &n
	}
	body, err := service.EncodePayloadAndFence(r.Context(), saved.Release, receipt)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("ETag", versionTag(saved.Status.Version))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
	a.notePersonalKeyUse(r, saved.Release)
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
	a.authorityDraftWithAccess(w, r, authority, id, &p.Access)
}

func (a *API) authorityDraft(w http.ResponseWriter, r *http.Request, authority storage.EditorialAuthority, id uuid.UUID) {
	a.authorityDraftWithAccess(w, r, authority, id, nil)
}

func (a *API) authorityDraftWithAccess(w http.ResponseWriter, r *http.Request, authority storage.EditorialAuthority, id uuid.UUID, acc *storage.Access) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	service := a.editorialService()
	current, err := service.Read(r.Context(), authority, id)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	if r.Method != http.MethodPut {
		a.releaseDraftWithAccess(w, r, current, acc)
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
	var req saveDraftRequest
	bodyLimit := max(storage.MaxJSONBytes, a.store.Limits().MaxArticleBodyBytes())
	if !decode(w, r, &req, int64(storage.MaxFieldsDocumentBytes+bodyLimit+(1<<20))) {
		return
	}
	patch := editorialservice.ValuePatch{
		SetValues:    req.SetValues,
		AddValues:    req.AddValues,
		RemoveValues: req.RemoveValues,
	}
	var in draft
	var patchResult *editorialservice.ValuePatchResult
	if patch.Present() {
		if req.Values.Set {
			if fenceErr := a.store.FenceEditorialDraftRelease(r.Context(), current.Release); fenceErr != nil {
				editorialAuthorityFailure(w, fenceErr)
				return
			}
			writeValuePatchProblem(w, &editorialservice.ValuePatchError{
				Pointer: "/values",
				Reason:  "cannot combine values with set_values, add_values, or remove_values",
			})
			return
		}
		res, patchErr := editorialservice.ApplyValuePatch(current.Fields, current.Snapshot.Values, patch, "")
		if patchErr != nil {
			if fenceErr := a.store.FenceEditorialDraftRelease(r.Context(), current.Release); fenceErr != nil {
				editorialAuthorityFailure(w, fenceErr)
				return
			}
			if detail, ok := errors.AsType[*editorialservice.ValuePatchError](patchErr); ok {
				writeValuePatchProblem(w, detail)
				return
			}
			editorialAuthorityFailure(w, patchErr)
			return
		}
		patchResult = &res
		title := current.Snapshot.Title
		if req.Title != nil {
			title = *req.Title
		}
		slug := current.Snapshot.Slug
		if req.Slug != nil {
			slug = *req.Slug
		}
		body := current.Snapshot.Body
		if len(req.Body) > 0 {
			body = req.Body
		}
		in = draft{
			DraftFields: editorialservice.DraftFields{
				Title:           title,
				Slug:            slug,
				Body:            body,
				Values:          res.Values,
				TermIDs:         req.TermIDs,
				FeaturedImage:   req.FeaturedImage,
				ModuleOverrides: req.ModuleOverrides,
			},
			LayoutKey: req.LayoutKey,
		}
	} else {
		var title, slug string
		if req.Title != nil {
			title = *req.Title
		}
		if req.Slug != nil {
			slug = *req.Slug
		}
		var values []storage.FieldValue
		if req.Values.Valid {
			values = req.Values.Value
		}
		in = draft{
			DraftFields: editorialservice.DraftFields{
				Title:           title,
				Slug:            slug,
				Body:            req.Body,
				Values:          values,
				TermIDs:         req.TermIDs,
				FeaturedImage:   req.FeaturedImage,
				ModuleOverrides: req.ModuleOverrides,
			},
			LayoutKey: req.LayoutKey,
		}
	}
	saved, err := service.Save(r.Context(), authority, current, in)
	if errors.Is(err, editorialservice.ErrInvalidLayout) {
		problem(w, 422, "invalid-layout", "Choose an article layout offered by the active theme.")
		return
	}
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
		if patchResult != nil {
			if detail := patchResult.MapFieldValidationError(err); detail != nil {
				writeValuePatchProblem(w, detail)
				return
			}
		}
		editorialAuthorityFailure(w, err)
		return
	}
	if patchResult != nil {
		a.releasePatchReceipt(w, r, saved, patchResult.Summary)
		return
	}
	a.releaseDraftWithAccess(w, r, saved, acc)
}
