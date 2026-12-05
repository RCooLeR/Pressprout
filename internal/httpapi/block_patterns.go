package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/storage"
)

// Saved block patterns ("My patterns" in the block editor's inserter). Everyone who edits articles
// lists and reads them; an editing grant not limited to one article saves new ones; the creator or
// an operator renames and deletes them. The store checks the live grant again in its transaction.

type blockPatternResponse struct {
	ID         uuid.UUID       `json:"id"`
	Title      string          `json:"title"`
	BlockTypes []string        `json:"block_types"`
	CanManage  bool            `json:"can_manage"`
	CreatedAt  time.Time       `json:"created_at"`
	UpdatedAt  time.Time       `json:"updated_at"`
	Version    int64           `json:"version"`
	Document   json.RawMessage `json:"document,omitempty"`
}

func (a *API) registerBlockPatterns() {
	a.mux.HandleFunc("GET /api/v1/block-patterns", a.auth(a.listBlockPatterns))
	a.mux.HandleFunc("POST /api/v1/block-patterns", a.auth(a.createBlockPattern))
	a.mux.HandleFunc("GET /api/v1/block-patterns/{id}", a.auth(a.blockPattern))
	a.mux.HandleFunc("PATCH /api/v1/block-patterns/{id}", a.auth(a.renameBlockPattern))
	a.mux.HandleFunc("DELETE /api/v1/block-patterns/{id}", a.auth(a.deleteBlockPattern))
}

func principalGrant(p access.Principal) storage.UserGrant {
	return storage.UserGrant{Role: string(p.Role), Locale: p.Locale, ObjectID: p.ContentID, Capabilities: p.Capabilities}
}

func canSaveBlockPatterns(p access.Principal) bool {
	return p.UserID != uuid.Nil && storage.CanSaveBlockPatterns(principalGrant(p))
}

func (a *API) blockPatternView(p access.Principal, pattern storage.BlockPattern) blockPatternResponse {
	manage := p.Allows(access.Content, "", uuid.Nil) || pattern.CreatedBy == p.UserID && canSaveBlockPatterns(p)
	return blockPatternResponse{ID: pattern.ID, Title: pattern.Title, BlockTypes: pattern.BlockTypes, CanManage: manage,
		CreatedAt: pattern.CreatedAt, UpdatedAt: pattern.UpdatedAt, Version: pattern.Version, Document: pattern.Document}
}

func (a *API) requirePatternReader(w http.ResponseWriter, p access.Principal) bool {
	if p.Allows(access.Content, p.Locale, p.ContentID) {
		return true
	}
	problem(w, http.StatusForbidden, "forbidden", "Saved patterns are available to accounts that edit articles.")
	return false
}

func blockPatternFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, storage.ErrBlockPatternLimit):
		problem(w, http.StatusConflict, "block-pattern-limit", "The site already has the most saved patterns it can keep. Delete one before saving another.")
	case errors.Is(err, storage.ErrConflict):
		problem(w, http.StatusPreconditionFailed, "stale", "The pattern changed in another window. Reload the patterns before trying again.")
	case errors.Is(err, storage.ErrForbidden):
		problem(w, http.StatusForbidden, "forbidden", "Only the account that saved this pattern, or a site operator, can change it.")
	case errors.Is(err, storage.ErrInvalid):
		problem(w, http.StatusUnprocessableEntity, "invalid", strings.TrimPrefix(err.Error(), storage.ErrInvalid.Error()+": "))
	default:
		failure(w, err)
	}
}

func patternID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || id == uuid.Nil {
		problem(w, http.StatusNotFound, "not-found", "The pattern was not found.")
		return uuid.Nil, false
	}
	return id, true
}

func (a *API) listBlockPatterns(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !a.requirePatternReader(w, p) {
		return
	}
	patterns, err := a.store.BlockPatterns(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	items := make([]blockPatternResponse, len(patterns))
	for index, pattern := range patterns {
		items[index] = a.blockPatternView(p, pattern)
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (a *API) blockPattern(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !a.requirePatternReader(w, p) {
		return
	}
	id, ok := patternID(w, r)
	if !ok {
		return
	}
	pattern, err := a.store.BlockPattern(r.Context(), a.siteID, id)
	if err != nil {
		blockPatternFailure(w, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("ETag", versionTag(pattern.Version))
	writeJSON(w, http.StatusOK, a.blockPatternView(p, pattern))
}

func (a *API) createBlockPattern(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canSaveBlockPatterns(p) {
		problem(w, http.StatusForbidden, "forbidden", "Saving patterns requires an editing grant that is not limited to one article.")
		return
	}
	var in struct {
		Title    string          `json:"title"`
		Document json.RawMessage `json:"document"`
	}
	// JSON may escape every byte of the document into six bytes.
	if !decode(w, r, &in, 6*storage.MaxBlockPatternBytes+4096) {
		return
	}
	pattern, err := a.store.CreateBlockPattern(r.Context(), a.siteID, p.UserID, in.Title, in.Document)
	if err != nil {
		blockPatternFailure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(pattern.Version))
	w.Header().Set("Location", "/api/v1/block-patterns/"+pattern.ID.String())
	writeJSON(w, http.StatusCreated, a.blockPatternView(p, pattern))
}

func (a *API) renameBlockPattern(w http.ResponseWriter, r *http.Request, p access.Principal) {
	id, ok := patternID(w, r)
	if !ok {
		return
	}
	expected, ok := requiredVersion(w, r, 1, "pattern")
	if !ok {
		return
	}
	var in struct {
		Title string `json:"title"`
	}
	if !decode(w, r, &in, 8<<10) {
		return
	}
	pattern, err := a.store.RenameBlockPattern(r.Context(), a.siteID, id, p.UserID, expected, in.Title)
	if err != nil {
		blockPatternFailure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(pattern.Version))
	writeJSON(w, http.StatusOK, a.blockPatternView(p, pattern))
}

func (a *API) deleteBlockPattern(w http.ResponseWriter, r *http.Request, p access.Principal) {
	id, ok := patternID(w, r)
	if !ok {
		return
	}
	expected, ok := requiredVersion(w, r, 1, "pattern")
	if !ok {
		return
	}
	if err := a.store.DeleteBlockPattern(r.Context(), a.siteID, id, p.UserID, expected); err != nil {
		blockPatternFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
