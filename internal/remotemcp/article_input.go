package remotemcp

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"

	"github.com/google/uuid"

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
	SharedEditionID    json.RawMessage `json:"shared_edition_id"`
	DroppedTermIDs     json.RawMessage `json:"dropped_term_ids"`
}

type saveArticleInput struct {
	ContentID uuid.UUID     `json:"content_id"`
	IfMatch   string        `json:"if_match"`
	Draft     *articleInput `json:"draft"`
}

func articleInputSchema() map[string]any {
	fields, _ := draftCreationInputFields()
	for _, key := range []string{"content_id", "type_id", "locale", "version", "draft_revision", "generation", "trashed",
		"published_revision", "visibility", "path", "translation_group_id", "publication_event_id", "wordpress_attribution",
		"schema_version", "shared_edition_id", "dropped_term_ids"} {
		fields[key] = map[string]any{"readOnly": true}
	}
	fields["body"] = map[string]any{"description": "Keep the complete native block document or array. Preserve unedited blocks and their IDs."}
	fields["values"].(map[string]any)["description"] = "Keep every custom field value, its ID and parent relationship."
	fields["featured_image_version_id"].(map[string]any)["description"] = "Image version UUID. Omit to keep, pass null to clear."
	fields["layout_key"].(map[string]any)["description"] = "Omit to preserve the layout. An empty string chooses the default."
	schema := objectSchema(fields)
	schema["description"] = "Copy the article object from get_article and change the desired fields. Only title, slug, body, values, term_ids, layout_key, featured_image_version_id and module_overrides are editable."
	return schema
}

func parseSaveArticle(raw []byte) (saveArticleInput, error) {
	var in saveArticleInput
	if len(raw) > storage.MaxFieldsDocumentBytes+storage.MaxJSONBytes+(1<<20) {
		return in, errors.New("The draft exceeds the article size limit.")
	}
	if err := jsonv2.Unmarshal(raw, &in, jsonv2.RejectUnknownMembers(true)); err != nil {
		if detail, ok := errors.AsType[*jsonv2.SemanticError](err); ok && detail.JSONPointer != "" {
			return in, fmt.Errorf("Invalid field %q. Check its name and type against save_article.", string(detail.JSONPointer))
		}
		return in, errors.New("Provide a valid save_article JSON object.")
	}
	switch {
	case in.ContentID == uuid.Nil:
		return in, errors.New("Use article.content_id from get_article as content_id.")
	case in.Draft == nil:
		return in, errors.New("Pass the article object returned by get_article as draft.")
	case in.Draft.ContentID != uuid.Nil && in.Draft.ContentID != in.ContentID:
		return in, errors.New("draft.content_id must match content_id.")
	case in.IfMatch == "":
		return in, errors.New("Copy the exact etag from get_article into if_match, including its quotes.")
	}
	return in, nil
}
