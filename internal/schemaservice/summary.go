package schemaservice

import (
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TypeSchemaSummary is a compact projection of storage.TypeSchemaStatus aimed
// at callers that need field IDs, hierarchy, kinds, choices, and validation
// rules without Desk presentation decorations or full condition ASTs.
type TypeSchemaSummary struct {
	Version    int64                  `json:"version"`
	Definition TypeDefinitionSummary  `json:"definition"`
	Update     *TypeSchemaUpdateBrief `json:"update,omitempty"`
}

// TypeDefinitionSummary carries the type's identity and compact field list.
type TypeDefinitionSummary struct {
	SiteID    uuid.UUID      `json:"site_id"`
	TypeID    uuid.UUID      `json:"type_id"`
	Namespace string         `json:"namespace"`
	Key       string         `json:"key"`
	Label     string         `json:"label"`
	Fields    []FieldSummary `json:"fields"`
	Groups    []GroupSummary `json:"groups,omitempty"`
}

// GroupSummary identifies a content-type field group without Desk layout details.
type GroupSummary struct {
	Key   string `json:"key"`
	Title string `json:"title"`
}

// FieldSummary keeps every schema attribute required to construct valid draft
// values while omitting Desk-only labels, placeholders, tabs, and defaults.
type FieldSummary struct {
	ID                uuid.UUID `json:"id"`
	ParentID          uuid.UUID `json:"parent_id,omitempty"`
	Key               string    `json:"key"`
	Label             string    `json:"label,omitempty"`
	Kind              string    `json:"kind"`
	Layout            string    `json:"layout,omitempty"`
	OneLayout         bool      `json:"one_layout,omitempty"`
	Required          bool      `json:"required,omitempty"`
	RequiredToPublish bool      `json:"required_to_publish,omitempty"`
	Public            bool      `json:"public,omitempty"`
	Visibility        string    `json:"visibility,omitempty"`
	TextEditor        string    `json:"text_editor,omitempty"`
	ReferenceEditor       string    `json:"reference_editor,omitempty"`
	ReferenceList         bool      `json:"reference_list,omitempty"`
	FallbackDefaultLocale bool      `json:"fallback_default_locale,omitempty"`
	TargetTypes           []string  `json:"target_types,omitempty"`
	MinValue              string    `json:"min_value,omitempty"`
	MaxValue              string    `json:"max_value,omitempty"`
	MaxLength         int       `json:"max_length,omitempty"`
	MinRows           int       `json:"min_rows,omitempty"`
	MaxRows           int       `json:"max_rows,omitempty"`
	LayoutMinRows     int       `json:"layout_min_rows,omitempty"`
	LayoutMaxRows     int       `json:"layout_max_rows,omitempty"`
	ChoiceList        bool      `json:"choice_list,omitempty"`
	Choices           []string  `json:"choices,omitempty"`
	Format            string    `json:"format,omitempty"`
	Control           string    `json:"control,omitempty"`
	RangeMin          string    `json:"range_min,omitempty"`
	RangeMax          string    `json:"range_max,omitempty"`
	Hidden            bool      `json:"hidden,omitempty"`
	HasConditions     bool      `json:"has_conditions,omitempty"`
	TranslationPolicy string    `json:"translation_policy,omitempty"`
	Group             string    `json:"group,omitempty"`
}

// TypeSchemaUpdateBrief summarizes an active schema rollout without duplicating
// the target field list.
type TypeSchemaUpdateBrief struct {
	BaseVersion   int64  `json:"base_version"`
	TargetVersion int64  `json:"target_version"`
	Phase         string `json:"phase"`
}

// Summarize projects a full TypeSchemaStatus into a compact TypeSchemaSummary.
func Summarize(status storage.TypeSchemaStatus) TypeSchemaSummary {
	fields := make([]FieldSummary, 0, len(status.Definition.Fields))
	for _, f := range status.Definition.Fields {
		if f.Retired {
			continue
		}
		item := FieldSummary{
			ID:                f.ID,
			ParentID:          f.ParentID,
			Key:               f.Key,
			Label:             f.Label,
			Kind:              f.Kind,
			Layout:            f.Layout,
			OneLayout:         f.OneLayout,
			Required:          f.Required,
			RequiredToPublish: f.RequiredToPublish,
			Public:            f.VisibleInTheme(),
			Visibility:        f.Visibility,
			TextEditor:        f.TextEditor,
			ReferenceEditor:       f.ReferenceEditor,
			ReferenceList:         f.ReferenceList,
			FallbackDefaultLocale: f.FallbackDefaultLocale,
			MinValue:              f.MinValue,
			MaxValue:              f.MaxValue,
			MaxLength:         f.MaxLength,
			MinRows:           f.MinRows,
			MaxRows:           f.MaxRows,
			LayoutMinRows:     f.LayoutMinRows,
			LayoutMaxRows:     f.LayoutMaxRows,
			ChoiceList:        f.ChoiceList,
			Format:            f.Presentation.Format,
			Hidden:            f.Presentation.Hidden,
			HasConditions:     f.Conditions != "",
			TranslationPolicy: f.TranslationPolicy,
			Group:             f.Group,
		}
		if f.Presentation.Control == "message" || f.Presentation.Control == "range" {
			item.Control = f.Presentation.Control
		}
		if f.Presentation.Control == "range" {
			item.RangeMin = f.Presentation.RangeMin
			item.RangeMax = f.Presentation.RangeMax
		}
		if f.TargetTypes != "" {
			if keys, err := f.TargetTypes.Keys(); err == nil && len(keys) > 0 {
				item.TargetTypes = keys
			}
		}
		if f.Choices != "" {
			if options, err := f.Choices.Options(); err == nil && len(options) > 0 {
				choices := make([]string, 0, len(options))
				for _, opt := range options {
					choices = append(choices, opt.Value)
				}
				item.Choices = choices
			}
		}
		fields = append(fields, item)
	}
	var groups []GroupSummary
	if len(status.Definition.Groups) > 0 {
		groups = make([]GroupSummary, 0, len(status.Definition.Groups))
		for _, g := range status.Definition.Groups {
			groups = append(groups, GroupSummary{Key: g.Key, Title: g.Title})
		}
	}
	out := TypeSchemaSummary{
		Version: status.Version,
		Definition: TypeDefinitionSummary{
			SiteID:    status.Definition.SiteID,
			TypeID:    status.Definition.TypeID,
			Namespace: status.Definition.Namespace,
			Key:       status.Definition.Key,
			Label:     status.Definition.Label,
			Fields:    fields,
			Groups:    groups,
		},
	}
	if status.Update != nil {
		out.Update = &TypeSchemaUpdateBrief{
			BaseVersion:   status.Update.BaseVersion,
			TargetVersion: status.Update.TargetVersion,
			Phase:         status.Update.Phase,
		}
	}
	return out
}
