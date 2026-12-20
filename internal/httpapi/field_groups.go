package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/schemaservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// A field group outside a content type lives in one location: an options page, the terms of
// one taxonomy, or user profiles. The desk's field group builder and remote site tooling read
// and define them here with the same field definitions and versioning contract as the
// operator CLI (options define, taxonomy fields define, user fields define).
type fieldGroupDocument = schemaservice.FieldGroup

type fieldGroupInput struct {
	Title  string                    `json:"title"`
	Fields []storage.FieldDefinition `json:"fields"`
}

func fieldGroupLocation(location string) bool { return schemaservice.ValidFieldGroupLocation(location) }
func (a *API) readFieldGroup(ctx context.Context, location, key string) (fieldGroupDocument, error) {
	return schemaservice.ReadFieldGroupDefinition(ctx, a.store, a.siteID, location, key)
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
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		a.nativeSchemaConfiguration(w, r, p, "getFieldGroup")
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
		if !decode(w, r, &input, storage.MaxFieldGroupTransferBytes) {
			return
		}
		// The operator CLI (options define and its taxonomy and user siblings) refuses a
		// definition without a fields array; the desk sends an empty one to create a group.
		if input.Fields == nil {
			problem(w, http.StatusBadRequest, "json", "Supply a title and a fields array.")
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
