package importer

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

const (
	maxACFRows      = 1000
	maxACFLayoutRaw = 128 << 10
	maxACFVisits    = storage.MaxFieldValues * 8
)

type acfNode struct {
	source      acfField
	target      FieldMapping
	children    []acfNode
	layouts     map[string]acfLayoutPlan
	choices     map[string]bool
	conditional bool
}

type acfLayoutPlan struct {
	target   LayoutMapping
	children []acfNode
}

type acfPlan struct{ roots []acfNode }

func supportedACFScalar(source acfField, destination string) bool {
	if source.Multiple {
		return (source.Type == "checkbox" || source.Type == "select") && destination == "json"
	}
	switch source.Type {
	case "color_picker":
		return destination == "text" && acfColorUnsupported(source) == ""
	case "text", "textarea", "select", "button_group", "radio", "wysiwyg", "acfe_code_editor", "email", "url", "time_picker":
		return destination == "text"
	case "link":
		return destination == "json"
	case "number", "range":
		return destination == "decimal" || destination == "integer"
	case "true_false":
		return destination == "boolean"
	case "date_picker":
		return destination == "date"
	case "image", "file":
		return destination == "reference"
	case "gallery":
		_, _, err := acfReferenceListBounds(source)
		return destination == "reference" && err == nil
	default:
		return false
	}
}

func supportedACFMappedScalar(source acfField, mapping FieldMapping) bool {
	if mapping.PostObject {
		return source.Key != "" && mapping.Kind == "reference" &&
			(acfNativePostObject(source.Type) || acfCustomPostObjectKind(source.Type)) &&
			acfPostObjectUnsupported(source) == ""
	}
	return supportedACFScalar(source, mapping.Kind)
}

func acfContainer(typ string) bool {
	return typ == "flexible_content" || typ == "repeater" || typ == "group"
}

func needsNestedACF(mappings map[string]FieldMapping, definitions acfDefinitions) bool {
	for key, mapping := range mappings {
		if mapping.Kind == "container" {
			return true
		}
		for _, source := range definitions[key] {
			if source.nested || source.cloneOrigin != "" || acfContainer(source.Type) {
				return true
			}
		}
	}
	return false
}

func compileACFPlan(mappings map[string]FieldMapping, definitions acfDefinitions,
	fields map[uuid.UUID]storage.FieldDefinition) (*acfPlan, error) {
	compiler := acfCompiler{mappings: mappings, fields: fields, used: map[uuid.UUID]bool{}, reached: map[string]bool{}}
	keys := make([]string, 0, len(mappings))
	for key := range mappings {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	plan := &acfPlan{}
	for _, key := range keys {
		if !strings.HasPrefix(key, "field_") || !mappingKey.MatchString(key) {
			return nil, errors.New("invalid ACF source key in nested mapping")
		}
		source, err := definitions.unique(key)
		if err != nil {
			return nil, errors.New("ambiguous ACF mapping key in the Local JSON")
		}
		if source.Key == "" {
			return nil, errors.New("nested ACF mappings require the Local JSON definition for each mapped field")
		}
		if source.nested {
			continue
		}
		node, err := compiler.node(source, uuid.Nil, false)
		if err != nil {
			return nil, err
		}
		plan.roots = append(plan.roots, node)
	}
	if len(compiler.reached) != len(mappings) {
		return nil, errors.New("nested ACF mapping skips a required ancestor or layout")
	}
	return plan, nil
}

type acfCompiler struct {
	mappings map[string]FieldMapping
	fields   map[uuid.UUID]storage.FieldDefinition
	used     map[uuid.UUID]bool
	reached  map[string]bool
}

func (c *acfCompiler) claim(id, parent uuid.UUID, kind, layout string) error {
	field := c.fields[id]
	if id == uuid.Nil || c.used[id] || field.ID != id || field.ParentID != parent ||
		field.Kind != kind || field.Layout != layout {
		return errors.New("ACF mapping target must match its schema kind, parent and layout")
	}
	c.used[id] = true
	return nil
}

func (c *acfCompiler) children(sources []acfField, parent uuid.UUID, conditional bool) ([]acfNode, error) {
	var nodes []acfNode
	for _, source := range sources {
		if _, exists := c.mappings[source.Key]; !exists {
			continue
		}
		node, err := c.node(source, parent, conditional)
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, node)
	}
	return nodes, nil
}

func (c *acfCompiler) node(source acfField, parent uuid.UUID, conditional bool) (acfNode, error) {
	target := c.mappings[source.Key]
	if target.PostObject && !supportedACFMappedScalar(source, target) {
		return acfNode{}, errors.New("unsupported ACF post object mapping")
	}
	if c.reached[source.Key] || len(source.Name) == 0 || len(source.Name) > 128 || strings.ContainsAny(source.Name, "\x00\r\n") {
		return acfNode{}, errors.New("invalid or ambiguous ACF field path")
	}
	if err := c.claim(target.FieldID, parent, target.Kind, target.Layout); err != nil {
		return acfNode{}, err
	}
	c.reached[source.Key] = true
	conditional = conditional || activeACFCondition(source.ConditionalLogic)
	node := acfNode{source: source, target: target, conditional: conditional}
	if !acfContainer(source.Type) {
		if !supportedACFMappedScalar(source, target) || target.Layout != "" || len(target.Layouts) != 0 {
			return acfNode{}, errors.New("unsupported nested ACF scalar mapping")
		}
		if acfChoiceType(source.Type) {
			choices, err := compileACFChoices(source)
			if err != nil {
				return acfNode{}, err
			}
			options, err := choices.Options()
			if err != nil {
				return acfNode{}, err
			}
			if len(options) != 0 {
				node.choices = make(map[string]bool, len(options))
				for _, option := range options {
					node.choices[option.Value] = true
				}
			}
		}
		return node, nil
	}
	if target.Kind != "container" || target.Layout == "" {
		return acfNode{}, errors.New("ACF container requires a matching target layout")
	}
	if source.Type != "flexible_content" {
		if len(target.Layouts) != 0 {
			return acfNode{}, errors.New("only flexible ACF fields accept named layout mappings")
		}
		children, err := c.children(source.SubFields, target.FieldID, conditional)
		node.children = children
		return node, err
	}
	if len(source.Layouts) == 0 || len(target.Layouts) != len(source.Layouts) {
		return acfNode{}, errors.New("flexible ACF mapping must cover every declared layout name")
	}
	node.layouts = make(map[string]acfLayoutPlan, len(source.Layouts))
	for _, layout := range source.Layouts {
		mapped, ok := target.Layouts[layout.Name]
		if _, duplicate := node.layouts[layout.Name]; !ok || duplicate || !mappingKey.MatchString(layout.Name) || mapped.Layout == "" {
			return acfNode{}, errors.New("flexible ACF layout mapping is missing or ambiguous")
		}
		if err := c.claim(mapped.FieldID, target.FieldID, "container", mapped.Layout); err != nil {
			return acfNode{}, err
		}
		children, err := c.children(layout.Fields, mapped.FieldID, conditional || activeACFCondition(layout.ConditionalLogic))
		if err != nil {
			return acfNode{}, err
		}
		node.layouts[layout.Name] = acfLayoutPlan{target: mapped, children: children}
	}
	return node, nil
}

type acfMaterializer struct {
	attachments map[string]verifiedAttachment
	postObject  postObjectResolver
	namespace   uuid.UUID
	meta        map[string][]string
	metaKeys    []string
	used        map[string]bool
	rootNames   []string
	ordinals    map[uuid.UUID]int64
	values      []storage.FieldValue
	visits      int
}

func (plan *acfPlan) convert(namespace uuid.UUID, item sourceItem, attachments map[string]verifiedAttachment, resolve postObjectResolver) ([]storage.FieldValue, int, error) {
	c := acfMaterializer{namespace: namespace, attachments: attachments, postObject: resolve, meta: map[string][]string{}, used: map[string]bool{}, ordinals: map[uuid.UUID]int64{}}
	for _, meta := range item.Meta {
		if _, exists := c.meta[meta.Key]; !exists {
			c.metaKeys = append(c.metaKeys, meta.Key)
		}
		c.meta[meta.Key] = append(c.meta[meta.Key], meta.Value)
	}
	sort.Strings(c.metaKeys)
	for _, root := range plan.roots {
		c.rootNames = append(c.rootNames, root.source.Name)
		if err := c.field(root, root.source.Name, uuid.Nil); err != nil {
			return nil, c.unresolved(), err
		}
	}
	return c.values, c.unresolved(), nil
}

func (c *acfMaterializer) unresolved() int {
	count := 0
	pending := map[string]bool{}
	for name, values := range c.meta {
		if strings.HasPrefix(name, "_") && !c.used[name] {
			for _, value := range values {
				if strings.HasPrefix(value, "field_") {
					count++
					pending[strings.TrimPrefix(name, "_")] = true
				}
			}
		}
	}
	// A damaged export may omit the hidden ACF reference. Account for any
	// unmatched raw metadata below a mapped root without echoing its contents.
	for _, root := range c.rootNames {
		if len(c.meta[root]) != 0 && !c.used[root] && !pending[root] {
			count++
			pending[root] = true
		}
		prefix := root + "_"
		for i := sort.SearchStrings(c.metaKeys, prefix); i < len(c.metaKeys) && strings.HasPrefix(c.metaKeys[i], prefix); i++ {
			path := c.metaKeys[i]
			if !c.used[path] && !pending[path] {
				count++
				pending[path] = true
			}
		}
	}
	return count
}

func (c *acfMaterializer) read(node acfNode, path string) (string, bool, error) {
	values := c.meta[path]
	refs := c.meta["_"+path]
	if len(values) == 0 && len(refs) == 0 {
		return "", false, nil
	}
	sourceKey := node.source.Key
	if node.source.cloneOrigin != "" {
		sourceKey = node.source.cloneOrigin
	}
	if c.used[path] || len(values) > 1 || len(refs) > 1 || (len(refs) == 1 && refs[0] != sourceKey) ||
		(node.source.cloneOrigin != "" && !node.source.cloneWrapper && len(refs) != 1) ||
		(len(values) == 0 && node.source.Type != "group" && !node.target.PostObject) {
		return "", false, errors.New("ACF value has ambiguous or inconsistent positional metadata")
	}
	c.used[path], c.used["_"+path] = true, true
	if len(values) == 0 {
		return "", !node.target.PostObject, nil
	}
	return values[0], true, nil
}

func (c *acfMaterializer) field(node acfNode, path string, parent uuid.UUID) error {
	c.visits++
	if c.visits > maxACFVisits || len(path) > 4096 {
		return errors.New("ACF positional value tree exceeds import limits")
	}
	if node.source.cloneUnprefixed {
		prefix := strings.TrimSuffix(path, node.source.Name)
		if !c.hasCloneValues(node.children, prefix) {
			return nil
		}
		row, err := c.row(node.target.FieldID, node.target.Layout, path, "group", parent)
		if err != nil {
			return err
		}
		return c.populateAt(node.children, prefix, row)
	}
	raw, present, err := c.read(node, path)
	if err != nil {
		if node.source.Type == "gallery" {
			return errACFReferenceListInvalid
		}
		return err
	}
	if !present {
		if node.source.Type != "group" ||
			(node.source.cloneWrapper && !c.hasCloneValues(node.children, path+"_")) ||
			(!node.source.cloneWrapper && !c.hasDescendant(path)) {
			return nil
		}
	}
	switch node.source.Type {
	case "group":
		row, err := c.row(node.target.FieldID, node.target.Layout, path, "group", parent)
		if err != nil {
			return err
		}
		return c.populate(node.children, path, row)
	case "repeater":
		count, err := acfCount(raw, maxACFRows)
		if err != nil {
			return err
		}
		for index := range count {
			slot := path + "_" + strconv.Itoa(index)
			row, err := c.row(node.target.FieldID, node.target.Layout, slot, "repeater", parent)
			if err != nil {
				return err
			}
			if err = c.populate(node.children, slot, row); err != nil {
				return err
			}
		}
	case "flexible_content":
		layouts, err := readACFLayoutNames(raw)
		if err != nil {
			return err
		}
		for index, name := range layouts {
			layout, ok := node.layouts[name]
			if !ok {
				return errors.New("ACF flexible value selects an unknown layout")
			}
			slot := path + "_" + strconv.Itoa(index)
			row, err := c.row(node.target.FieldID, node.target.Layout, slot, "flexible", parent)
			if err != nil {
				return err
			}
			// The stable layout field ID identifies the variant even if its
			// WordPress layout name changes in a later export.
			content, err := c.row(layout.target.FieldID, layout.target.Layout, slot, "layout", row)
			if err != nil {
				return err
			}
			if err = c.populate(layout.children, slot, content); err != nil {
				return err
			}
		}
	default:
		value := storage.FieldValue{ID: c.identity("scalar", path, node.target.FieldID), FieldID: node.target.FieldID,
			Kind: node.target.Kind, State: "scalar"}
		if node.source.Type == "gallery" || (node.target.PostObject && acfReferenceList(node.source)) {
			var values []storage.FieldValue
			if node.source.Type == "gallery" {
				values, err = materializeACFGallery(value, node.source, raw, c.attachments, node.conditional)
			} else {
				values, err = materializeACFPostObjectList(value, node.source, raw, c.postObject, node.conditional)
			}
			if err != nil {
				return err
			}
			for _, selected := range values {
				if err := c.append(selected, parent); err != nil {
					return err
				}
			}
			return nil
		}
		if node.target.PostObject {
			if err := materializeACFPostObject(&value, node.source, raw, c.postObject); err != nil {
				return err
			}
			return c.append(value, parent)
		}
		if acfAttachment(node.source.Type) {
			if err := materializeACFAttachment(&value, node.source.Type, raw, c.attachments); err != nil {
				return err
			}
			return c.append(value, parent)
		}
		if node.source.Multiple {
			if err := acfChoiceList(&value, raw, node.choices); err != nil {
				return err
			}
			return c.append(value, parent)
		}
		if len(node.choices) != 0 && !node.choices[raw] {
			// ACF also uses an empty string for an unset selection. An
			// explicitly declared empty token is materialized like any other.
			if raw == "" && (!node.source.Required || activeACFCondition(node.source.ConditionalLogic)) {
				return nil
			}
			return errors.New("ACF choice value is not a declared key")
		}
		if err := validateACFColor(node.source, raw); err != nil {
			return err
		}
		if err := acfValue(&value, node.source, raw); err != nil {
			return err
		}
		return c.append(value, parent)
	}
	return nil
}

func (c *acfMaterializer) hasDescendant(path string) bool {
	prefix := path + "_"
	index := sort.SearchStrings(c.metaKeys, prefix)
	return index < len(c.metaKeys) && strings.HasPrefix(c.metaKeys[index], prefix)
}

func (c *acfMaterializer) populate(children []acfNode, path string, row uuid.UUID) error {
	return c.populateAt(children, path+"_", row)
}

func (c *acfMaterializer) populateAt(children []acfNode, prefix string, row uuid.UUID) error {
	for _, child := range children {
		if err := c.field(child, prefix+child.source.Name, row); err != nil {
			return err
		}
	}
	return nil
}

func (c *acfMaterializer) hasCloneValues(children []acfNode, prefix string) bool {
	for _, child := range children {
		path := prefix + child.source.Name
		if child.source.cloneUnprefixed {
			if c.hasCloneValues(child.children, prefix) {
				return true
			}
		} else if len(c.meta[path]) != 0 || len(c.meta["_"+path]) != 0 ||
			(child.source.Type == "group" && c.hasDescendant(path)) {
			return true
		}
	}
	return false
}

func (c *acfMaterializer) identity(kind, path string, field uuid.UUID) uuid.UUID {
	return uuid.NewSHA1(c.namespace, []byte("pressprout:acf:"+kind+":"+field.String()+":"+path))
}

func (c *acfMaterializer) row(field uuid.UUID, layout, path, kind string, parent uuid.UUID) (uuid.UUID, error) {
	id := c.identity("container:"+kind, path, field)
	rowID := c.identity("row:"+kind, path, field)
	err := c.append(storage.FieldValue{ID: id, FieldID: field, Kind: "container", State: "container", Layout: &layout, RowID: &rowID}, parent)
	return id, err
}

func (c *acfMaterializer) append(value storage.FieldValue, parent uuid.UUID) error {
	if len(c.values) >= storage.MaxFieldValues {
		return errors.New("ACF positional value tree exceeds the field value limit")
	}
	if parent != uuid.Nil {
		value.ParentID = &parent
	}
	value.Ordinal = c.ordinals[parent]
	c.ordinals[parent]++
	c.values = append(c.values, value)
	return nil
}

func acfCount(raw string, limit int) (int, error) {
	if raw == "" {
		return 0, nil
	}
	count, err := strconv.ParseUint(raw, 10, 32)
	if err != nil || count > uint64(limit) || strconv.FormatUint(count, 10) != raw {
		return 0, errors.New("ACF container row count is invalid or exceeds the limit")
	}
	return int(count), nil
}

// readACFLayoutNames recognizes only the dense array of strings used by ACF.
// It does not implement PHP objects, references or general deserialization.
func readACFLayoutNames(raw string) ([]string, error) {
	values, err := readACFStringList(raw, 128)
	if err != nil {
		return nil, err
	}
	for _, value := range values {
		if !mappingKey.MatchString(value) {
			return nil, errors.New("invalid ACF layout name")
		}
	}
	return values, nil
}

// WordPress stores both layout sequences and checkbox values as consecutive
// integer keys with byte-counted string values. Recognizing this one grammar
// avoids interpreting arbitrary serialized PHP content from an export.
func readACFStringList(raw string, maxToken int) ([]string, error) {
	return readACFPositionalList(raw, maxToken, maxACFRows, false)
}

// ACF reference selectors additionally store positive integer IDs as PHP integers.
func readACFPositionalList(raw string, maxToken, maxCount int, allowInteger bool) ([]string, error) {
	if raw == "" {
		return []string{}, nil
	}
	invalid := errors.New("expected a bounded positional ACF array")
	maxRaw := maxACFLayoutRaw
	if allowInteger {
		maxRaw = maxCount*(maxToken+24) + 16
	}
	if len(raw) > maxRaw || !strings.HasPrefix(raw, "a:") {
		return nil, invalid
	}
	countText, tail, ok := strings.Cut(raw[2:], ":{")
	count, err := acfCount(countText, maxCount)
	// Even the shortest entry, i:0;i:1;, takes eight bytes.
	if !ok || err != nil || countText == "" || len(tail) < count*8+1 {
		return nil, invalid
	}
	names := make([]string, 0, count)
	for i := range count {
		prefix := fmt.Sprintf("i:%d;", i)
		if !strings.HasPrefix(tail, prefix) {
			return nil, invalid
		}
		tail = tail[len(prefix):]
		if allowInteger && strings.HasPrefix(tail, "i:") {
			value, rest, found := strings.Cut(tail[2:], ";")
			if !found || !attachmentID(value) {
				return nil, invalid
			}
			names = append(names, value)
			tail = rest
			continue
		}
		if !strings.HasPrefix(tail, "s:") {
			return nil, invalid
		}
		sizeText, data, found := strings.Cut(tail[2:], `:"`)
		size, err := acfCount(sizeText, maxToken)
		if !found || err != nil || len(data) < size+2 || data[size:size+2] != `";` ||
			!utf8.ValidString(data[:size]) || strings.IndexByte(data[:size], 0) >= 0 {
			return nil, invalid
		}
		names = append(names, data[:size])
		tail = data[size+2:]
	}
	if tail != "}" {
		return nil, invalid
	}
	return names, nil
}

func acfChoiceList(value *storage.FieldValue, raw string, allowed map[string]bool) error {
	items, err := readACFStringList(raw, 1024)
	if err != nil {
		return err
	}
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		if seen[item] || (len(allowed) > 0 && !allowed[item]) {
			return errors.New("ACF choice list contains a duplicate or undeclared value")
		}
		seen[item] = true
	}
	value.JSON, err = json.Marshal(items)
	return err
}
