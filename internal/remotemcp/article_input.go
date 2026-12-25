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
	HiddenRichTextFields json.RawMessage `json:"hidden_rich_text_fields"`
}

// Changes uses pointers for fields where an explicit empty value clears the
// previous value. Save already preserves omitted layout, cover and overrides.
type articleChanges struct {
	Title           *string                    `json:"title"`
	Slug            *string                    `json:"slug"`
	Body            json.RawMessage            `json:"body"`
	Values          *[]storage.FieldValue      `json:"values"`
	TermIDs         *[]uuid.UUID               `json:"term_ids"`
	LayoutKey       *string                    `json:"layout_key"`
	FeaturedImage   content.FeaturedImageInput `json:"featured_image_version_id"`
	ModuleOverrides map[string]*int64          `json:"module_overrides"`
}

type articleEdit struct {
	IfMatch string          `json:"if_match"`
	Draft   *articleInput   `json:"draft"`
	Changes *articleChanges `json:"changes"`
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
	if c := in.Changes; c != nil && c.Title == nil && c.Slug == nil && c.Body == nil && c.Values == nil && c.TermIDs == nil && c.LayoutKey == nil && c.FeaturedImage.VersionID == nil && len(c.ModuleOverrides) == 0 {
		return inputProblem("/changes", "Include at least one editable field in changes.")
	}
	return nil
}

func (in articleEdit) apply(snap storage.Snapshot) editorialservice.Draft {
	if in.Draft != nil {
		return in.Draft.Draft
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
	if c.Values != nil {
		fields.Values = *c.Values
	}
	if c.TermIDs != nil {
		fields.TermIDs = *c.TermIDs
	}
	return editorialservice.Draft{DraftFields: fields, LayoutKey: c.LayoutKey}
}

func articleSaveSchema(shared bool) map[string]any {
	changes, _ := draftCreationInputFields()
	delete(changes, "type_id")
	delete(changes, "locale")
	changes["body"] = map[string]any{"description": "Replace the entire native block document. Omit to keep the current body."}
	changes["values"] = map[string]any{"type": "array", "items": map[string]any{"type": "object"}, "description": "Replace all custom field values. Send [] to clear them."}
	changes["term_ids"] = map[string]any{"type": "array", "items": map[string]any{"type": "string", "format": "uuid"}, "description": "Replace all terms. Send [] to clear them."}
	changes["featured_image_version_id"].(map[string]any)["description"] = "Set the cover by version UUID or clear it with null."
	patch := objectSchema(changes)
	patch["minProperties"] = 1
	patch["description"] = "Send only the fields you want to change. Omitted fields are preserved. Use either changes or draft."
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
	for _, key := range []string{"content_id", "type_id", "locale", "version", "draft_revision", "generation", "trashed",
		"published_revision", "visibility", "path", "translation_group_id", "publication_event_id", "wordpress_attribution",
		"schema_version", "shared_edition_id", "dropped_term_ids", "hidden_rich_text_fields"} {
		fields[key] = map[string]any{"readOnly": true}
	}
	fields["body"] = map[string]any{"description": "Keep the complete native block document or array. Preserve unedited blocks and their IDs."}
	fields["values"].(map[string]any)["description"] = "Keep every custom field value, its ID and parent relationship."
	fields["featured_image_version_id"].(map[string]any)["description"] = "Image version UUID. Omit to keep, pass null to clear."
	fields["layout_key"].(map[string]any)["description"] = "Omit to preserve the layout. An empty string chooses the default."
	schema := objectSchema(fields)
	schema["description"] = "Copy the article object from the read result and change the desired fields. Only title, slug, body, values, term_ids, layout_key, featured_image_version_id and module_overrides are editable."
	return schema
}

func parseSaveArticle(raw []byte) (saveArticleInput, *toolProblem) {
	var in saveArticleInput
	if len(raw) > storage.MaxFieldsDocumentBytes+storage.MaxJSONBytes+(1<<20) {
		return in, inputProblem("", "The draft exceeds the article size limit.")
	}
	if err := jsonv2.Unmarshal(raw, &in, jsonv2.RejectUnknownMembers(true)); err != nil {
		return in, articleDecodeProblem(err)
	}
	if in.ContentID == uuid.Nil {
		return in, inputProblem("/content_id", "Use article.content_id from get_article as content_id.")
	}
	return in, in.validate(in.ContentID)
}
