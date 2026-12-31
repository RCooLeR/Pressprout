package httpapi

import (
	"errors"
	"net/http"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/editorialservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

type article = editorialservice.Article
type draft = editorialservice.Draft
type draftFields = editorialservice.DraftFields

func view(status storage.ContentStatus, snap storage.Snapshot) article {
	return editorialservice.View(status, snap)
}

func sendArticle(w http.ResponseWriter, code int, data article) {
	w.Header().Set("ETag", versionTag(data.Version))
	writeJSON(w, code, data)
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
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	a.authorityCreateDraft(w, r, storage.OperationAuthority(authority))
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
	if !p.Access.Item(access.ReadDraft, status.Target()) {
		failure(w, storage.ErrNotFound)
		return status, false
	}
	return status, true
}

func (a *API) content(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodPut {
		a.sessionDraft(w, r, p)
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	op := "publish"
	if r.Method == http.MethodDelete {
		op = "unpublish"
	}
	a.authorityPublication(w, r, storage.OperationAuthority(authority), id, op)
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

// readsSchemas reports whether the account may list content types and read their
// fields: draft readers, and those who manage the types or the public forms.
func readsSchemas(p access.Principal) bool {
	return p.Access.Anywhere(access.ReadDraft) || p.Access.Site(access.Settings) || p.Access.AnyPlace(access.Forms)
}

func (a *API) scopedTypeID(w http.ResponseWriter, r *http.Request, p access.Principal) (uuid.UUID, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return uuid.Nil, false
	}
	if !p.Access.Site(access.Settings) && (r.Method == http.MethodPut || !readsSchemas(p)) {
		problem(w, 403, "forbidden", "Schema changes require an administrator.")
		return uuid.Nil, false
	}
	return id, true
}

func (a *API) moduleFields(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Anywhere(access.Content) {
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

type schemaStatusResponse struct {
	storage.TypeSchemaStatus
	Warnings []storage.SchemaWarning `json:"warnings,omitempty"`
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
	var warnings []storage.SchemaWarning
	if r.Method == http.MethodPut {
		if !condition(w, r, state.Version) {
			return
		}
		var def storage.TypeDefinition
		if !decode(w, r, &def, storage.MaxSchemaTransferBytes) {
			return
		}
		if def.SiteID != a.siteID || def.TypeID != id {
			failure(w, storage.ErrInvalid)
			return
		}
		priorFields := state.Definition.Fields
		priorVersion := state.Version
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
		if version > priorVersion {
			warnings, err = a.store.SchemaRenameWarnings(r.Context(), a.siteID, id, priorFields, def.Fields, version-1)
			if err != nil {
				failure(w, err)
				return
			}
		}
		def.DeletedFieldIDs = nil
		state = storage.TypeSchemaStatus{Version: version, Definition: def}
	}
	w.Header().Set("ETag", versionTag(state.Version))
	writeJSON(w, 200, schemaStatusResponse{TypeSchemaStatus: state, Warnings: warnings})
}
