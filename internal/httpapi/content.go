package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"pressprout/internal/access"
	"pressprout/internal/content"
	"pressprout/internal/storage"
)

type article struct {
	storage.ContentStatus
	PublicationEventID     uuid.UUID                    `json:"publication_event_id,omitzero"`
	WordPressAttribution   storage.WordPressAttribution `json:"wordpress_attribution,omitzero"`
	Title                  string                       `json:"title"`
	Slug                   string                       `json:"slug"`
	Body                   json.RawMessage              `json:"body"`
	Values                 []storage.FieldValue         `json:"values"`
	SchemaVersion          int64                        `json:"schema_version"`
	SharedEditionID        *uuid.UUID                   `json:"shared_edition_id,omitempty"`
	TermIDs                []uuid.UUID                  `json:"term_ids"`
	LayoutKey              string                       `json:"layout_key"`
	FeaturedImageVersionID *uuid.UUID                   `json:"featured_image_version_id,omitempty"`
	ModuleOverrides        map[string]int64             `json:"module_overrides,omitempty"`
	DroppedTermIDs         []uuid.UUID                  `json:"dropped_term_ids,omitempty"`
}

type draft struct {
	draftFields
	LayoutKey *string `json:"layout_key"`
}

type draftFields struct {
	Title           string                     `json:"title"`
	Slug            string                     `json:"slug"`
	Body            json.RawMessage            `json:"body"`
	Values          []storage.FieldValue       `json:"values"`
	TermIDs         []uuid.UUID                `json:"term_ids,omitempty"`
	FeaturedImage   content.FeaturedImageInput `json:"featured_image_version_id"`
	ModuleOverrides map[string]*int64          `json:"module_overrides"`
}

func view(status storage.ContentStatus, snap storage.Snapshot) article {
	result := article{ContentStatus: status, Title: snap.Title, Slug: snap.Slug, Body: snap.Body,
		Values: snap.Values, SchemaVersion: snap.SchemaVersion, TermIDs: snap.TermIDs, LayoutKey: snap.LayoutKey,
		FeaturedImageVersionID: snap.FeaturedImageVersionID, WordPressAttribution: snap.Attribution, ModuleOverrides: snap.ModuleOverrides, DroppedTermIDs: snap.DroppedTermIDs}
	if snap.SharedEditionID != uuid.Nil {
		result.SharedEditionID = &snap.SharedEditionID
	}
	return result
}

func sendArticle(w http.ResponseWriter, code int, data article) {
	w.Header().Set("ETag", versionTag(data.Version))
	writeJSON(w, code, data)
}

func (a *API) projectSnapshot(w http.ResponseWriter, r *http.Request, p access.Principal, snap *storage.Snapshot) bool {
	values, err := a.store.VisibleEditorialValues(r.Context(), a.siteID, snap.TypeID, string(p.Role), snap.Values)
	if err != nil {
		failure(w, err)
		return false
	}
	snap.Values = values
	return true
}

func (a *API) sendEditorialArticle(w http.ResponseWriter, r *http.Request, p access.Principal, code int, status storage.ContentStatus, snap storage.Snapshot) {
	if a.projectSnapshot(w, r, p, &snap) {
		sendArticle(w, code, view(status, snap))
	}
}

func pathID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || id == uuid.Nil {
		failure(w, storage.ErrNotFound)
		return uuid.Nil, false
	}
	return id, true
}

func (a *API) create(w http.ResponseWriter, r *http.Request, p access.Principal) {
	var in struct {
		draft
		TypeID uuid.UUID `json:"type_id"`
		Locale string    `json:"locale"`
	}
	if !decode(w, r, &in, storage.MaxFieldsDocumentBytes+storage.MaxJSONBytes+(1<<20)) {
		return
	}
	locale, err := storage.CanonicalLocale(in.Locale)
	if err != nil {
		failure(w, err)
		return
	}
	if !p.Allows(access.Edit, locale, uuid.Nil) {
		problem(w, 403, "forbidden", "This account cannot create an item in the requested locale.")
		return
	}
	// Resolve the type within the authenticated site before submitting a draft.
	if _, err := a.store.TypeSchemaStatus(r.Context(), a.siteID, in.TypeID); err != nil {
		failure(w, err)
		return
	}
	var layoutKey string
	if in.LayoutKey != nil {
		if !a.allowLayout(w, r, *in.LayoutKey, nil) {
			return
		}
		layoutKey = *in.LayoutKey
	}
	referenceScope := scope(p)
	snap, err := a.store.CreateDraft(r.Context(), storage.CreateDraftInput{SiteID: a.siteID, TypeID: in.TypeID,
		OwnerID: p.UserID, EditorID: p.UserID, Locale: locale, Title: in.Title, Slug: in.Slug, Body: in.Body, Values: in.Values, FieldEditRole: string(p.Role),
		TermIDs: in.TermIDs, LayoutKey: layoutKey, FeaturedImageVersionID: in.FeaturedImage.VersionID, ModuleOverrides: in.ModuleOverrides,
		ReferenceScope: &referenceScope, CanSelectPrivateMedia: p.Allows(access.Operate, "", uuid.Nil)})
	if err != nil {
		failure(w, err)
		return
	}
	// A later write may already have advanced the live pointer. This receipt
	// describes precisely the version that this request committed.
	status := storage.ContentStatus{ContentID: snap.ContentID, TypeID: snap.TypeID, Locale: locale, Version: snap.Version, DraftRevision: snap.Revision}
	w.Header().Set("Location", "/api/v1/content/"+snap.ContentID.String())
	a.sendEditorialArticle(w, r, p, 201, status, snap)
}

func (a *API) target(w http.ResponseWriter, r *http.Request, p access.Principal) (storage.ContentStatus, bool) {
	status, ok := a.scopedStatus(w, r, p)
	if ok && status.Trashed {
		failure(w, storage.ErrNotFound)
		return status, false
	}
	return status, ok
}

// Lifecycle commands also need to resolve an item after it has left the desk.
// Apply identical scope checks before the command can inspect its state.
func (a *API) scopedStatus(w http.ResponseWriter, r *http.Request, p access.Principal) (storage.ContentStatus, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return storage.ContentStatus{}, false
	}
	status, err := a.store.ContentStatus(r.Context(), a.siteID, id)
	if err != nil {
		failure(w, err)
		return status, false
	}
	if !p.Allows(access.ReadDraft, status.Locale, id) {
		failure(w, storage.ErrNotFound)
		return status, false
	}
	return status, true
}

func (a *API) content(w http.ResponseWriter, r *http.Request, p access.Principal) {
	status, ok := a.target(w, r, p)
	if !ok {
		return
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		snap, err := a.store.GetRevision(r.Context(), status.ContentID, status.TypeID, status.DraftRevision)
		if err != nil {
			failure(w, err)
			return
		}
		a.sendEditorialArticle(w, r, p, 200, status, snap)
		return
	}
	cap := access.Publish
	if r.Method == http.MethodPut {
		cap = access.Edit
	}
	if !p.Allows(cap, status.Locale, status.ContentID) {
		problem(w, 403, "forbidden", "This account cannot perform this action.")
		return
	}
	if !condition(w, r, status.Version) {
		return
	}
	if r.Method == http.MethodPut {
		var in draft
		if !decode(w, r, &in, storage.MaxFieldsDocumentBytes+storage.MaxJSONBytes+(1<<20)) {
			return
		}
		if in.LayoutKey != nil && !a.allowLayout(w, r, *in.LayoutKey, &status) {
			return
		}
		referenceScope := scope(p)
		snap, err := a.store.SaveDraft(r.Context(), storage.SaveDraftInput{ContentID: status.ContentID, TypeID: status.TypeID,
			EditorID: p.UserID, ExpectedVersion: status.Version, Title: in.Title, Slug: in.Slug, Body: in.Body, Values: in.Values, FieldEditRole: string(p.Role),
			TermIDs: in.TermIDs, LayoutKey: in.LayoutKey, FeaturedImageVersionID: in.FeaturedImage.VersionID, ModuleOverrides: in.ModuleOverrides,
			ReferenceScope: &referenceScope, CanSelectPrivateMedia: p.Allows(access.Operate, "", uuid.Nil)})
		if err != nil {
			a.transitionError(w, r, status, err)
			return
		}
		status.Version, status.DraftRevision = snap.Version, snap.Revision
		a.sendEditorialArticle(w, r, p, 200, status, snap)
		return
	}
	ctx, capture := a.beginPublicationTrace(r)
	snap, err := a.store.GetRevision(ctx, status.ContentID, status.TypeID, status.DraftRevision)
	if err != nil {
		failure(w, err)
		return
	}
	if !a.projectSnapshot(w, r, p, &snap) {
		return
	}
	change := storage.PublicationChange{SiteID: a.siteID, ContentID: status.ContentID, ActorID: p.UserID, ExpectedVersion: status.Version}
	var eventID uuid.UUID
	var revision int64
	outcome := "content.published"
	if r.Method == http.MethodDelete {
		eventID, err = a.store.UnpublishWithEvent(ctx, change)
		if err != nil {
			a.transitionError(w, r, status, err)
			return
		}
		outcome = "content.unpublished"
		if status.PublishedRevision != nil {
			revision = *status.PublishedRevision
		}
		status.PublishedRevision, status.Path, status.Visibility = nil, nil, nil
		status.Generation++
	} else {
		var in struct {
			Revision   int64  `json:"revision"`
			Path       string `json:"path"`
			Visibility string `json:"visibility"`
		}
		if !decode(w, r, &in, 8<<10) {
			return
		}
		published, committed, err := a.store.PublishWithEvent(ctx, storage.PublishInput{PublicationChange: change, HostID: a.hostID,
			Revision: in.Revision, Path: in.Path, Visibility: in.Visibility})
		if err != nil {
			a.transitionError(w, r, status, err)
			return
		}
		status.PublishedRevision, status.Path, status.Visibility = &published.Revision, &published.Path, &in.Visibility
		status.Generation = published.Generation
		eventID, revision = committed, published.Revision
	}
	status.Version++
	a.sendPublication(w, view(status, snap), capture, eventID, outcome, revision)
}

func (a *API) transitionError(w http.ResponseWriter, r *http.Request, prior storage.ContentStatus, err error) {
	if errors.Is(err, storage.ErrConflict) {
		state, readErr := a.store.ContentStatus(r.Context(), a.siteID, prior.ContentID)
		if readErr != nil {
			failure(w, readErr)
			return
		}
		if state.Version != prior.Version {
			condition(w, r, state.Version)
			return
		}
	}
	failure(w, err)
}

func (a *API) scopedTypeID(w http.ResponseWriter, r *http.Request, p access.Principal) (uuid.UUID, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return uuid.Nil, false
	}
	if !p.Allows(access.Operate, "", uuid.Nil) {
		if r.Method == http.MethodPut || !p.Allows(access.ReadDraft, p.Locale, p.ContentID) {
			problem(w, 403, "forbidden", "Schema changes require an administrator.")
			return uuid.Nil, false
		}
		if p.ContentID != uuid.Nil {
			item, err := a.store.ContentStatus(r.Context(), a.siteID, p.ContentID)
			if err != nil {
				failure(w, err)
				return uuid.Nil, false
			}
			if item.Trashed || item.TypeID != id || !p.Allows(access.ReadDraft, item.Locale, item.ContentID) {
				failure(w, storage.ErrNotFound)
				return uuid.Nil, false
			}
		}
	}
	return id, true
}

func (a *API) moduleFields(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Edit, p.Locale, p.ContentID) {
		problem(w, 403, "forbidden", "This account cannot edit articles.")
		return
	}
	id, ok := a.scopedTypeID(w, r, p)
	if !ok {
		return
	}
	fields, err := a.store.EditorialModuleFields(r.Context(), a.siteID, id)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": fields})
}

func (a *API) schema(w http.ResponseWriter, r *http.Request, p access.Principal) {
	id, ok := a.scopedTypeID(w, r, p)
	if !ok {
		return
	}
	state, err := a.store.TypeSchemaStatus(r.Context(), a.siteID, id)
	if err != nil {
		failure(w, err)
		return
	}
	if r.Method == http.MethodPut {
		if !condition(w, r, state.Version) {
			return
		}
		var def storage.TypeDefinition
		if !decode(w, r, &def, storage.MaxJSONBytes) {
			return
		}
		if def.SiteID != a.siteID || def.TypeID != id {
			failure(w, storage.ErrInvalid)
			return
		}
		version, err := a.store.UpdateTypeSchema(r.Context(), def, state.Version)
		if err != nil {
			if errors.Is(err, storage.ErrConflict) {
				current, readErr := a.store.TypeSchemaStatus(r.Context(), a.siteID, id)
				if readErr != nil {
					failure(w, readErr)
					return
				}
				if current.Version != state.Version {
					condition(w, r, current.Version)
					return
				}
			}
			failure(w, err)
			return
		}
		state = storage.TypeSchemaStatus{Version: version, Definition: def}
	}
	w.Header().Set("ETag", versionTag(state.Version))
	var fieldAccess *storage.EditorialFieldAccess
	if !p.Allows(access.Operate, "", uuid.Nil) {
		state.Definition.Fields, fieldAccess = storage.ProjectEditorialSchema(state.Definition.Fields, string(p.Role))
		// A proposed policy can reveal a currently hidden field or introduce a
		// new private one. Keep ordinary schema progress visible to editors.
		if state.Update != nil && (fieldAccess != nil ||
			len(storage.HiddenEditorialFields(state.Update.Definition.Fields, string(p.Role))) != 0) {
			state.Update = nil
		}
	}
	writeJSON(w, 200, struct {
		storage.TypeSchemaStatus
		FieldAccess *storage.EditorialFieldAccess `json:"field_access,omitempty"`
	}{state, fieldAccess})
}
