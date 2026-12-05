package importer

import (
	"bytes"
	jsonv1 "encoding/json"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"strings"
)

// ACFGroup, ACFField and ACFLayout expose source metadata to offline mapping
// tools. The inventory CLI emits only ACFInventory, never these definitions.
type ACFGroup struct {
	Key         string            `json:"key"`
	Fields      []ACFField        `json:"fields"`
	Path        string            `json:"-"`
	Location    jsonv1.RawMessage `json:"location"`
	Active      jsonv1.RawMessage `json:"active"`
	Permissions jsonv1.RawMessage `json:"acfe_permissions"`
	ACFE        jsonv1.RawMessage `json:"acfe"`
}

type ACFField struct {
	Key                 string            `json:"key"`
	Name                string            `json:"name"`
	Label               string            `json:"label"`
	Type                string            `json:"type"`
	Path                string            `json:"-"`
	Required            bool              `json:"-"`
	Multiple            bool              `json:"-"`
	Choices             jsonv1.RawMessage `json:"choices"`
	AllowNull           jsonv1.RawMessage `json:"allow_null"`
	ChoiceUI            jsonv1.RawMessage `json:"ui"`
	Ajax                jsonv1.RawMessage `json:"ajax"`
	CreateOptions       jsonv1.RawMessage `json:"create_options"`
	SaveOptions         jsonv1.RawMessage `json:"save_options"`
	AllowCustom         jsonv1.RawMessage `json:"allow_custom"`
	ReturnFormat        jsonv1.RawMessage `json:"return_format"`
	EnableOpacity       jsonv1.RawMessage `json:"enable_opacity"`
	ShowColorWheel      jsonv1.RawMessage `json:"show_color_wheel"`
	CustomPaletteSource jsonv1.RawMessage `json:"custom_palette_source"`
	PaletteColors       jsonv1.RawMessage `json:"palette_colors"`
	MediaLibrary        jsonv1.RawMessage `json:"library"`
	MediaTypes          jsonv1.RawMessage `json:"mime_types"`
	MinFileSize         jsonv1.RawMessage `json:"min_size"`
	MaxFileSize         jsonv1.RawMessage `json:"max_size"`
	MinImageWidth       jsonv1.RawMessage `json:"min_width"`
	MaxImageWidth       jsonv1.RawMessage `json:"max_width"`
	MinImageHeight      jsonv1.RawMessage `json:"min_height"`
	MaxImageHeight      jsonv1.RawMessage `json:"max_height"`
	PostType            jsonv1.RawMessage `json:"post_type"`
	PostStatus          jsonv1.RawMessage `json:"post_status"`
	BlogID              jsonv1.RawMessage `json:"blog_id"`
	Bidirectional       jsonv1.RawMessage `json:"bidirectional"`
	BidirectionalTarget jsonv1.RawMessage `json:"bidirectional_target"`
	Taxonomy            jsonv1.RawMessage `json:"taxonomy"`
	DefaultValue        jsonv1.RawMessage `json:"default_value"`
	MinRows             jsonv1.RawMessage `json:"min"`
	MaxRows             jsonv1.RawMessage `json:"max"`
	ConditionalLogic    jsonv1.RawMessage `json:"conditional_logic"`
	Permissions         jsonv1.RawMessage `json:"acfe_permissions"`
	Placement           jsonv1.RawMessage `json:"placement"`
	Endpoint            jsonv1.RawMessage `json:"endpoint"`
	SubFields           []ACFField        `json:"sub_fields"`
	Layouts             []ACFLayout       `json:"-"`
	Clone               []string          `json:"clone"`
	CloneDisplay        jsonv1.RawMessage `json:"display"`
	ClonePrefixName     jsonv1.RawMessage `json:"prefix_name"`
	ClonePrefixLabel    jsonv1.RawMessage `json:"prefix_label"`
	CloneLayout         jsonv1.RawMessage `json:"layout"`
	RequiredValue       jsonv1.RawMessage `json:"required"`
	MultipleValue       jsonv1.RawMessage `json:"multiple"`
	LayoutValue         jsonv1.RawMessage `json:"layouts"`
	// Presentation settings: the desk draws them, values do not depend on them.
	Instructions    jsonv1.RawMessage `json:"instructions"`
	Wrapper         jsonv1.RawMessage `json:"wrapper"`
	Placeholder     jsonv1.RawMessage `json:"placeholder"`
	Prepend         jsonv1.RawMessage `json:"prepend"`
	Append          jsonv1.RawMessage `json:"append"`
	Step            jsonv1.RawMessage `json:"step"`
	UIOnText        jsonv1.RawMessage `json:"ui_on_text"`
	UIOffText       jsonv1.RawMessage `json:"ui_off_text"`
	Message         jsonv1.RawMessage `json:"message"`
	ButtonLabel     jsonv1.RawMessage `json:"button_label"`
	Collapsed       jsonv1.RawMessage `json:"collapsed"`
	OtherChoice     jsonv1.RawMessage `json:"other_choice"`
	nested          bool
	layout          string
	cloneOrigin     string
	cloneSite       string
	cloneWrapper    bool
	cloneUnprefixed bool
}

type acfField = ACFField

type ACFLayout struct {
	Key              string            `json:"key"`
	Name             string            `json:"name"`
	Label            string            `json:"label"`
	Path             string            `json:"-"`
	Fields           []ACFField        `json:"sub_fields"`
	MinRows          jsonv1.RawMessage `json:"min"`
	MaxRows          jsonv1.RawMessage `json:"max"`
	ConditionalLogic jsonv1.RawMessage `json:"conditional_logic"`
	Display          jsonv1.RawMessage `json:"display"`
}

type ACFInventory struct {
	Groups                    int            `json:"groups"`
	GroupsWithLocationRules   int            `json:"groups_with_location_rules"`
	DisabledGroups            int            `json:"disabled_groups"`
	Layouts                   int            `json:"layouts"`
	FieldOccurrences          int            `json:"field_occurrences"`
	UniqueFieldKeys           int            `json:"unique_field_keys"`
	RepeatedFieldKeys         int            `json:"repeated_field_keys"`
	ExtraOccurrences          int            `json:"extra_occurrences"`
	KeysRepeatedAcrossLayouts int            `json:"keys_repeated_across_layouts"`
	MaxFieldDepth             int            `json:"max_field_depth"`
	ConditionalFields         int            `json:"conditional_fields"`
	FieldKinds                map[string]int `json:"field_kinds"`
	CloneReferences           map[string]int `json:"clone_references"`
	Unsupported               map[string]int `json:"unsupported"`
	declaredTabs              int
}

// ReadACFSchema analyzes a bounded local ACF export without opening a site or
// dereferencing a clone. Provenance paths never contain source identifiers.
func ReadACFSchema(input io.Reader) ([]ACFGroup, ACFInventory, error) {
	catalog, err := loadACF(input)
	return catalog.groups, catalog.inventory, err
}

type acfCatalog struct {
	groups      []ACFGroup
	definitions acfDefinitions
	inventory   ACFInventory
}

func loadACF(input io.Reader) (acfCatalog, error) {
	groups, err := decodeACF(input)
	if err != nil {
		return acfCatalog{}, err
	}
	return catalogACFGroups(groups)
}

func decodeACF(input io.Reader) ([]ACFGroup, error) {
	groups, err := decodeACFGroups[ACFGroup](input)
	if err != nil {
		return nil, err
	}
	for i := range groups {
		if groups[i].Fields == nil {
			return nil, errors.New("ACF group must contain a fields array")
		}
		groups[i].Path = acfGroupPath(i)
	}
	return groups, nil
}

func catalogACFGroups(groups []ACFGroup) (acfCatalog, error) {
	report := ACFInventory{FieldKinds: map[string]int{}, Unsupported: map[string]int{}, CloneReferences: map[string]int{
		"total": 0, "field_in_export": 0, "group_in_export": 0, "ambiguous_field": 0, "ambiguous_group": 0,
		"missing_from_export": 0, "unsupported_reference": 0,
	}}
	definitions := make(acfDefinitions)
	groupKeys := make(map[string]int, len(groups))
	var clones []string
	for i := range groups {
		group := &groups[i]
		if hasACFLocationRules(group.Location) {
			report.GroupsWithLocationRules++
		}
		if acfGroupDisabled(group.Active) {
			report.DisabledGroups++
		}
		groupKeys[group.Key]++
		if err := catalogFields(group.Fields, group.Path, "", definitions, &report, &clones, 1); err != nil {
			return acfCatalog{inventory: report}, err
		}
	}
	report.Groups, report.UniqueFieldKeys = len(groups), len(definitions)
	for _, fields := range definitions {
		if len(fields) < 2 {
			continue
		}
		report.RepeatedFieldKeys++
		report.ExtraOccurrences += len(fields) - 1
		for _, next := range fields[1:] {
			if next.layout != fields[0].layout {
				report.KeysRepeatedAcrossLayouts++
				break
			}
		}
	}
	for _, ref := range clones {
		report.CloneReferences["total"]++
		switch {
		case strings.HasPrefix(ref, "field_") && len(definitions[ref]) == 1:
			report.CloneReferences["field_in_export"]++
		case strings.HasPrefix(ref, "field_") && len(definitions[ref]) > 1:
			report.CloneReferences["ambiguous_field"]++
		case strings.HasPrefix(ref, "group_") && groupKeys[ref] == 1:
			report.CloneReferences["group_in_export"]++
		case strings.HasPrefix(ref, "group_") && groupKeys[ref] > 1:
			report.CloneReferences["ambiguous_group"]++
		case strings.HasPrefix(ref, "field_") || strings.HasPrefix(ref, "group_"):
			report.CloneReferences["missing_from_export"]++
		default:
			report.CloneReferences["unsupported_reference"]++
		}
	}
	return acfCatalog{groups: groups, definitions: definitions, inventory: report}, nil
}

func decodeACFGroups[Group any](input io.Reader) ([]Group, error) {
	raw, err := io.ReadAll(io.LimitReader(input, maxACFBytes+1))
	if err != nil || len(raw) > maxACFBytes {
		return nil, errors.New("could not read ACF Local JSON within size limit")
	}
	raw = bytes.TrimSpace(raw)
	var groups []Group
	if len(raw) > 0 && raw[0] == '{' {
		groups = make([]Group, 1)
		err = json.Unmarshal(raw, &groups[0])
	} else if len(raw) > 0 && raw[0] == '[' {
		err = json.Unmarshal(raw, &groups)
	}
	if err != nil || len(groups) == 0 {
		return nil, errors.New("ACF Local JSON must contain a field group or an array of groups")
	}
	return groups, nil
}

func acfGroupPath(index int) string {
	return fmt.Sprintf("groups[%d]", index)
}

func catalogFields(fields []ACFField, prefix, layout string, definitions acfDefinitions, report *ACFInventory, clones *[]string, depth int) error {
	if len(fields) == 0 {
		return nil
	}
	if depth > 16 || report.FieldOccurrences+len(fields) > 10000 {
		return errors.New("ACF field depth or count exceeds inventory limits")
	}
	for i := range fields {
		if report.FieldOccurrences >= 10000 {
			return errors.New("ACF field depth or count exceeds inventory limits")
		}
		field := &fields[i]
		field.Path, field.layout, field.nested = fmt.Sprintf("%s.fields[%d]", prefix, i), layout, depth > 1
		field.Required = enabledFlag(field.RequiredValue)
		field.Multiple = field.Type == "checkbox" || enabledFlag(field.MultipleValue)
		report.FieldOccurrences++
		report.MaxFieldDepth = max(report.MaxFieldDepth, depth)
		kind := acfKind(field.Type)
		report.FieldKinds[kind]++
		if field.Name == "" {
			report.Unsupported["unnamed_fields"]++
		}
		if field.nested || field.Type == "repeater" || field.Type == "flexible_content" || field.Type == "group" || field.Type == "clone" {
			report.Unsupported["nested_or_reused_definitions"]++
		}
		if hasConditionalLogic(field.ConditionalLogic) {
			report.ConditionalFields++
			report.Unsupported["conditional_logic"]++
		}
		if field.Type == "tab" || field.Type == "accordion" || field.Type == "message" {
			report.Unsupported["presentation_only_fields"]++
		}
		if field.Type == "tab" && strings.TrimSpace(field.Label) != "" {
			report.declaredTabs++
		}
		if kind == "custom_or_unknown" {
			report.Unsupported["custom_or_unknown_field_kinds"]++
		}
		*clones = append(*clones, field.Clone...)
		if err := catalogFields(field.SubFields, field.Path, layout, definitions, report, clones, depth+1); err != nil {
			return err
		}
		// A screen may index a subset of a validated export. Reuse the
		// decoded layout tree when several source types share that group.
		if field.Layouts == nil && len(field.LayoutValue) > 0 {
			var err error
			field.Layouts, err = decodeLayouts(field.LayoutValue)
			if err != nil {
				return err
			}
		}
		for i := range field.Layouts {
			layout := &field.Layouts[i]
			layout.Path = fmt.Sprintf("%s.layouts[%d]", field.Path, i)
			report.Layouts++
			if layout.Key == "" {
				report.Unsupported["layouts_without_stable_keys"]++
			}
			if err := catalogFields(layout.Fields, layout.Path, layout.Path, definitions, report, clones, depth+1); err != nil {
				return err
			}
		}
		if strings.HasPrefix(field.Key, "field_") && len(field.Key) > len("field_") {
			definitions[field.Key] = append(definitions[field.Key], *field)
		} else {
			report.Unsupported["missing_or_unrecognized_field_keys"]++
		}
	}
	return nil
}

func enabledFlag(raw jsonv1.RawMessage) bool {
	switch string(bytes.TrimSpace(raw)) {
	case "true", "1", `"1"`:
		return true
	default:
		return false
	}
}

func hasConditionalLogic(raw jsonv1.RawMessage) bool {
	var rules []jsonv1.RawMessage
	return jsonv1.Unmarshal(raw, &rules) == nil && len(rules) > 0
}

func decodeLayouts(raw jsonv1.RawMessage) ([]ACFLayout, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil, nil
	}
	invalid := errors.New("ACF layouts must be an array or ordered object of layout definitions")
	var result []ACFLayout
	if raw[0] == '[' {
		var layouts []*ACFLayout
		if err := json.Unmarshal(raw, &layouts); err != nil {
			return nil, invalid
		}
		for _, layout := range layouts {
			if layout == nil {
				return nil, invalid
			}
			result = append(result, *layout)
		}
		return result, nil
	}
	if raw[0] != '{' {
		return nil, invalid
	}
	// ACF object layouts retain their order from the source. Decode one
	// member at a time and reject duplicate JSON names without exposing them.
	decoder := jsonv1.NewDecoder(bytes.NewReader(raw))
	if _, err := decoder.Token(); err != nil {
		return nil, invalid
	}
	seen := map[string]bool{}
	for decoder.More() {
		name, err := decoder.Token()
		key, ok := name.(string)
		if err != nil || !ok || seen[key] {
			return nil, invalid
		}
		seen[key] = true
		var entry jsonv1.RawMessage
		var layout *ACFLayout
		if decoder.Decode(&entry) != nil || json.Unmarshal(entry, &layout) != nil || layout == nil {
			return nil, invalid
		}
		if layout.Key == "" {
			layout.Key = key
		}
		result = append(result, *layout)
	}
	if _, err := decoder.Token(); err != nil {
		return nil, invalid
	}
	return result, nil
}

func acfKind(kind string) string {
	switch kind {
	case "accordion", "tab", "message", "text", "textarea", "number", "range", "email", "url", "password",
		"image", "file", "wysiwyg", "oembed", "gallery", "select", "checkbox", "radio", "button_group", "true_false",
		"link", "post_object", "page_link", "relationship", "taxonomy", "user", "google_map", "date_picker", "date_time_picker",
		"time_picker", "color_picker", "icon_picker", "group", "repeater", "flexible_content", "clone", "acfe_code_editor":
		return kind
	default:
		return "custom_or_unknown"
	}
}
