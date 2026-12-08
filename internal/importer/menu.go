package importer

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/net/html"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type wordpressMenuItem struct {
	id, parent, order int64
	targetID          int64
	targetType        string
	targetTaxonomy    bool
	plainPermalink    string
	entry             storage.NavigationEntry
}

type wordpressMenuTarget struct{ kind, title, permalink string }

type wordpressMenuSelection struct {
	classicSlug string
	blockID     int64
	items       []wordpressMenuItem
}

func (s *wordpressMenuSelection) visit(id int64, source sourceItem) error {
	if s.blockID != 0 {
		if id != s.blockID {
			return nil
		}
		if source.Type != "wp_navigation" || source.Status != "publish" || source.Protected {
			return errors.New("source must be a published, unprotected wp_navigation record")
		}
		var err error
		s.items, err = parseWordPressBlockMenu(source.Body)
		return err
	}
	if source.Type != "nav_menu_item" {
		return nil
	}
	var matches, memberships int
	untrusted := false
	for _, term := range source.Terms {
		if term.Domain == "nav_menu" {
			memberships++
			if term.Key == s.classicSlug {
				matches++
				untrusted = untrusted || term.Untrusted
			}
		}
	}
	if matches == 0 {
		return nil
	}
	if memberships != 1 || untrusted {
		return errors.New("selected menu item has ambiguous menu membership")
	}
	if len(s.items) == storage.MaxNavigationEntries {
		return errors.New("selected menu exceeds the destination entry limit")
	}
	item, err := readWordPressMenuItem(id, source)
	if err != nil {
		return fmt.Errorf("WordPress menu item %d: %w", id, err)
	}
	s.items = append(s.items, item)
	return nil
}

func (s *wordpressMenuSelection) selectedItems() ([]wordpressMenuItem, error) {
	if len(s.items) == 0 {
		if s.blockID != 0 {
			return nil, errors.New("no matching navigation record in the export")
		}
		return nil, errors.New("selected menu has no exported items")
	}
	if _, err := wordPressMenuTree(slices.Clone(s.items)); err != nil {
		return nil, err
	}
	return s.items, nil
}

// CompileWordPressMenu converts one classic WXR menu without modifying the
// destination. Only selected menu rows and their referenced titles are retained.
func CompileWordPressMenu(ctx context.Context, input io.ReadSeeker, mapping Mapping, site uuid.UUID, locale, menuSlug string) ([]storage.NavigationEntry, error) {
	locale = canonicalLocale(locale)
	if site == uuid.Nil || locale == "" || menuSlug == "" || strings.TrimSpace(menuSlug) != menuSlug ||
		utf8.RuneCountInString(menuSlug) > 200 || !mappingKey.MatchString(mapping.SourceKey) {
		return nil, errors.New("menu conversion requires a site, destination locale, source mapping and menu slug")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	first := sha256.New()
	selection := wordpressMenuSelection{classicSlug: menuSlug}
	if _, err := input.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("open WXR for menu conversion: %w", err)
	}
	err := walkWXR(io.TeeReader(input, first), nil, func(id int64, source sourceItem) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return selection.visit(id, source)
	})
	if err != nil {
		return nil, err
	}
	items, err := selection.selectedItems()
	if err != nil {
		return nil, err
	}
	if err := resolveWordPressMenuTargets(ctx, input, first.Sum(nil), mapping, site, locale, items); err != nil {
		return nil, err
	}
	entries, err := wordPressMenuTree(items)
	if err != nil {
		return nil, err
	}
	if err := storage.ValidateNavigationEntries(entries); err != nil {
		return nil, fmt.Errorf("converted navigation entries are invalid: %w", err)
	}
	return entries, nil
}

func readWordPressMenuItem(id int64, source sourceItem) (wordpressMenuItem, error) {
	item := wordpressMenuItem{id: id}
	if source.Status != "publish" || source.Protected {
		return item, errors.New("item must be published and unprotected")
	}
	if strings.TrimSpace(source.Body) != "" {
		return item, errors.New("menu item descriptions are unsupported")
	}
	orderText := strings.TrimSpace(source.MenuOrder)
	order, err := strconv.ParseInt(orderText, 10, 64)
	if err != nil || strconv.FormatInt(order, 10) != orderText {
		return item, errors.New("invalid menu order")
	}
	item.order = order
	meta := make(map[string]string, len(source.Meta))
	for _, field := range source.Meta {
		if _, duplicate := meta[field.Key]; duplicate {
			return item, errors.New("duplicate menu item metadata")
		}
		meta[field.Key] = field.Value
		switch field.Key {
		case "_menu_item_type", "_menu_item_object", "_menu_item_object_id", "_menu_item_menu_item_parent", "_menu_item_url",
			"_menu_item_target", "_menu_item_xfn", "_edit_last", "_edit_lock", "_wp_old_slug":
			// The last three values track WordPress editor history, not link behavior.
		case "_menu_item_rel", "_menu_item_attr_title", "_menu_item_description":
			if field.Value != "" {
				return item, errors.New("item has unsupported link attributes")
			}
		case "_menu_item_classes":
			class, err := wordPressMenuClasses(field.Value)
			if err != nil {
				return item, err
			}
			item.entry.Class = class
		default:
			return item, errors.New("item has unrecognized link metadata")
		}
	}
	item.parent, err = wordpressMenuNumber(meta["_menu_item_menu_item_parent"])
	if err != nil {
		return item, errors.New("invalid menu item parent")
	}
	item.entry.Label, err = wordPressMenuLabel(source.Title)
	if err != nil {
		return item, err
	}
	// WordPress saves the anchor's title attribute in post_excerpt. The XFN
	// field supplies rel, including relationships used by classic themes.
	item.entry.Title, err = wordPressMenuLabel(source.Excerpt)
	if err != nil {
		return item, fmt.Errorf("invalid link title: %w", err)
	}
	item.entry.Rel = meta["_menu_item_xfn"]
	switch strings.ToLower(meta["_menu_item_target"]) {
	case "", "_self":
	case "_blank":
		item.entry.NewTab = true
	default:
		return item, errors.New("unsupported browsing context for menu link")
	}
	switch meta["_menu_item_type"] {
	case "custom":
		if object := meta["_menu_item_object"]; object != "" && object != "custom" {
			return item, errors.New("invalid custom link object")
		}
		if value, ok := meta["_menu_item_object_id"]; ok {
			object, err := wordpressMenuNumber(value)
			if err != nil || (object != 0 && object != id) {
				return item, errors.New("invalid custom link object ID")
			}
		}
		item.entry.URL = meta["_menu_item_url"]
		if err := storage.ValidateNavigationEntries([]storage.NavigationEntry{item.entry}); err != nil {
			return item, errors.New("custom link needs a valid label, portable URL and link attributes")
		}
	case "post_type", "taxonomy":
		item.targetID, err = wordpressMenuNumber(meta["_menu_item_object_id"])
		item.targetType = meta["_menu_item_object"]
		item.targetTaxonomy = meta["_menu_item_type"] == "taxonomy"
		if item.targetTaxonomy {
			if err != nil || item.targetID == 0 || !mappingKey.MatchString(item.targetType) || item.targetType == "nav_menu" ||
				meta["_menu_item_url"] != "" {
				return item, errors.New("invalid taxonomy link target")
			}
			break
		}
		if err != nil || item.targetID == 0 || !mappingKey.MatchString(item.targetType) ||
			!articleType(item.targetType) || meta["_menu_item_url"] != "" {
			return item, errors.New("invalid post-type link target")
		}
	default:
		return item, errors.New("unsupported menu item type")
	}
	return item, nil
}

func wordpressMenuNumber(raw string) (int64, error) {
	number, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || number < 0 || strconv.FormatInt(number, 10) != raw {
		return 0, errors.New("expected a canonical nonnegative integer")
	}
	return number, nil
}

// WordPress outputs titles as HTML. Decode text entities once so the native
// template can escape the visible label. Inline elements need editorial review.
func wordPressMenuLabel(title string) (string, error) {
	tokens := html.NewTokenizer(strings.NewReader(title))
	var label strings.Builder
	for {
		switch tokens.Next() {
		case html.TextToken:
			label.Write(tokens.Text())
		case html.ErrorToken:
			if !errors.Is(tokens.Err(), io.EOF) || len(tokens.Raw()) != 0 || utf8.RuneCountInString(label.String()) > storage.MaxNavigationLabelRunes {
				return "", errors.New("menu title is invalid or exceeds the destination label limit")
			}
			return label.String(), nil
		default:
			return "", errors.New("menu title contains unsupported HTML markup")
		}
	}
}

func resolveWordPressMenuTargets(ctx context.Context, input io.ReadSeeker, checksum []byte, mapping Mapping, site uuid.UUID, locale string, items []wordpressMenuItem) error {
	if err := validateMappingRoutes(mapping); err != nil {
		return err
	}
	type reference struct {
		position                 int64
		needTitle, needPermalink bool
	}
	wanted := map[int64]reference{}
	termDomains := map[string]string{}
	for _, item := range items {
		if item.targetTaxonomy {
			termDomains[item.targetType] = item.targetType
		} else if item.targetID != 0 {
			ref := wanted[item.targetID]
			if ref.position == 0 {
				ref.position = item.id
			}
			ref.needTitle = ref.needTitle || strings.TrimSpace(item.entry.Label) == ""
			ref.needPermalink = ref.needPermalink || item.plainPermalink != ""
			wanted[item.targetID] = ref
		}
	}
	if len(wanted) == 0 && len(termDomains) == 0 {
		return ctx.Err()
	}
	if _, err := input.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("reopen WXR for menu target lookup: %w", err)
	}
	second := sha256.New()
	targets := map[int64]wordpressMenuTarget{}
	var terms *bindingEvidence
	var visitTerm func(wxrTermDefinition) error
	if len(termDomains) != 0 {
		terms = newBindingEvidence(termDomains, nil)
		visitTerm = func(definition wxrTermDefinition) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			terms.addDefinition(definition)
			return nil
		}
	}
	err := scanWXRWithTerms(io.TeeReader(input, second), nil, func(id int64, source sourceItem) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		ref, needed := wanted[id]
		if !needed {
			return nil
		}
		route, destination, inScreen, err := mapping.selectRoute(source)
		if route.kind == "" || !articleType(source.Type) || source.Status != "publish" || source.Protected {
			return fmt.Errorf("WordPress menu item %d target %d is inaccessible or unmapped for the destination locale", ref.position, id)
		}
		if err != nil {
			return fmt.Errorf("WordPress menu item %d target %d: %w", ref.position, id, err)
		}
		if !inScreen {
			return fmt.Errorf("WordPress menu item %d target %d is outside the matched ACF screen", ref.position, id)
		}
		if destinationLocale(destination, mapping.Items[strconv.FormatInt(id, 10)]) != locale {
			return fmt.Errorf("WordPress menu item %d target %d is inaccessible or unmapped for the destination locale", ref.position, id)
		}
		target := wordpressMenuTarget{kind: source.Type}
		if ref.needTitle {
			label, err := wordPressMenuLabel(source.Title)
			if err != nil || strings.TrimSpace(label) == "" {
				return fmt.Errorf("WordPress menu item %d target %d has no usable fallback title", ref.position, id)
			}
			target.title = label
		}
		if ref.needPermalink && len(source.Link) <= maxBlockMenuLinkBytes {
			target.permalink = source.Link
		}
		targets[id] = target
		return nil
	}, nil, nil, visitTerm)
	if err != nil {
		return err
	}
	if !bytes.Equal(checksum, second.Sum(nil)) {
		return errors.New("WXR changed during menu target lookup")
	}
	for i := range items {
		item := &items[i]
		if item.targetID == 0 {
			continue
		}
		if item.targetTaxonomy {
			if err := resolveWordPressMenuTerm(item, terms, mapping, locale); err != nil {
				return fmt.Errorf("WordPress menu item %d taxonomy target %d: %w", item.id, item.targetID, err)
			}
			continue
		}
		target, ok := targets[item.targetID]
		if !ok {
			return fmt.Errorf("WordPress menu item %d references an absent WXR target %d", item.id, item.targetID)
		}
		if target.kind != item.targetType {
			return fmt.Errorf("WordPress menu item %d has a mismatched post-type target %d", item.id, item.targetID)
		}
		if item.plainPermalink != "" && !sameWordPressPlainPermalink(item.plainPermalink, target.permalink, target.kind, item.targetID) {
			return fmt.Errorf("WordPress menu item %d has a query that does not match the target's plain permalink", item.id)
		}
		id := storage.WordPressContentID(site, mapping.SourceKey, item.targetID)
		item.entry.ContentID = &id
		if strings.TrimSpace(item.entry.Label) == "" {
			item.entry.Label = target.title
		}
	}
	return ctx.Err()
}

func wordPressMenuTree(items []wordpressMenuItem) ([]storage.NavigationEntry, error) {
	byID := make(map[int64]struct{}, len(items))
	for _, item := range items {
		byID[item.id] = struct{}{}
	}
	slices.SortFunc(items, func(a, b wordpressMenuItem) int {
		if order := cmp.Compare(a.order, b.order); order != 0 {
			return order
		}
		return cmp.Compare(a.id, b.id)
	})
	children := make(map[int64][]wordpressMenuItem, len(items))
	for _, item := range items {
		if _, exists := byID[item.parent]; item.parent != 0 && !exists {
			return nil, errors.New("selected menu has an orphaned entry")
		}
		children[item.parent] = append(children[item.parent], item)
	}
	seen := 0
	var build func(int64, int) ([]storage.NavigationEntry, error)
	build = func(parent int64, depth int) ([]storage.NavigationEntry, error) {
		rows := children[parent]
		if len(rows) == 0 {
			return nil, nil
		}
		if depth > storage.MaxNavigationDepth {
			return nil, errors.New("selected menu exceeds the destination depth limit")
		}
		entries := make([]storage.NavigationEntry, 0, len(rows))
		for _, row := range rows {
			entry := row.entry
			var err error
			entry.Children, err = build(row.id, depth+1)
			if err != nil {
				return nil, err
			}
			entries = append(entries, entry)
			seen++
		}
		return entries, nil
	}
	entries, err := build(0, 1)
	if err != nil {
		return nil, err
	}
	// Every node has a single existing parent. After traversing the roots,
	// any unvisited component necessarily contains a parent cycle.
	if seen != len(items) {
		return nil, errors.New("selected menu has a parent cycle")
	}
	return entries, nil
}

// wordPressMenuClasses reads the CSS classes WordPress serializes as a dense
// PHP array of strings, skipping the empty entries its menu screen saves.
func wordPressMenuClasses(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	values, err := readACFStringList(raw, 64)
	if err != nil {
		return "", errors.New("item has unsupported CSS classes")
	}
	tokens := make([]string, 0, len(values))
	for _, value := range values {
		for token := range strings.FieldsSeq(value) {
			if !slices.Contains(tokens, token) {
				tokens = append(tokens, token)
			}
		}
	}
	class := strings.Join(tokens, " ")
	if !content.ValidNavigationClass(class) {
		return "", errors.New("item has CSS classes that are not plain class names")
	}
	return class, nil
}
