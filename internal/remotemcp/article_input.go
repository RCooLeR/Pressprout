package remotemcp

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/editorialservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// articleInput accepts the article emitted by EncodeAndFence. Only Draft is
// passed to Save, so echoing status can never change publication or identity.
type articleInput struct {
	editorialservice.Draft
	storage.ContentStatus
	TranslationGroupID json.RawMessage `json:"translation_group_id"`
	PublicationEventID json.RawMessage `json:"publication_event_id"`
	Attribution        json.RawMessage `json:"wordpress_attribution"`
	SchemaVersion      json.RawMessage `json:"schema_version"`
	SharedEditionID      json.RawMessage `json:"shared_edition_id"`
	DroppedTermIDs       json.RawMessage `json:"dropped_term_ids"`
	DroppedFieldIDs      json.RawMessage `json:"dropped_field_ids"`
	UnpreparedPictures   json.RawMessage `json:"unprepared_pictures"`
	HiddenRichTextFields json.RawMessage `json:"hidden_rich_text_fields"`
}

// Changes uses pointers for fields where an explicit empty value clears the
// previous value. Save already preserves omitted layout, cover and overrides.
type articleChanges struct {
	Title           *string                          `json:"title"`
	Slug            *string                          `json:"slug"`
	Body            json.RawMessage                  `json:"body"`
	Values          *[]storage.FieldValue            `json:"values"`
	SetValues       []editorialservice.SetFieldValue `json:"set_values"`
	AddValues       []editorialservice.AddFieldValue `json:"add_values"`
	RemoveValues    []uuid.UUID                      `json:"remove_values"`
	TermIDs         *[]uuid.UUID                     `json:"term_ids"`
	LayoutKey       *string                          `json:"layout_key"`
	FeaturedImage   content.FeaturedImageInput       `json:"featured_image_version_id"`
	ModuleOverrides map[string]*int64                `json:"module_overrides"`
}

func (c *articleChanges) valuePatch() editorialservice.ValuePatch {
	if c == nil {
		return editorialservice.ValuePatch{}
	}
	return editorialservice.ValuePatch{
		SetValues:    c.SetValues,
		AddValues:    c.AddValues,
		RemoveValues: c.RemoveValues,
	}
}

type articleEdit struct {
	IfMatch   string          `json:"if_match"`
	Draft     *articleInput   `json:"draft"`
	Changes   *articleChanges `json:"changes"`
	allocated []editorialservice.ValueChangeEntry
}

type saveArticleInput struct {
	ContentID uuid.UUID `json:"content_id"`
	articleEdit
}

func (in articleEdit) validate(id uuid.UUID) *toolProblem {
	switch {
	case in.IfMatch == "":
		return inputProblem("/if_match", "Copy the exact etag from the read result into if_match, including its quotes.")
	case (in.Draft == nil) == (in.Changes == nil):
		return inputProblem("", "Supply either changes with the fields to edit or draft with the complete article.")
	case in.Draft != nil && in.Draft.ContentID != uuid.Nil && in.Draft.ContentID != id:
		return inputProblem("/draft/content_id", "draft.content_id must match content_id for the selected article.")
	}
	if c := in.Changes; c != nil {
		patch := c.valuePatch()
		if c.Values != nil && patch.Present() {
			return inputProblem("/changes/values", "Cannot combine values with set_values, add_values, or remove_values. Use either full replacement (values) or partial value edits.")
		}
		hasValueOps := len(c.SetValues) > 0 || len(c.AddValues) > 0 || len(c.RemoveValues) > 0
		if c.Title == nil && c.Slug == nil && c.Body == nil && c.Values == nil && !hasValueOps && c.TermIDs == nil && c.LayoutKey == nil && c.FeaturedImage.VersionID == nil && len(c.ModuleOverrides) == 0 {
			return inputProblem("/changes", "Include at least one editable field in changes.")
		}
	}
	return nil
}

func (in articleEdit) apply(snap storage.Snapshot) editorialservice.Draft {
	draft, _, _ := in.applyWithFields(snap, nil)
	return draft
}

func (in articleEdit) applyWithFields(snap storage.Snapshot, defs []storage.FieldDefinition) (editorialservice.Draft, *editorialservice.ValuePatchResult, *editorialservice.ValuePatchError) {
	if in.Draft != nil {
		return in.Draft.Draft, nil, nil
	}
	c := in.Changes
	fields := editorialservice.DraftFields{Title: snap.Title, Slug: snap.Slug, Body: snap.Body, Values: snap.Values, TermIDs: snap.TermIDs, FeaturedImage: c.FeaturedImage, ModuleOverrides: c.ModuleOverrides}
	if c.Title != nil {
		fields.Title = *c.Title
	}
	if c.Slug != nil {
		fields.Slug = *c.Slug
	}
	if c.Body != nil {
		fields.Body = c.Body
	}
	var patchResult *editorialservice.ValuePatchResult
	if patch := c.valuePatch(); patch.Present() {
		res, err := editorialservice.ApplyValuePatch(defs, snap.Values, patch, "/changes")
		if err != nil {
			if pe, ok := err.(*editorialservice.ValuePatchError); ok {
				return editorialservice.Draft{}, nil, pe
			}
			return editorialservice.Draft{}, nil, &editorialservice.ValuePatchError{Pointer: "/changes", Reason: err.Error()}
		}
		fields.Values = res.Values
		patchResult = &res
	} else if c.Values != nil {
		fields.Values = *c.Values
		if len(in.allocated) > 0 {
			summary := editorialservice.ValuePatchSummary{AddedValues: in.allocated}
			patchResult = &editorialservice.ValuePatchResult{Values: fields.Values, Summary: summary}
		}
	}
	if c.TermIDs != nil {
		fields.TermIDs = *c.TermIDs
	}
	return editorialservice.Draft{DraftFields: fields, LayoutKey: c.LayoutKey}, patchResult, nil
}

func scalarPatchProperties() map[string]any {
	return map[string]any{
		"clear":           map[string]any{"type": "boolean", "description": "Set true to clear an optional scalar field."},
		"text_value":      map[string]any{"type": []string{"string", "null"}},
		"integer_value":   map[string]any{"type": []string{"integer", "null"}},
		"decimal_value":   map[string]any{"type": []string{"string", "null"}, "description": "Base-10 decimal string, e.g. \"12.50\"."},
		"boolean_value":   map[string]any{"type": []string{"boolean", "null"}},
		"date_value":      map[string]any{"type": []string{"string", "null"}, "description": "Calendar date YYYY-MM-DD."},
		"instant_value":   map[string]any{"type": []string{"string", "null"}, "format": "date-time"},
		"reference_value": map[string]any{"type": []string{"string", "null"}, "format": "uuid"},
		"json_value":      map[string]any{"description": "JSON payload (or null to clear an optional field)."},
		"currency":        map[string]any{"type": []string{"string", "null"}, "description": "3-letter uppercase ISO currency code for price fields."},
	}
}

func setValueItemSchema() map[string]any {
	props := scalarPatchProperties()
	props["value_id"] = map[string]any{"type": "string", "description": "ID of a value from get_article, short or complete."}
	return objectSchema(props, "value_id")
}

func addValueItemSchema() map[string]any {
	props := scalarPatchProperties()
	props["field_id"] = map[string]any{"type": "string", "description": "Field ID from typeSchema, short or complete. For a flexible block list (one_layout), you may pass either the list field_id or a layout child field_id directly."}
	props["parent_value_id"] = map[string]any{"type": []string{"string", "null"}, "description": "Enclosing container value_id, or omit for top-level fields."}
	props["after"] = map[string]any{"type": "string", "description": "Insert immediately after this sibling value_id (or block id)."}
	props["before"] = map[string]any{"type": "string", "description": "Insert immediately before this sibling value_id (or block id)."}
	props["position"] = map[string]any{"type": "string", "enum": []string{"start", "end"}, "description": "Insert at the start or end of the sibling list (default end)."}
	props["children"] = map[string]any{"type": "array", "items": map[string]any{"type": "object"}, "description": "Nested child values for a container (same shape as add_values entries without parent_value_id/after/before/position)."}
	return objectSchema(props, "field_id")
}

func articleSaveSchema(shared bool) map[string]any {
	changes, _ := draftCreationInputFields()
	delete(changes, "type_id")
	delete(changes, "locale")
	delete(changes, "garden_id")
	changes["body"] = map[string]any{"description": "Replace the entire native block document. Omit to keep the current body."}
	changes["values"] = map[string]any{"type": "array", "items": map[string]any{"type": "object"}, "description": "Replace all custom field values. Omit value_id (and row_id/ordinal) on newly added entries to allocate them automatically; preserve existing value_ids to retain them. Send [] to clear all values. Do not combine with set_values, add_values or remove_values."}
	changes["set_values"] = map[string]any{"type": "array", "items": setValueItemSchema(), "description": "Update specific existing custom field values in place by value_id without resending untouched values. Pass null for the matching typed key or clear:true to clear an optional field. Cannot be combined with values."}
	changes["add_values"] = map[string]any{"type": "array", "items": addValueItemSchema(), "description": "Insert new custom field values or nested blocks. The server derives kind, state and layout and allocates value_id, row_id and ordinal. Cannot be combined with values."}
	changes["remove_values"] = map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Remove custom field values or blocks (and all descendants) by value_id. Cannot be combined with values."}
	changes["term_ids"] = map[string]any{"type": "array", "items": map[string]any{"type": "string", "format": "uuid"}, "description": "Replace all terms. Send [] to clear them."}
	changes["featured_image_version_id"].(map[string]any)["description"] = "Set the cover by version UUID or clear it with null."
	patch := objectSchema(changes)
	patch["minProperties"] = 1
	patch["description"] = "Send only the fields you want to change. Omitted fields are preserved. For custom fields, prefer set_values, add_values and remove_values over replacing values. Use either changes or draft."
	props := map[string]any{
		"if_match": map[string]any{"type": "string", "description": "Copy the exact etag from the read result, including its quotes."},
		"draft":    articleInputSchema(), "changes": patch,
	}
	if shared {
		return objectSchema(props, "if_match")
	}
	props["content_id"] = map[string]any{"type": "string", "format": "uuid"}
	return objectSchema(props, "content_id", "if_match")
}

func articleInputSchema() map[string]any {
	fields, _ := draftCreationInputFields()
	for _, key := range []string{"content_id", "type_id", "garden_id", "locale", "version", "draft_revision", "generation", "trashed",
		"published_revision", "visibility", "path", "public_url", "last_path", "last_path_taken",
		"translation_group_id", "publication_event_id", "wordpress_attribution",
		"schema_version", "shared_edition_id", "dropped_term_ids", "dropped_field_ids", "unprepared_pictures", "hidden_rich_text_fields"} {
		fields[key] = map[string]any{"readOnly": true}
	}
	fields["body"] = map[string]any{"description": "Keep the complete native block document or array. Preserve unedited blocks and their IDs."}
	fields["values"].(map[string]any)["description"] = "Keep every custom field value, its ID and parent relationship. Omit value_id (and row_id/ordinal) on newly added entries to allocate them automatically."
	fields["featured_image_version_id"].(map[string]any)["description"] = "Image version UUID. Omit to keep, pass null to clear."
	fields["layout_key"].(map[string]any)["description"] = "Omit to preserve the layout. An empty string chooses the default."
	schema := objectSchema(fields)
	schema["description"] = "Copy the article object from the read result and change the desired fields. Only title, slug, body, values, term_ids, layout_key, featured_image_version_id and module_overrides are editable."
	return schema
}

// fillSavedFieldValues allocates missing value_id (and container row_id) on
// newly appended flat values in save_article / save_draft, and assigns
// non-colliding ordinals only to entries that omitted ordinal in JSON.
func fillSavedFieldValues(raw []byte, section string, values []storage.FieldValue) ([]editorialservice.ValueChangeEntry, error) {
	if len(values) == 0 {
		return nil, nil
	}
	type ordinalProbe struct {
		Ordinal *int64 `json:"ordinal"`
	}
	var envelope map[string]json.RawMessage
	if jsonv2.Unmarshal(raw, &envelope) != nil {
		return nil, storage.ErrInvalid
	}
	var sectionObj struct {
		Values []ordinalProbe `json:"values"`
	}
	if jsonv2.Unmarshal(envelope[section], &sectionObj) != nil {
		return nil, storage.ErrInvalid
	}
	probes := sectionObj.Values
	if len(probes) != len(values) {
		return nil, storage.ErrInvalid
	}

	anyExplicit := false
	type siblingKey struct {
		parent  uuid.UUID
		ordinal int64
	}
	used := make(map[siblingKey]bool, len(values))
	maxOrd := make(map[uuid.UUID]int64)
	hasOrd := make(map[uuid.UUID]bool)
	for i, p := range probes {
		if p.Ordinal != nil {
			anyExplicit = true
			var parent uuid.UUID
			if values[i].ParentID != nil {
				parent = *values[i].ParentID
			}
			used[siblingKey{parent, *p.Ordinal}] = true
			if !hasOrd[parent] || *p.Ordinal > maxOrd[parent] {
				maxOrd[parent] = *p.Ordinal
				hasOrd[parent] = true
			}
		}
	}

	nextAuto := make(map[uuid.UUID]int64)
	var allocated []editorialservice.ValueChangeEntry
	for i := range values {
		v := &values[i]
		wasNew := v.ID == uuid.Nil
		if wasNew {
			id, err := uuid.NewV7()
			if err != nil {
				return nil, err
			}
			v.ID = id
		}
		if v.State == "container" && (v.RowID == nil || *v.RowID == uuid.Nil) {
			rowID, err := uuid.NewV7()
			if err != nil {
				return nil, err
			}
			v.RowID = &rowID
		}
		if probes[i].Ordinal == nil {
			var parent uuid.UUID
			if v.ParentID != nil {
				parent = *v.ParentID
			}
			if !anyExplicit {
				v.Ordinal = nextAuto[parent]
				nextAuto[parent]++
			} else {
				ord := int64(0)
				if hasOrd[parent] || used[siblingKey{parent, 0}] {
					ord = maxOrd[parent] + 1
				}
				for used[siblingKey{parent, ord}] {
					ord++
				}
				v.Ordinal = ord
				used[siblingKey{parent, ord}] = true
				if !hasOrd[parent] || ord > maxOrd[parent] {
					maxOrd[parent] = ord
					hasOrd[parent] = true
				}
			}
		}
		if wasNew {
			ord := v.Ordinal
			var parentCopy *uuid.UUID
			if v.ParentID != nil {
				p := *v.ParentID
				parentCopy = &p
			}
			var rowCopy *uuid.UUID
			if v.RowID != nil {
				r := *v.RowID
				rowCopy = &r
			}
			allocated = append(allocated, editorialservice.ValueChangeEntry{
				ValueID:  v.ID,
				FieldID:  v.FieldID,
				ParentID: parentCopy,
				RowID:    rowCopy,
				Ordinal:  &ord,
				Layout:   v.Layout,
			})
		}
	}
	return allocated, nil
}

func (in *articleEdit) prepareValues(raw []byte) *toolProblem {
	if in.Changes != nil && in.Changes.Values != nil {
		allocated, err := fillSavedFieldValues(raw, "changes", *in.Changes.Values)
		if err != nil {
			return inputProblem("/changes/values", "Invalid custom field values.")
		}
		in.allocated = allocated
	} else if in.Draft != nil && len(in.Draft.Values) > 0 {
		allocated, err := fillSavedFieldValues(raw, "draft", in.Draft.Values)
		if err != nil {
			return inputProblem("/draft/values", "Invalid custom field values.")
		}
		in.allocated = allocated
	}
	return nil
}

func parseSaveArticle(raw []byte) (saveArticleInput, *toolProblem) {
	return parseSaveArticleWithLimit(raw, storage.MaxFieldsDocumentBytes+storage.MaxJSONBytes+(1<<20))
}

func parseSaveArticleWithLimit(raw []byte, maxBytes int) (saveArticleInput, *toolProblem) {
	var in saveArticleInput
	if maxBytes < storage.MaxFieldsDocumentBytes+storage.MaxJSONBytes+(1<<20) {
		maxBytes = storage.MaxFieldsDocumentBytes + storage.MaxJSONBytes + (1 << 20)
	}
	if len(raw) > maxBytes {
		return in, inputProblem("", "The draft exceeds the article size limit.")
	}
	if err := jsonv2.Unmarshal(raw, &in, jsonv2.RejectUnknownMembers(true)); err != nil {
		return in, articleDecodeProblem(err)
	}
	if in.ContentID == uuid.Nil {
		return in, inputProblem("/content_id", "Use article.content_id from get_article as content_id.")
	}
	if problem := in.validate(in.ContentID); problem != nil {
		return in, problem
	}
	if problem := in.articleEdit.prepareValues(raw); problem != nil {
		return in, problem
	}
	return in, nil
}

