package editorialservice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// HiddenRichField identifies one public rich text value whose non-empty HTML
// is suppressed by PublicFieldHTML on public pages and in the public API.
type HiddenRichField struct {
	ValueID  uuid.UUID `json:"value_id"`
	FieldID  uuid.UUID `json:"field_id"`
	FieldKey string    `json:"field_key"`
	Label    string    `json:"label,omitempty"`
}

// HiddenRichTextFields reports every public rich text field value (public in
// both the retained revision schema and the active schema) that contains
// non-empty text but renders empty through rendering.PublicFieldHTML.
func HiddenRichTextFields(retained, active []storage.FieldDefinition, values []storage.FieldValue) []HiddenRichField {
	if len(values) == 0 || len(retained) == 0 || len(active) == 0 {
		return nil
	}
	visible := storage.VisibleThemeFields(retained, active)
	if len(visible) == 0 {
		return nil
	}
	var hidden []HiddenRichField
	for _, v := range values {
		if v.State != "scalar" || v.Text == nil {
			continue
		}
		def, ok := visible[v.FieldID]
		if !ok || def.Kind != "text" || def.TextEditor != "html_source" {
			continue
		}
		if strings.Trim(*v.Text, " \t\f\n\r") == "" {
			continue
		}
		rendered := rendering.PublicFieldHTML(&content.ThemeField{
			Kind:     "text",
			State:    "scalar",
			Value:    *v.Text,
			RichText: true,
		})
		if rendered == "" {
			hidden = append(hidden, HiddenRichField{
				ValueID:  v.ID,
				FieldID:  def.ID,
				FieldKey: def.Key,
				Label:    def.Label,
			})
		}
	}
	return hidden
}

// Article and Draft preserve the native editorial API representation.
type Article struct {
	storage.ContentStatus
	// TranslationGroupID places any article, not only a Page, in the page tree.
	TranslationGroupID     uuid.UUID                    `json:"translation_group_id,omitzero"`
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
	// DroppedFieldIDs answers a save with the deleted fields whose values it left out.
	DroppedFieldIDs []uuid.UUID `json:"dropped_field_ids,omitempty"`
	HiddenRichTextFields   []HiddenRichField            `json:"hidden_rich_text_fields,omitempty"`
	// UnpreparedPictures answers a publication with the pictures that its visitors do not see.
	UnpreparedPictures []storage.UnpreparedPicture `json:"unprepared_pictures,omitempty"`
	CanEdit            *bool                       `json:"can_edit,omitempty"`
	CanPublish         *bool                       `json:"can_publish,omitempty"`
	CanEditSEO         *bool                       `json:"can_edit_seo,omitempty"`
}
type DraftFields struct {
	Title           string                     `json:"title"`
	Slug            string                     `json:"slug"`
	Body            json.RawMessage            `json:"body"`
	Values          []storage.FieldValue       `json:"values"`
	TermIDs         []uuid.UUID                `json:"term_ids,omitempty"`
	FeaturedImage   content.FeaturedImageInput `json:"featured_image_version_id"`
	ModuleOverrides map[string]*int64          `json:"module_overrides"`
}
type Draft struct {
	DraftFields
	LayoutKey *string `json:"layout_key"`
}

func View(status storage.ContentStatus, snap storage.Snapshot) Article {
	result := Article{ContentStatus: status, TranslationGroupID: snap.TranslationGroupID, Title: snap.Title, Slug: snap.Slug, Body: snap.Body,
		Values: snap.Values, SchemaVersion: snap.SchemaVersion, TermIDs: snap.TermIDs, LayoutKey: snap.LayoutKey,
		FeaturedImageVersionID: snap.FeaturedImageVersionID, WordPressAttribution: snap.Attribution, ModuleOverrides: snap.ModuleOverrides, DroppedTermIDs: snap.DroppedTermIDs, DroppedFieldIDs: snap.DroppedFieldIDs}
	if snap.SharedEditionID != uuid.Nil {
		result.SharedEditionID = &snap.SharedEditionID
	}
	return result
}

var ErrInvalidLayout = errors.New("invalid article layout")

type Service struct {
	Store        *storage.Store
	Layouts      func(context.Context) ([]rendering.Layout, error)
	SiteID       uuid.UUID
	HostID       uuid.UUID
	PublicOrigin *url.URL
}

// ResolvePublicURL computes the canonical visitor URL for a published article
// using its garden's AddressPolicy (garden prefix, language code, and site-wide
// trailing-slash switch). Unpublished articles, missing origins, or articles in
// a separate-host garden served by another host process return "".
func ResolvePublicURL(ctx context.Context, store *storage.Store, siteID, defaultHostID uuid.UUID, origin *url.URL, status storage.ContentStatus) string {
	if store == nil || origin == nil || siteID == uuid.Nil || status.Path == nil || *status.Path == "" {
		return ""
	}
	gardenID := status.GardenID
	if gardenID == uuid.Nil {
		gardenID = defaultHostID
	}
	if gardenID == uuid.Nil {
		return ""
	}
	if defaultHostID != uuid.Nil && gardenID != defaultHostID {
		if g, err := store.Garden(ctx, siteID, gardenID); err == nil && g.State == storage.GardenStateSeparate {
			return ""
		}
	}
	policy, err := store.AddressPolicy(ctx, siteID, gardenID)
	if err != nil {
		return ""
	}
	u, ok := policy.PublicURL(*origin, *status.Path)
	if !ok {
		return ""
	}
	return u.String()
}

// PublicURL resolves the canonical public URL for status under s's site and public origin.
func (s Service) PublicURL(ctx context.Context, status storage.ContentStatus) string {
	return ResolvePublicURL(ctx, s.Store, s.SiteID, s.HostID, s.PublicOrigin, status)
}

func (s Service) Read(ctx context.Context, a storage.EditorialAuthority, id uuid.UUID) (storage.EditorialDraftResult, error) {
	return s.Store.ReadEditorialDraft(ctx, a, id)
}

// Save checks layout against the prepared, already scoped snapshot. The native
// transaction still rechecks authority and the expected content version.
func (s Service) Save(ctx context.Context, a storage.EditorialAuthority, current storage.EditorialDraftResult, in Draft) (storage.EditorialDraftResult, error) {
	if in.LayoutKey != nil && *in.LayoutKey != "" {
		valid := false
		var err error
		if content.ValidLayoutKey(*in.LayoutKey) {
			var layouts []rendering.Layout
			if s.Layouts != nil {
				layouts, err = s.Layouts(ctx)
			}
			for _, layout := range layouts {
				if layout.Key == *in.LayoutKey {
					valid = true
					break
				}
			}
			valid = valid || *in.LayoutKey == current.Snapshot.LayoutKey
		}
		if err != nil || !valid {
			if fenceErr := s.Store.FenceEditorialDraftRelease(ctx, current.Release); fenceErr != nil {
				return storage.EditorialDraftResult{}, fenceErr
			}
			if err != nil {
				return storage.EditorialDraftResult{}, err
			}
			return storage.EditorialDraftResult{}, ErrInvalidLayout
		}
	}
	return s.Store.SaveEditorialDraft(ctx, a, storage.EditorialDraftChange{ContentID: current.Status.ContentID, ExpectedVersion: current.Status.Version,
		Title: in.Title, Slug: in.Slug, Body: in.Body, Values: in.Values, TermIDs: in.TermIDs, LayoutKey: in.LayoutKey,
		FeaturedImageVersionID: in.FeaturedImage.VersionID, ModuleOverrides: in.ModuleOverrides})
}

// PatchReceipt is the compact response returned for partial custom-field saves.
type PatchReceipt struct {
	ContentID     uuid.UUID          `json:"content_id"`
	TypeID        uuid.UUID          `json:"type_id"`
	Locale        string             `json:"locale"`
	Version       int64              `json:"version"`
	DraftRevision int64              `json:"draft_revision"`
	ETag          string             `json:"etag"`
	PublicURL     string             `json:"public_url,omitempty"`
	UpdatedValues []ValueChangeEntry `json:"updated_values,omitempty"`
	AddedValues   []ValueChangeEntry `json:"added_values,omitempty"`
	RemovedCount  *int               `json:"removed_count,omitempty"`
}

// EncodeAndFence prepares the native JSON representation before the final
// authority check, so a revoked or changed credential releases no private data.
func (s Service) EncodeAndFence(ctx context.Context, result storage.EditorialDraftResult) ([]byte, error) {
	return s.EncodeAndFenceWithAccess(ctx, result, nil)
}

// EncodeAndFenceWithAccess populates per-article capability flags when access
// is available, then encodes and fences the draft response.
func (s Service) EncodeAndFenceWithAccess(ctx context.Context, result storage.EditorialDraftResult, acc *storage.Access) ([]byte, error) {
	article := View(result.Status, result.Snapshot)
	article.PublicURL = s.PublicURL(ctx, result.Status)
	article.HiddenRichTextFields = HiddenRichTextFields(result.RetainedFields, result.ActiveFields, result.Snapshot.Values)
	canEdit := result.CanEdit
	article.CanEdit = &canEdit
	if acc != nil {
		target := result.Status.Target()
		canPublish := acc.Item(storage.CapPublish, target)
		canEditSEO := result.CanEdit && acc.Item(storage.CapSEO, target)
		article.CanPublish = &canPublish
		article.CanEditSEO = &canEditSEO
	}
	return s.EncodePayloadAndFence(ctx, result.Release, article)
}

// maxEditorialResponseBytes bounds encoded editorial JSON responses up to the
// hard configurable article body ceiling (16 MiB) with JSON expansion headroom.
const maxEditorialResponseBytes = storage.MaxFieldsDocumentBytes + 6*(16<<20) + (1 << 20)

// EncodePayloadAndFence marshals an arbitrary draft view before checking the
// release fence, preserving the same revocation and schema-version guarantees.
func (s Service) EncodePayloadAndFence(ctx context.Context, release storage.EditorialRelease, payload any) ([]byte, error) {
	var body bytes.Buffer
	if err := json.NewEncoder(&body).Encode(payload); err != nil {
		return nil, err
	}
	if body.Len() > maxEditorialResponseBytes {
		return nil, storage.ErrInvalid
	}
	if err := s.Store.FenceEditorialDraftRelease(ctx, release); err != nil {
		return nil, err
	}
	return body.Bytes(), nil
}
