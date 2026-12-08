package importer

import (
	"context"
	"crypto/sha256"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const maxBlockMenuLinkBytes = 2048

// CompileWordPressBlockMenu converts one published WordPress Navigation post.
// All parsing and target resolution finish before a menu is returned.
func CompileWordPressBlockMenu(ctx context.Context, input io.ReadSeeker, mapping Mapping, site uuid.UUID, locale string, sourceID int64) ([]storage.NavigationEntry, error) {
	locale = canonicalLocale(locale)
	if site == uuid.Nil || locale == "" || sourceID < 1 || !mappingKey.MatchString(mapping.SourceKey) {
		return nil, errors.New("block menu conversion requires a site, destination locale, source mapping and positive source ID")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if _, err := input.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("open WXR for block menu conversion: %w", err)
	}
	checksum := sha256.New()
	selection := wordpressMenuSelection{blockID: sourceID}
	err := walkWXR(io.TeeReader(input, checksum), nil, func(id int64, source sourceItem) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return selection.visit(id, source)
	})
	if err != nil {
		return nil, fmt.Errorf("WordPress navigation %d: %w", sourceID, err)
	}
	items, err := selection.selectedItems()
	if err != nil {
		return nil, fmt.Errorf("WordPress navigation %d: %w", sourceID, err)
	}
	if err := resolveWordPressMenuTargets(ctx, input, checksum.Sum(nil), mapping, site, locale, items); err != nil {
		return nil, fmt.Errorf("WordPress navigation %d: %w", sourceID, err)
	}
	for _, item := range items {
		if item.targetID != 0 {
			if err := storage.ValidateNavigationEntries([]storage.NavigationEntry{item.entry}); err != nil {
				return nil, fmt.Errorf("WordPress navigation %d block %d: resolved target has an invalid label or link attributes", sourceID, item.id)
			}
		}
	}
	entries, err := wordPressMenuTree(items)
	if err != nil {
		return nil, fmt.Errorf("WordPress navigation %d: %w", sourceID, err)
	}
	if err := storage.ValidateNavigationEntries(entries); err != nil {
		return nil, fmt.Errorf("WordPress navigation %d: invalid converted navigation: %w", sourceID, err)
	}
	return entries, nil
}

type blockMenuAttributes struct {
	Label           string  `json:"label"`
	Kind            string  `json:"kind"`
	Type            string  `json:"type"`
	URL             string  `json:"url"`
	Title           string  `json:"title"`
	Description     string  `json:"description"`
	ID              int64   `json:"id"`
	Rel             *string `json:"rel"`
	OpensInNewTab   bool    `json:"opensInNewTab"`
	Nofollow        bool    `json:"nofollow"`
	IsTopLevelLink  bool    `json:"isTopLevelLink"`
	IsTopLevelItem  bool    `json:"isTopLevelItem"`
	IsParentSubmenu bool    `json:"isParentSubmenu"`
	ClassName       string  `json:"className"`
}

func parseWordPressBlockMenu(body string) ([]wordpressMenuItem, error) {
	type openBlock struct {
		name     string
		position int64
	}
	var stack []openBlock
	var items []wordpressMenuItem
	last := 0
	for _, marker := range markBlocks(body) {
		position := int64(len(items) + 1)
		if strings.TrimSpace(body[last:marker.start]) != "" {
			return nil, fmt.Errorf("block %d: raw markup or text is unsupported", position)
		}
		last = marker.end
		name := strings.TrimPrefix(marker.name, "core/")
		raw := marker.attributes
		if marker.closing {
			if len(stack) == 0 || stack[len(stack)-1].name != name || raw != "" {
				return nil, fmt.Errorf("block %d: unexpected or malformed closing marker", position)
			}
			block := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			row := items[block.position-1]
			if row.entry.Group && len(items) == int(block.position) {
				return nil, fmt.Errorf("block %d: a label-only submenu requires children", block.position)
			}
			continue
		}
		if len(items) >= storage.MaxNavigationEntries || len(stack) >= storage.MaxNavigationDepth {
			return nil, fmt.Errorf("block %d: menu exceeds the destination entry or depth limit", position)
		}
		if name != "navigation-link" && name != "navigation-submenu" {
			return nil, fmt.Errorf("block %d: unsupported navigation block (dynamic or custom block)", position)
		}
		if marker.selfClosing {
			raw = strings.TrimSpace(strings.TrimSuffix(raw, "/"))
		}
		var attrs blockMenuAttributes
		if err := decodeBlockMenuAttributes(raw, &attrs); err != nil {
			return nil, fmt.Errorf("block %d: malformed or unsupported navigation attributes", position)
		}
		item, err := readBlockMenuEntry(attrs, name == "navigation-submenu")
		if err != nil {
			return nil, fmt.Errorf("block %d: %w", position, err)
		}
		if marker.selfClosing && item.entry.Group {
			return nil, fmt.Errorf("block %d: a label-only submenu requires children", position)
		}
		item.id, item.order = position, position
		if len(stack) > 0 {
			item.parent = stack[len(stack)-1].position
		}
		items = append(items, item)
		if !marker.selfClosing {
			stack = append(stack, openBlock{name, position})
		}
	}
	if strings.TrimSpace(body[last:]) != "" {
		return nil, fmt.Errorf("block %d: raw markup or text is unsupported", len(items)+1)
	}
	if len(stack) != 0 {
		return nil, fmt.Errorf("block %d: missing closing marker", stack[len(stack)-1].position)
	}
	if len(items) == 0 {
		return nil, errors.New("block 1: no exported menu blocks")
	}
	return items, nil
}

func decodeBlockMenuAttributes(raw string, attrs *blockMenuAttributes) error {
	var members map[string]jsontext.Value
	if err := json.Unmarshal([]byte(raw), &members); err != nil || members == nil {
		return errors.New("navigation attributes must be an object")
	}
	for _, value := range members {
		if value.Kind() == 'n' {
			return errors.New("navigation attributes must not be null")
		}
	}
	return json.Unmarshal([]byte(raw), attrs, json.RejectUnknownMembers(true))
}

func readBlockMenuEntry(attrs blockMenuAttributes, submenu bool) (wordpressMenuItem, error) {
	var item wordpressMenuItem
	if strings.TrimSpace(attrs.Description) != "" {
		return item, errors.New("navigation descriptions are unsupported")
	}
	label, err := wordPressMenuLabel(attrs.Label)
	if err != nil {
		return item, err
	}
	item.entry = storage.NavigationEntry{Label: label, NewTab: attrs.OpensInNewTab, Title: attrs.Title}
	if attrs.ClassName != "" {
		// The block editor's Additional CSS classes field: space-separated class names.
		item.entry.Class = strings.Join(strings.Fields(attrs.ClassName), " ")
		if !content.ValidNavigationClass(item.entry.Class) {
			return item, errors.New("navigation CSS classes must be plain class names")
		}
	}
	if attrs.Rel != nil {
		item.entry.Rel = *attrs.Rel
	} else if attrs.Nofollow {
		item.entry.Rel = "nofollow"
	}
	explicitPost := attrs.Kind == "post-type" || attrs.Kind == "post_type"
	if attrs.Kind == "taxonomy" {
		if attrs.ID < 1 || !mappingKey.MatchString(attrs.Type) || attrs.Type == "nav_menu" {
			return item, errors.New("ambiguous or unsupported taxonomy reference")
		}
		item.targetID, item.targetType, item.targetTaxonomy = attrs.ID, attrs.Type, true
		if attrs.URL != "" {
			address, err := parseWordPressSourceURL(attrs.URL)
			if err != nil || strings.Contains(attrs.URL, "#") {
				return item, errors.New("invalid taxonomy source URL or unsupported fragment")
			}
			if address.RawQuery != "" || address.ForceQuery {
				item.plainPermalink = attrs.URL
			}
		}
	} else if explicitPost || (attrs.Kind == "" && attrs.ID != 0) {
		if attrs.ID < 1 || attrs.Type == "custom" || !mappingKey.MatchString(attrs.Type) || !articleType(attrs.Type) {
			return item, errors.New("ambiguous or unsupported post-type reference")
		}
		item.targetID, item.targetType = attrs.ID, attrs.Type
		if attrs.URL != "" {
			address, err := parseWordPressSourceURL(attrs.URL)
			if err != nil {
				return item, err
			}
			if strings.Contains(attrs.URL, "#") {
				return item, errors.New("post-type URL fragments cannot be preserved")
			}
			if address.RawQuery != "" || address.ForceQuery {
				if !wordPressIdentityQuery(address, attrs.Type, attrs.ID) {
					return item, errors.New("post-type URL query cannot be preserved")
				}
				item.plainPermalink = attrs.URL
			}
		}
	} else {
		if (attrs.Kind != "" && attrs.Kind != "custom") || (attrs.Type != "" && attrs.Type != "custom") || attrs.ID != 0 {
			return item, errors.New("ambiguous or unsupported navigation reference (taxonomy or mixed link)")
		}
		item.entry.URL = attrs.URL
		item.entry.Group = submenu && attrs.URL == ""
	}
	// Validate each block's retained data with storage rules and keep the
	// source position in errors. Linked labels and child nodes resolve later.
	check := item.entry
	if item.targetID != 0 {
		key := uuid.NewSHA1(uuid.NameSpaceURL, []byte("wordpress-menu-validation"))
		if item.targetTaxonomy {
			check.TermID = &key
		} else {
			check.ContentID = &key
		}
		if strings.TrimSpace(check.Label) == "" {
			check.Label = "WordPress link target"
		}
	}
	if check.Group {
		check.Children = []storage.NavigationEntry{{Label: "WordPress menu child", URL: "/"}}
	}
	if err := storage.ValidateNavigationEntries([]storage.NavigationEntry{check}); err != nil {
		return item, errors.New("navigation entry has an invalid label, URL or link attributes")
	}
	return item, nil
}

func parseWordPressSourceURL(raw string) (*url.URL, error) {
	address, err := url.Parse(raw)
	if len(raw) > maxBlockMenuLinkBytes || err != nil || address.Opaque != "" || address.User != nil ||
		(address.Scheme != "" && address.Scheme != "http" && address.Scheme != "https") ||
		(address.Scheme != "" && address.Hostname() == "") || (address.Scheme == "" && address.Host != "") {
		return nil, errors.New("invalid post-type source URL")
	}
	return address, nil
}

// Core plain permalinks use only a post ID and, for custom post types,
// optionally the type. Require the matching URL on the WXR target before
// replacing such a query with a stable reference. Never consume other queries.
func wordPressIdentityQuery(address *url.URL, kind string, id int64) bool {
	values, err := url.ParseQuery(address.RawQuery)
	if err != nil || address.RawQuery == "" {
		return false
	}
	identityKey := "p"
	if kind == "page" {
		identityKey = "page_id"
	}
	identity := values[identityKey]
	if len(identity) != 1 || identity[0] != strconv.FormatInt(id, 10) {
		return false
	}
	if len(values) == 1 {
		return true
	}
	types := values["post_type"]
	return kind != "page" && kind != "post" && len(values) == 2 && len(types) == 1 && types[0] == kind
}

func sameWordPressPlainPermalink(menuURL, permalink, kind string, id int64) bool {
	source, err := parseWordPressSourceURL(permalink)
	if err != nil || strings.Contains(permalink, "#") || !wordPressIdentityQuery(source, kind, id) {
		return false
	}
	link, err := parseWordPressSourceURL(menuURL)
	if err != nil || !wordPressIdentityQuery(link, kind, id) {
		return false
	}
	// A site-relative URL has no authority to compare, but its path and
	// decoded query must still match the exported permalink.
	if link.Scheme != "" && (link.Scheme != source.Scheme || !strings.EqualFold(link.Host, source.Host)) {
		return false
	}
	return link.EscapedPath() == source.EscapedPath() && link.Query().Encode() == source.Query().Encode()
}
