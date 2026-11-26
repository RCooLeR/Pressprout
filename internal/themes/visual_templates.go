package themes

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// VisualTemplates can reorder the blocks supplied by the built-in visual theme.
// An omitted list retains the corresponding default order.
type VisualTemplates struct {
	Article []string `json:"article,omitempty"`
	Archive []string `json:"archive,omitempty"`
	Header  []string `json:"header,omitempty"`
}

var (
	articleBlockOrder = []string{"breadcrumbs", "title", "reading-time", "featured-image", "body", "discussion"}
	archiveBlockOrder = []string{"title", "translations", "search", "results", "pagination"}
	headerBlockOrder  = []string{"identity", "navigation"}
	visualBlock       = regexp.MustCompile(`(?ms)^@@block:([a-z-]+)@@\r?\n(.*?)^@@end@@\r?\n`)
)

func (design *VisualDesign) UnmarshalJSON(raw []byte) error {
	// A pointer distinguishes an absent object on save. Inspect the raw
	// members first so incoming null is not silently treated as absent.
	var fields map[string]jsontext.Value
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	if rawTemplates, present := fields["templates"]; present {
		var entries map[string]jsontext.Value
		if err := json.Unmarshal(rawTemplates, &entries); err != nil || entries == nil {
			return fmt.Errorf("%w: templates must be an object", ErrInvalidVisualDesign)
		}
		for name, value := range entries {
			if value.Kind() != '[' {
				return fmt.Errorf("%w: %s template must be an array", ErrInvalidVisualDesign, name)
			}
		}
	}
	if rawParts, present := fields["parts"]; present {
		if err := checkVisualPartsJSON(rawParts); err != nil {
			return err
		}
	}
	type plainDesign VisualDesign
	return json.Unmarshal(raw, (*plainDesign)(design), json.RejectUnknownMembers(true))
}

// Equal compares design settings and the contents of each supplied order.
func (design VisualDesign) Equal(other VisualDesign) bool {
	left, right := design.Templates, other.Templates
	leftParts, rightParts := design.Parts, other.Parts
	design.Templates, other.Templates = nil, nil
	design.Parts, other.Parts = nil, nil
	if design != other || (left == nil) != (right == nil) {
		return false
	}
	return leftParts.equal(rightParts) && (left == nil || slices.Equal(left.Article, right.Article) &&
		slices.Equal(left.Archive, right.Archive) && slices.Equal(left.Header, right.Header))
}

func (templates *VisualTemplates) normalized() (*VisualTemplates, error) {
	if templates == nil {
		return nil, nil
	}
	result := &VisualTemplates{}
	for _, template := range []struct {
		name          string
		order, preset []string
		destination   *[]string
	}{
		{"article", templates.Article, articleBlockOrder, &result.Article},
		{"archive", templates.Archive, archiveBlockOrder, &result.Archive},
		{"header", templates.Header, headerBlockOrder, &result.Header},
	} {
		if template.order == nil || slices.Equal(template.order, template.preset) {
			continue
		}
		if len(template.order) != len(template.preset) {
			return nil, fmt.Errorf("%w: %s template requires each block once", ErrInvalidVisualDesign, template.name)
		}
		for _, block := range template.preset {
			if !slices.Contains(template.order, block) {
				return nil, fmt.Errorf("%w: %s template requires each block once", ErrInvalidVisualDesign, template.name)
			}
		}
		*template.destination = slices.Clone(template.order)
	}
	if result.Article == nil && result.Archive == nil && result.Header == nil {
		return nil, nil
	}
	return result, nil
}

func visualEntries(templates *VisualTemplates) (string, string) {
	single, archive := visualSingle, visualArchive
	if templates != nil {
		single = reorderVisualBlocks(single, templates.Article, "title", false)
		archive = reorderVisualBlocks(archive, templates.Archive, "title", true)
		single = reorderVisualBlocks(single, templates.Header, "identity", false)
		archive = reorderVisualBlocks(archive, templates.Header, "identity", false)
	}
	return visualBlock.ReplaceAllString(single, "$2"), visualBlock.ReplaceAllString(archive, "$2")
}

// The markers delineate complete expressions from the trusted templates.
// With no edits, stripping the markers reproduces the original release bytes.
func reorderVisualBlocks(source string, order []string, anchor string, bindArchive bool) string {
	if len(order) == 0 {
		return source
	}
	blocks := make(map[string]string, len(order))
	for _, match := range visualBlock.FindAllStringSubmatch(source, -1) {
		blocks[match[1]] = match[2]
	}
	var rendered strings.Builder
	for _, name := range order {
		part := blocks[name]
		if bindArchive && name != "title" {
			part = "{{with .Archive}}" + part + "{{end}}"
		}
		rendered.WriteString(part)
	}
	return visualBlock.ReplaceAllStringFunc(source, func(marked string) string {
		name := visualBlock.FindStringSubmatch(marked)[1]
		if name == anchor {
			return rendered.String()
		}
		if slices.Contains(order, name) {
			return ""
		}
		return marked
	})
}
