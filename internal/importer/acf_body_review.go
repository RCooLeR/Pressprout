package importer

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"golang.org/x/net/html"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type ACFBodySelection struct {
	MetaKey  string `json:"meta_key"`
	FieldKey string `json:"field_key"`
}

type ACFBodyReview struct {
	Body          json.RawMessage     `json:"body,omitempty"`
	Blocks        int                 `json:"blocks,omitempty"`
	PlainHeadings int                 `json:"plain_headings,omitempty"`
	Held          string              `json:"held,omitempty"`
	Selection     int                 `json:"selection,omitempty"`
	Issue         *ClassicReviewIssue `json:"issue,omitempty"`
}

const (
	maxACFBodySelections = 32
	maxACFBodyFieldBytes = 64 << 10
)

var (
	acfBodyMetaKey  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,127}$`)
	acfBodyFieldKey = regexp.MustCompile(`^field_[A-Za-z0-9_]{1,122}$`)
	acfSerialized   = regexp.MustCompile(`^(?:N;|[aOosibdCrRE]:[+-]?[0-9])`)
)

// PreviewACFBody converts only operator-selected, exactly paired ACF metadata.
// A held selection produces no proposed document and leaves the input intact.
func PreviewACFBody(body json.RawMessage, fields []ACFBodySelection) ACFBodyReview {
	return PreviewACFBodyWithSchema(body, fields, nil)
}

// PreviewACFBodyWithSchema also accepts an independently imported ACF registry
// as evidence for an exact path whose companion key is absent in the source.
// A supplied registry never overrides an existing reference.
func PreviewACFBodyWithSchema(body json.RawMessage, fields []ACFBodySelection, groups []ACFGroup) ACFBodyReview {
	hold := func(reason string, selection int) ACFBodyReview {
		return ACFBodyReview{Held: reason, Selection: selection}
	}
	if len(fields) < 1 || len(fields) > maxACFBodySelections {
		return hold("invalid_selection", 0)
	}
	wanted := make(map[string]bool, len(fields))
	for i, field := range fields {
		if !acfBodyMetaKey.MatchString(field.MetaKey) || !acfBodyFieldKey.MatchString(field.FieldKey) {
			return hold("invalid_selection", i+1)
		}
		if wanted[field.MetaKey] {
			return hold("duplicate_selection", i+1)
		}
		wanted[field.MetaKey] = true
	}
	if len(body) > storage.MaxJSONBytes {
		return hold("native_limits", 0)
	}
	var envelope map[string]json.RawMessage
	if err := jsonv2.Unmarshal(body, &envelope); err != nil {
		return hold("source_block_required", 0)
	}
	var existing []json.RawMessage
	if err := jsonv2.Unmarshal(envelope["blocks"], &existing); err != nil {
		return hold("source_block_required", 0)
	}
	_, native, err := content.ParseBlocksRetainingOpaqueImages(body, func(uuid.UUID, json.RawMessage) bool { return true })
	if err != nil || !native {
		return hold("source_block_required", 0)
	}
	positions := make(map[uuid.UUID]int, len(existing))
	var sourceID uuid.UUID
	var sourceIndex int
	var meta map[string][]string
	for i, raw := range existing {
		var block struct {
			ID      uuid.UUID       `json:"id"`
			Type    string          `json:"type"`
			Version int             `json:"version"`
			Attrs   json.RawMessage `json:"attrs"`
		}
		if err := jsonv2.Unmarshal(raw, &block); err != nil {
			return hold("source_block_required", 0)
		}
		positions[block.ID] = i
		if block.Type != "wordpress.source" {
			continue
		}
		if sourceID != uuid.Nil || block.Version != 1 {
			return hold("source_block_required", 0)
		}
		sourceID, sourceIndex = block.ID, i
		var payload struct {
			Meta []metaEntry `json:"meta"`
		}
		if err := jsonv2.Unmarshal(block.Attrs, &payload); err != nil {
			return hold("source_block_required", 0)
		}
		meta = make(map[string][]string)
		for _, row := range payload.Meta {
			if len(groups) > 0 || wanted[row.Key] || (strings.HasPrefix(row.Key, "_") && wanted[row.Key[1:]]) {
				meta[row.Key] = append(meta[row.Key], row.Value)
			}
		}
	}
	if sourceID == uuid.Nil {
		return hold("source_block_required", 0)
	}
	var selectedLists []uuid.UUID
	if raw, exists := envelope["list_blocks"]; exists && json.Unmarshal(raw, &selectedLists) != nil {
		return hold("native_limits", 0)
	}
	var generated []json.RawMessage
	var generatedLists []uuid.UUID
	var present int
	var plainHeadings int
	for i, field := range fields {
		values, reference := meta[field.MetaKey], meta["_"+field.MetaKey]
		switch {
		case len(values) == 0:
			return hold("missing_meta", i+1)
		case len(values) != 1 || len(reference) > 1:
			return hold("ambiguous_meta", i+1)
		case len(reference) == 0 && (len(groups) == 0 || !acfBodySchemaMatch(groups, meta, field)):
			return hold("missing_meta", i+1)
		case len(reference) == 1 && reference[0] != field.FieldKey:
			return hold("field_reference_mismatch", i+1)
		case strings.TrimSpace(values[0]) == "":
			return hold("empty_source", i+1)
		case !isACFBodyProse(values[0]):
			return hold("unsupported_value", i+1)
		}
		namespace := uuid.NewSHA1(sourceID, []byte("acf-body\x00"+field.MetaKey+"\x00"+field.FieldKey))
		markup, malformed := acfBodyCosmeticMarkup(values[0])
		if malformed != nil {
			return ACFBodyReview{Held: "unsupported_structure", Selection: i + 1, Issue: malformed}
		}
		markup, flattened := plainACFBodyHeadings(markup)
		blocks, lists, images, reason, issue := compileClassicFragments(namespace, markup, nil)
		if reason != "" {
			return ACFBodyReview{Held: reason, Selection: i + 1, Issue: safeACFBodyIssue(issue)}
		}
		if len(images) != 0 {
			return hold("media_not_supported", i+1)
		}
		if len(generated)+len(blocks) > MaxClassicReviewBlocks {
			return hold("native_limits", i+1)
		}
		plainHeadings += flattened
		generatedLists = append(generatedLists, lists...)
		for _, block := range blocks {
			raw, err := json.Marshal(block)
			if err != nil {
				return hold("native_limits", i+1)
			}
			if index, exists := positions[block.ID]; exists {
				if !equalACFBodyBlock(raw, existing[index]) {
					return hold("conversion_conflict", i+1)
				}
				present++
			}
			generated = append(generated, raw)
		}
	}
	if present != 0 {
		if present != len(generated) {
			return hold("conversion_conflict", 0)
		}
		for _, id := range generatedLists {
			if !slices.Contains(selectedLists, id) {
				return hold("conversion_conflict", 0)
			}
		}
		return hold("already_present", 0)
	}
	blocks := make([]json.RawMessage, 0, len(existing)+len(generated))
	blocks = append(blocks, existing[:sourceIndex]...)
	blocks = append(blocks, generated...)
	blocks = append(blocks, existing[sourceIndex:]...)
	envelope["blocks"], _ = json.Marshal(blocks)
	if len(generatedLists) > 0 {
		envelope["list_blocks"], _ = json.Marshal(append(selectedLists, generatedLists...))
	}
	proposed, err := json.Marshal(envelope)
	if err != nil || len(proposed) > storage.MaxJSONBytes {
		return hold("native_limits", 0)
	}
	_, _, err = content.ParseBlocksRetainingOpaqueImages(proposed, func(id uuid.UUID, raw json.RawMessage) bool {
		index, exists := positions[id]
		return exists && equalACFBodyBlock(raw, existing[index])
	})
	if err != nil {
		return hold("native_limits", 0)
	}
	return ACFBodyReview{Body: proposed, Blocks: len(generated), PlainHeadings: plainHeadings}
}

// Accept only standard font-size and emphasis-color utilities on supported
// prose elements. Concealment and interaction classes, unknown classes and
// other attributes still reach the strict classic converter.
func acfBodyCosmeticMarkup(source string) (string, *ClassicReviewIssue) {
	source = strings.ReplaceAll(strings.ReplaceAll(source, "\r\n", "\n"), "\r", "\n")
	tokens := html.NewTokenizer(strings.NewReader(source))
	var output strings.Builder
	var consumed int
	for kind := tokens.Next(); kind != html.ErrorToken; kind = tokens.Next() {
		raw := string(tokens.Raw())
		consumed += len(raw)
		if kind == html.StartTagToken {
			token := tokens.Token()
			if cosmeticACFBodyClass(token) {
				output.WriteString("<" + token.Data + strings.Repeat("\n", strings.Count(raw, "\n")) + ">")
				continue
			}
		}
		output.WriteString(raw)
	}
	// The classic splitter accepts an incomplete trailing token when its
	// stack is empty. Never silently discard that token in an ACF review.
	if consumed != len(source) || tokens.Err() != io.EOF {
		issue := &ClassicReviewIssue{Line: strings.Count(source[:consumed], "\n") + 1}
		if tag := classicIncompleteTag.FindStringSubmatch(source[consumed:]); len(tag) > 1 {
			issue.Tag = strings.ToLower(tag[1])
		}
		return "", safeACFBodyIssue(issue)
	}
	return output.String(), nil
}

// Normalize the selected ACF prose convention of one bold wrapper around the
// whole heading. Mixed and nested marks still reach the strict converter.
func plainACFBodyHeadings(source string) (string, int) {
	type span struct{ start, end int }
	const (
		findHeading = iota
		findWrapper
		inWrapper
		endHeading
	)
	var wrappers []span
	var open, close span
	var heading, bold string
	var hasText bool
	phase, offset := findHeading, 0
	tokens := html.NewTokenizer(strings.NewReader(source))
	for kind := tokens.Next(); kind != html.ErrorToken; kind = tokens.Next() {
		raw := string(tokens.Raw())
		current := span{offset, offset + len(raw)}
		offset = current.end
		token := tokens.Token()
		blank := kind == html.TextToken && strings.TrimSpace(token.Data) == ""
		switch phase {
		case findWrapper:
			if blank {
				continue
			}
			if kind == html.StartTagToken && (token.Data == "strong" || token.Data == "b") && len(token.Attr) == 0 {
				bold, open, hasText, phase = token.Data, current, false, inWrapper
				continue
			}
		case inWrapper:
			if kind == html.TextToken {
				hasText = hasText || !blank
				continue
			}
			if hasText && kind == html.EndTagToken && plainACFBodyEndTag(raw, bold) {
				close, phase = current, endHeading
				continue
			}
		case endHeading:
			if blank {
				continue
			}
			if kind == html.EndTagToken && plainACFBodyEndTag(raw, heading) {
				wrappers = append(wrappers, open, close)
			}
		}
		phase = findHeading
		if kind == html.StartTagToken && len(token.Attr) == 0 && len(token.Data) == 2 &&
			token.Data[0] == 'h' && token.Data[1] >= '2' && token.Data[1] <= '6' {
			heading, phase = token.Data, findWrapper
		}
	}
	if len(wrappers) == 0 {
		return source, 0
	}
	var result strings.Builder
	last := 0
	for _, wrapper := range wrappers {
		result.WriteString(source[last:wrapper.start])
		result.WriteString(strings.Repeat("\n", strings.Count(source[wrapper.start:wrapper.end], "\n")))
		last = wrapper.end
	}
	result.WriteString(source[last:])
	return result.String(), len(wrappers) / 2
}

func plainACFBodyEndTag(raw, name string) bool {
	inside, found := strings.CutPrefix(raw, "</")
	return found && strings.HasSuffix(inside, ">") &&
		strings.EqualFold(strings.TrimSpace(strings.TrimSuffix(inside, ">")), name)
}

func cosmeticACFBodyClass(token html.Token) bool {
	switch token.Data {
	case "p", "ul", "ol", "h2", "h3", "h4", "h5", "h6":
	default:
		return false
	}
	if len(token.Attr) != 1 || token.Attr[0].Key != "class" {
		return false
	}
	classes := strings.Fields(token.Attr[0].Val)
	for _, class := range classes {
		switch class {
		case "fs-1", "fs-2", "fs-3", "fs-4", "fs-5", "fs-6",
			"text-primary", "text-secondary", "text-success", "text-danger", "text-warning", "text-info":
		default:
			return false
		}
	}
	return len(classes) != 0
}

func isACFBodyProse(value string) bool {
	if len(value) > maxACFBodyFieldBytes || strings.ContainsFunc(value, func(r rune) bool {
		return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t'
	}) {
		return false
	}
	trimmed := strings.TrimSpace(value)
	if json.Valid([]byte(trimmed)) || acfSerialized.MatchString(trimmed) {
		return false
	}
	if !strings.ContainsFunc(trimmed, unicode.IsSpace) {
		if _, err := uuid.Parse(trimmed); err == nil {
			return false
		}
		if target, err := url.Parse(trimmed); err == nil && (target.Scheme != "" || strings.HasPrefix(trimmed, "/")) {
			return false
		}
	}
	return strings.ContainsFunc(trimmed, unicode.IsLetter)
}

func equalACFBodyBlock(a, b json.RawMessage) bool {
	left, right := jsontext.Value(bytes.Clone(a)), jsontext.Value(bytes.Clone(b))
	return left.Canonicalize() == nil && right.Canonicalize() == nil && bytes.Equal(left, right)
}

func safeACFBodyIssue(issue *ClassicReviewIssue) *ClassicReviewIssue {
	if issue == nil {
		return nil
	}
	safe := &ClassicReviewIssue{Line: issue.Line}
	switch issue.Tag {
	case "p", "ul", "ol", "li", "a", "br", "b", "strong", "i", "em", "s", "del", "u", "sup", "sub",
		"h1", "h2", "h3", "h4", "h5", "h6", "blockquote", "div", "span", "figure", "figcaption", "img",
		"script", "style", "iframe", "object", "embed", "form", "input":
		safe.Tag = issue.Tag
	}
	switch issue.Attribute {
	case "href", "target", "rel", "class", "style", "hidden", "id", "onclick", "src", "alt", "start", "value":
		safe.Attribute = issue.Attribute
	}
	return safe
}
