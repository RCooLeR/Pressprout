package importer

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"pressprout/internal/storage"
)

// ACFCompilation separates source occurrences from synthetic layout fields.
// Review contains counts only and can be printed for a private customer schema.
type ACFCompilation struct {
	Definition storage.TypeDefinition
	Fields     map[string]FieldMapping
	Review     ACFSchemaReview
	Issues     []ACFSchemaIssue
	// messages holds the fields compiled from ACF message fields by source key.
	// They store no value, so they stay out of Fields and its value mapping.
	messages map[string]uuid.UUID
}

// ACFSchemaIssue locates a source occurrence without exposing names, keys or values.
// Issues are ordered lexically by ordinal path, category, then reason.
type ACFSchemaIssue struct {
	Path           string `json:"path"`
	Category       string `json:"category"`
	Reason         string `json:"reason"`
	ControllerPath string `json:"controller_path,omitempty"`
}

func (out *ACFCompilation) issue(path, category, reason string) {
	out.Issues = append(out.Issues, ACFSchemaIssue{Path: path, Category: category, Reason: reason})
}

type ACFSchemaReview struct {
	GroupSelection             *ACFGroupSelection `json:"group_selection,omitempty"`
	GroupsWithLocationRules    int                `json:"groups_with_location_rules"`
	DisabledGroups             int                `json:"disabled_groups"`
	MediaRestrictionsForReview int                `json:"media_restrictions_for_review,omitempty"`
	SourceFields               int                `json:"source_fields"`
	MappedFields               int                `json:"mapped_fields"`
	ResolvedClones             int                `json:"resolved_clones,omitempty"`
	SourceTextFields           int                `json:"source_text_fields"`
	SyntheticLayouts           int                `json:"synthetic_layouts"`
	LayoutsWithLimits          int                `json:"layouts_with_limits"`
	PresentationFields         int                `json:"presentation_fields"`
	DeclaredTabs               int                `json:"tabs_declared"`
	RenderableTabs             int                `json:"tabs_renderable"`
	UnsupportedPresentation    map[string]int     `json:"unsupported_presentation_types,omitempty"`
	ConditionalFields          int                `json:"conditional_fields"`
	ConditionalCompiled        int                `json:"conditional_fields_compiled"`
	ConditionalUnresolved      int                `json:"conditional_fields_unresolved"`
	ConditionalReasons         map[string]int     `json:"conditional_unresolved_reasons,omitempty"`
	ConditionalValueShapes     map[string]int     `json:"conditional_unsupported_value_shapes,omitempty"`
	EditorDefaultsRetained     int                `json:"editor_defaults_retained"`
	EditorDefaultFallbacks     int                `json:"editor_default_fallbacks"`
	EditorDefaultsUnresolved   int                `json:"editor_defaults_unresolved"`
	EditorDefaultReasons       map[string]int     `json:"editor_default_unresolved_reasons,omitempty"`
	ChoiceFields               int                `json:"choice_fields_backed"`
	DynamicChoiceFields        int                `json:"dynamic_choice_fields"`
	MultipleChoiceFields       int                `json:"multiple_choice_fields"`
	RoleRestrictedFields       int                `json:"role_restricted_fields,omitempty"`
	RoleRestrictionsForReview  int                `json:"role_restrictions_for_review,omitempty"`
	Unsupported                map[string]int     `json:"unsupported_value_types"`
}

// ACFGroupSelection counts source groups evaluated against the selected screen.
// The other schema review counts describe the matched groups.
type ACFGroupSelection struct {
	Matched  int `json:"matched"`
	Excluded int `json:"excluded"`
}

// CompileACF derives target UUIDs from the type and stable source keys.
// Renaming or reordering a field keeps its stored identity. Missing foreign
// media and custom references need an explicit resolver and stay unmapped.
func CompileACF(input io.Reader, target storage.TypeDefinition) (ACFCompilation, error) {
	return CompileACFWithOptions(input, target, ACFCompileOptions{})
}

type ACFCompileOptions struct {
	MapAttachments  bool
	MapPostObjects  bool
	PostObjectTypes []string
	Screen          *ACFLocationContext
}

func CompileACFWithOptions(input io.Reader, target storage.TypeDefinition, opts ACFCompileOptions) (ACFCompilation, error) {
	if opts.Screen != nil {
		if err := validateMappingACFScreen(opts.Screen.PostType, opts.Screen); err != nil {
			return ACFCompilation{}, err
		}
	}
	if len(opts.PostObjectTypes) > 32 || len(opts.PostObjectTypes) != 0 && !opts.MapPostObjects {
		return ACFCompilation{}, errors.New("custom ACF post object aliases require post object mapping and allow up to 32 distinct kinds")
	}
	aliases := make(map[string]bool, len(opts.PostObjectTypes))
	for _, kind := range opts.PostObjectTypes {
		if !acfCustomPostObjectKind(kind) || aliases[kind] {
			return ACFCompilation{}, errors.New("ACF post object aliases must be distinct custom field kinds")
		}
		aliases[kind] = true
	}
	if len(target.Fields) != 0 {
		return ACFCompilation{}, errors.New("ACF compilation requires an empty destination definition")
	}
	if err := storage.ValidateTypeDefinition(target); err != nil {
		return ACFCompilation{}, err
	}
	catalog, err := loadACF(input)
	if err != nil {
		return ACFCompilation{}, err
	}
	full := catalog
	var selection *ACFGroupSelection
	if opts.Screen != nil {
		catalog, selection, err = catalog.forScreen(*opts.Screen)
		if err != nil {
			return ACFCompilation{}, err
		}
	}
	inventory := catalog.inventory
	if inventory.RepeatedFieldKeys != 0 {
		return ACFCompilation{}, errors.New("field keys repeat across source definitions; split or disambiguate the mapping first")
	}
	catalog, clones, err := resolveACFClones(catalog, full)
	if err != nil {
		return ACFCompilation{}, err
	}
	groups, definitions := catalog.groups, catalog.definitions
	out := ACFCompilation{Definition: target, Fields: map[string]FieldMapping{},
		Review: ACFSchemaReview{
			GroupSelection: selection,
			SourceFields:   inventory.FieldOccurrences, DeclaredTabs: catalog.inventory.declaredTabs, Unsupported: map[string]int{},
			GroupsWithLocationRules: inventory.GroupsWithLocationRules, DisabledGroups: inventory.DisabledGroups,
			ResolvedClones: clones.resolved,
		}}
	renderedTabs := make(map[string]bool, inventory.declaredTabs)
	for _, group := range groups {
		legacy := out.compileACFPermissions(group.Permissions, group.Path)
		current := out.compileACFEGroupPermissions(group.ACFE, group.Path)
		if err = out.compileFields(group.Fields, uuid.Nil, group.Key, opts, renderedTabs, legacy.intersect(current)); err != nil {
			return ACFCompilation{}, err
		}
	}
	out.Issues = append(out.Issues, clones.issues...)
	if len(clones.issues) > 0 {
		out.Review.Unsupported["clone"] = len(clones.issues)
	}
	if omitted := out.Review.DeclaredTabs - out.Review.RenderableTabs; omitted > 0 {
		out.Review.UnsupportedPresentation = map[string]int{"tab": omitted}
	}
	out.compileEditorMetadata(groups, renderedTabs)
	slices.SortFunc(out.Issues, func(a, b ACFSchemaIssue) int {
		return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(a.Category, b.Category), cmp.Compare(a.Reason, b.Reason))
	})
	if err = storage.ValidateTypeDefinition(out.Definition); err != nil {
		return ACFCompilation{}, err
	}
	if _, err = prepareACFTarget(out.Fields, definitions, out.Definition.Fields); err != nil {
		return ACFCompilation{}, fmt.Errorf("generated ACF mapping failed import preflight: %w", err)
	}
	return out, nil
}

func acfScalar(f ACFField) string {
	switch f.Type {
	case "text", "textarea", "button_group", "radio", "wysiwyg", "acfe_code_editor", "email", "url", "time_picker":
		return "text"
	case "link":
		return "json"
	case "range":
		return "decimal"
	case "color_picker":
		if acfColorUnsupported(f) == "" {
			return "text"
		}
	case "select":
		if !f.Multiple {
			return "text"
		}
		return "json"
	case "checkbox":
		return "json"
	case "true_false":
		return "boolean"
	case "number":
		return "decimal"
	case "date_picker":
		return "date"
	case "repeater", "group", "flexible_content":
		return "container"
	}
	return ""
}

func activeACFCondition(raw json.RawMessage) bool {
	b := bytes.TrimSpace(raw)
	return len(b) > 0 && !bytes.Equal(b, []byte("0")) && !bytes.Equal(b, []byte("false")) && !bytes.Equal(b, []byte("null")) && !bytes.Equal(b, []byte("[]"))
}

func (out *ACFCompilation) compileFields(fields []ACFField, parent uuid.UUID, sourceGroup string, opts ACFCompileOptions, renderedTabs map[string]bool, groupPermissions acfPermissions) error {
	tabs := acfTabs{typeID: out.Definition.TypeID, sourceGroup: sourceGroup, review: &out.Review, renderedPaths: renderedTabs}
	for _, source := range fields {
		permissions := out.compileACFPermissions(source.Permissions, source.Path)
		switch source.Type {
		case "tab":
			out.Review.PresentationFields++
			if permissions == 0 {
				tabs.next(source)
			} else {
				tabs.current, tabs.groupID = storage.FieldTab{}, uuid.Nil
				out.reviewACFPermissions(source.Path, "presentation_permissions_require_review")
			}
			continue
		case "accordion", "message":
			out.Review.PresentationFields++
			if permissions != 0 {
				out.reviewACFPermissions(source.Path, "presentation_permissions_require_review")
				continue
			}
			if source.Type == "message" {
				out.compileACFMessage(source, parent, tabs.fieldTab())
			}
			continue
		}
		kind := acfScalar(source)
		if source.Type == "color_picker" {
			if reason := acfColorUnsupported(source); reason != "" {
				out.issue(source.Path, "unresolved_color_picker", reason)
			} else if acfColorHasPalette(source) {
				out.issue(source.Path, "color_picker_presentation", "custom_palette_not_transferred")
			}
		}
		if opts.MapAttachments && acfAttachment(source.Type) {
			if source.Type == "gallery" {
				if _, _, err := acfReferenceListBounds(source); err != nil {
					out.issue(source.Path, "unresolved_gallery", "invalid_selection_limits")
					out.Review.Unsupported["gallery"]++
					continue
				}
			}
			kind = "reference"
		}
		postObject := false
		if opts.MapPostObjects && (acfNativePostObject(source.Type) || slices.Contains(opts.PostObjectTypes, source.Type)) {
			if reason := acfPostObjectUnsupported(source); reason != "" {
				out.issue(source.Path, "unresolved_post_object", reason)
			} else {
				postObject, kind = true, "reference"
			}
		}
		if kind == "" {
			// Third-party type names can identify the source installation.
			// The default aggregate report uses the inventory's bounded labels.
			out.Review.Unsupported[acfKind(source.Type)]++
			continue
		}
		if source.Name == "" || source.Key == "" {
			return errors.New("a mapped data field has no stable source name or key")
		}
		f := storage.FieldDefinition{ID: uuid.NewSHA1(out.Definition.TypeID, []byte("acf-field:"+source.Key)), ParentID: parent,
			Key: source.Name, Label: source.Label, Kind: kind, Required: source.Required && !activeACFCondition(source.ConditionalLogic)}
		var err error
		f.EditRoles, err = groupPermissions.intersect(permissions).editRoles()
		if err != nil {
			return err
		}
		if f.EditRoles != "" {
			f.HideWhenRestricted = true
			out.Review.RoleRestrictedFields++
		}
		f.EditorTab = tabs.fieldTab()
		if postObject {
			f.ReferenceEditor = "article"
			f.ReferenceList = acfReferenceList(source)
			if f.ReferenceList {
				f.MinRows, f.MaxRows, _ = acfReferenceListBounds(source)
			}
		} else if kind == "reference" && acfAttachment(source.Type) {
			f.ReferenceEditor = acfAttachmentEditor(source.Type)
			f.ReferenceList = source.Type == "gallery"
			if f.ReferenceList {
				f.MinRows, f.MaxRows, _ = acfReferenceListBounds(source)
			}
			out.reviewAttachmentSettings(source)
		}
		if acfChoiceType(source.Type) {
			choices, err := compileACFChoices(source)
			if err != nil {
				return err
			}
			f.Choices = choices
			f.ChoiceList = kind == "json"
			if f.ChoiceList {
				out.Review.MultipleChoiceFields++
			}
			if choices == "" {
				out.Review.DynamicChoiceFields++
			} else {
				out.Review.ChoiceFields++
			}
		}
		switch source.Type {
		case "color_picker":
			f.TextEditor = "color"
		case "textarea":
			f.TextEditor = "textarea"
		case "wysiwyg":
			f.TextEditor = "html_source"
			out.Review.SourceTextFields++
		case "acfe_code_editor":
			f.TextEditor = "code"
			out.Review.SourceTextFields++
		}
		out.compileACFPresentation(source, &f)
		if kind == "container" {
			f.Layout = strings.TrimSuffix(source.Type, "_content")
			switch source.Type {
			case "group":
				f.MaxRows = 1
			case "repeater", "flexible_content":
				var err error
				f.MinRows, err = acfRowLimit(source.MinRows)
				if err != nil {
					return err
				}
				f.MaxRows, err = acfRowLimit(source.MaxRows)
				if err != nil {
					return err
				}
			}
		}
		m := FieldMapping{FieldID: f.ID, Kind: kind, Layout: f.Layout, PostObject: postObject}
		if source.Type == "flexible_content" {
			f.OneLayout = true
			m.Layouts = make(map[string]LayoutMapping, len(source.Layouts))
		}
		position := len(out.Definition.Fields)
		out.Definition.Fields = append(out.Definition.Fields, f)
		out.Review.MappedFields++
		for _, layout := range source.Layouts {
			if layout.Name == "" {
				return errors.New("flexible layout has no name")
			}
			key := layout.Key
			if key == "" {
				key = layout.Name
			}
			id := uuid.NewSHA1(f.ID, []byte("acf-layout:"+key))
			if _, duplicate := m.Layouts[layout.Name]; duplicate {
				return errors.New("duplicate layout name in one flexible field")
			}
			minRows, err := acfRowLimit(layout.MinRows)
			if err != nil {
				return fmt.Errorf("%s min: %w", layout.Path, err)
			}
			maxRows, err := acfRowLimit(layout.MaxRows)
			if err != nil {
				return fmt.Errorf("%s max: %w", layout.Path, err)
			}
			if maxRows > 0 && minRows > maxRows {
				return fmt.Errorf("%s: layout min exceeds max", layout.Path)
			}
			m.Layouts[layout.Name] = LayoutMapping{FieldID: id, Layout: "layout"}
			out.Definition.Fields = append(out.Definition.Fields, storage.FieldDefinition{
				ID: id, ParentID: f.ID, Key: layout.Name, Label: layout.Label, Kind: "container", Layout: "layout",
				LayoutMinRows: minRows, LayoutMaxRows: maxRows, Presentation: storage.FieldPresentation{RowLayout: acfLayoutDisplay(layout)}})
			out.Review.SyntheticLayouts++
			if minRows > 0 || maxRows > 0 {
				out.Review.LayoutsWithLimits++
			}
			if err := out.compileFields(layout.Fields, id, sourceGroup, opts, renderedTabs, 0); err != nil {
				return err
			}
		}
		if _, exists := out.Fields[source.Key]; exists {
			return fmt.Errorf("ambiguous source field at %s", source.Path)
		}
		out.Fields[source.Key] = m
		if err := out.compileFields(source.SubFields, f.ID, sourceGroup, opts, renderedTabs, 0); err != nil {
			return err
		}
		if source.Type == "repeater" {
			out.compileACFRowTitle(source, position)
		}
	}
	return nil
}

// compileACFMessage keeps an ACF message as a field that shows its text to
// editors and stores no value.
func (out *ACFCompilation) compileACFMessage(source ACFField, parent uuid.UUID, tab storage.FieldTab) {
	key := source.Name
	if key == "" {
		key = source.Key
	}
	if key == "" || len(key) > 128 {
		out.issue(source.Path, "presentation_not_transferred", "message")
		return
	}
	f := storage.FieldDefinition{ID: uuid.NewSHA1(out.Definition.TypeID, []byte("acf-field:"+source.Key)), ParentID: parent,
		Key: key, Label: source.Label, Kind: "text", EditorTab: tab}
	out.compileACFPresentation(source, &f)
	if f.Presentation.Control != "message" {
		return
	}
	if out.messages == nil {
		out.messages = map[string]uuid.UUID{}
	}
	out.messages[source.Key] = f.ID
	out.Definition.Fields = append(out.Definition.Fields, f)
}

// compileACFRowTitle names the sub-field ACF shows on a collapsed repeater row.
func (out *ACFCompilation) compileACFRowTitle(source ACFField, position int) {
	key := acfSetting(source.Collapsed)
	if key == "" {
		return
	}
	repeater := &out.Definition.Fields[position]
	if mapped, ok := out.Fields[key]; ok && mapped.Kind != "container" {
		for _, child := range out.Definition.Fields[position+1:] {
			if child.ID == mapped.FieldID && child.ParentID == repeater.ID {
				repeater.Presentation.RowTitle = child.ID
				return
			}
		}
	}
	out.issue(source.Path, "presentation_not_transferred", "row_title")
}

// ACF exports row limits as either numbers or decimal strings. An empty
// setting represents an unbounded field and has no destination constraint.
func acfRowLimit(raw json.RawMessage) (int, error) {
	token := strings.TrimSpace(string(raw))
	if token == "" || token == "null" {
		return 0, nil
	}
	if strings.HasPrefix(token, "\"") {
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return 0, errors.New("invalid ACF row limit")
		}
		token = strings.TrimSpace(value)
		if token == "" {
			return 0, nil
		}
	}
	limit, err := strconv.ParseUint(token, 10, 32)
	if errors.Is(err, strconv.ErrSyntax) {
		return 0, errors.New("ACF row limit must be a nonnegative integer or an empty setting")
	}
	if err != nil || limit > storage.MaxFieldValues {
		return 0, errors.New("ACF row limit is outside the supported integer range")
	}
	return int(limit), nil
}
