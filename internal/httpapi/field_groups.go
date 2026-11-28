package httpapi

import (
	"context"
	"errors"
	"net/http"

	"pressprout/internal/access"
	"pressprout/internal/storage"
)

// A field group outside a content type lives in one location: an options page, the terms of
// one taxonomy, or user profiles. The desk's field group builder reads and defines them here
// with the same field definitions and versioning contract as the operator CLI.
type fieldGroupDocument struct {
	Location string                    `json:"location"`
	Key      string                    `json:"key"`
	Title    string                    `json:"title"`
	Version  int64                     `json:"version"`
	Fields   []storage.FieldDefinition `json:"fields"`
}

type fieldGroupInput struct {
	Title  string                    `json:"title"`
	Fields []storage.FieldDefinition `json:"fields"`
}

func fieldGroupLocation(location string) bool {
	switch location {
	case "options", "category", "tag", "users":
		return true
	}
	return false
}

func (a *API) readFieldGroup(ctx context.Context, location, key string) (fieldGroupDocument, error) {
	document := fieldGroupDocument{Location: location, Key: key}
	switch location {
	case "options":
		page, err := a.store.OptionPage(ctx, a.siteID, key)
		document.Title, document.Version, document.Fields = page.Title, page.Version, page.Fields
		return document, err
	case "users":
		group, err := a.store.UserFieldGroup(ctx, a.siteID, key)
		document.Title, document.Version, document.Fields = group.Title, group.Version, group.Fields
		return document, err
	default:
		group, err := a.store.TaxonomyFieldGroup(ctx, a.siteID, location, key)
		document.Title, document.Version, document.Fields = group.Title, group.Version, group.Fields
		return document, err
	}
}

func (a *API) defineFieldGroup(ctx context.Context, location, key string, expected int64, input fieldGroupInput) (fieldGroupDocument, error) {
	document := fieldGroupDocument{Location: location, Key: key}
	switch location {
	case "options":
		page, err := a.store.DefineOptionPage(ctx, a.siteID, expected, storage.OptionPageDefinition{
			OptionPageSummary: storage.OptionPageSummary{Key: key, Title: input.Title}, Fields: input.Fields})
		document.Title, document.Version, document.Fields = page.Title, page.Version, page.Fields
		return document, err
	case "users":
		group, err := a.store.DefineUserFieldGroup(ctx, a.siteID, expected, storage.UserFieldGroupDefinition{
			UserFieldGroupSummary: storage.UserFieldGroupSummary{Key: key, Title: input.Title}, Fields: input.Fields})
		document.Title, document.Version, document.Fields = group.Title, group.Version, group.Fields
		return document, err
	default:
		group, err := a.store.DefineTaxonomyFieldGroup(ctx, a.siteID, location, expected, storage.TaxonomyFieldGroupDefinition{
			TaxonomyFieldGroupSummary: storage.TaxonomyFieldGroupSummary{Kind: location, Key: key, Title: input.Title}, Fields: input.Fields})
		document.Title, document.Version, document.Fields = group.Title, group.Version, group.Fields
		return document, err
	}
}

// fieldGroup reads (GET) or creates and revises (PUT, If-Match "0" to create) one field group.
func (a *API) fieldGroup(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canManageFieldGroups(w, p) {
		return
	}
	location, key := r.PathValue("location"), r.PathValue("key")
	if !fieldGroupLocation(location) || !storage.ValidOptionPageKey(key) {
		problem(w, http.StatusNotFound, "not-found", "The field group was not found.")
		return
	}
	ctx := r.Context()
	var document fieldGroupDocument
	var err error
	if r.Method == http.MethodPut {
		expected, ok := requiredVersion(w, r, 0, "field group")
		if !ok {
			return
		}
		var input fieldGroupInput
		if !decode(w, r, &input, storage.MaxJSONBytes) {
			return
		}
		document, err = a.defineFieldGroup(ctx, location, key, expected, input)
		if errors.Is(err, storage.ErrConflict) {
			current, readErr := a.readFieldGroup(ctx, location, key)
			switch {
			case readErr == nil && current.Version != expected:
				w.Header().Set("ETag", versionTag(current.Version))
				problem(w, http.StatusPreconditionFailed, "stale", "This field group has changed. Reload it before saving again.")
			case errors.Is(readErr, storage.ErrNotFound) && expected != 0:
				w.Header().Set("ETag", versionTag(0))
				problem(w, http.StatusPreconditionFailed, "stale", "This field group has changed. Reload it before saving again.")
			default:
				problem(w, http.StatusConflict, "incompatible-values",
					"Saved values no longer fit this definition. Keep existing fields and choices, or clear those values first.")
			}
			return
		}
	} else {
		document, err = a.readFieldGroup(ctx, location, key)
	}
	if err != nil {
		failure(w, err)
		return
	}
	if document.Fields == nil {
		document.Fields = []storage.FieldDefinition{}
	}
	w.Header().Set("ETag", versionTag(document.Version))
	writeJSON(w, http.StatusOK, document)
}
