package importer

import (
	"bytes"
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
)

// ACFLocationContext supplies the WordPress values known during preflight.
// Empty values are unknown. Use "default" for the default post template.
// NoPostTemplates means ACF has no template registry entry for the post type.
type ACFLocationContext struct {
	PostType        string `json:"post_type"`
	PostTemplate    string `json:"post_template,omitempty"`
	NoPostTemplates bool   `json:"no_post_templates,omitempty"`
}

type ACFLocationReport struct {
	Groups      []ACFLocationGroup `json:"groups"`
	Matched     int                `json:"matched"`
	Excluded    int                `json:"excluded"`
	NeedsReview int                `json:"needs_review"`
}

type ACFLocationGroup struct {
	Path   string `json:"path"`
	Status string `json:"status"`
	Reason string `json:"reason"`
}

const (
	acfLocationMatched     = "matched"
	acfLocationExcluded    = "excluded"
	acfLocationNeedsReview = "needs_review"
)

// InspectACFLocations evaluates a local export against one supplied context.
// Reports contain ordinal paths, fixed classifications, and counts only.
func InspectACFLocations(input io.Reader, context ACFLocationContext) (ACFLocationReport, error) {
	if err := validateACFLocationContext(context); err != nil {
		return ACFLocationReport{}, err
	}
	groups, err := decodeACFGroups[acfLocationGroupInput](input)
	if err != nil {
		return ACFLocationReport{}, err
	}
	report := ACFLocationReport{Groups: make([]ACFLocationGroup, 0, len(groups))}
	for i, group := range groups {
		if !group.Fields {
			return ACFLocationReport{}, errors.New("ACF group must contain a fields array")
		}
		report.evaluate(acfGroupPath(i), group, context)
	}
	return report, nil
}

func validateACFLocationContext(context ACFLocationContext) error {
	if context.NoPostTemplates && context.PostTemplate != "" {
		return errors.New("ACF location context cannot specify both a template and no templates")
	}
	if context.NoPostTemplates && context.PostType == "page" {
		return errors.New("use the selected template slug or default because ACF always registers pages")
	}
	return nil
}

func (report *ACFLocationReport) evaluate(path string, group acfLocationGroupInput, context ACFLocationContext) ACFLocationGroup {
	status, reason := evaluateACFGroupLocation(group, context)
	result := ACFLocationGroup{Path: path, Status: status, Reason: reason}
	report.Groups = append(report.Groups, result)
	switch status {
	case acfLocationMatched:
		report.Matched++
	case acfLocationExcluded:
		report.Excluded++
	case acfLocationNeedsReview:
		report.NeedsReview++
	}
	return result
}

func selectACFGroups(groups []ACFGroup, context ACFLocationContext) ([]ACFGroup, ACFLocationReport, error) {
	if err := validateACFLocationContext(context); err != nil {
		return nil, ACFLocationReport{}, err
	}
	var selected []ACFGroup
	report := ACFLocationReport{Groups: make([]ACFLocationGroup, 0, len(groups))}
	var uncertain ACFLocationGroup
	for _, group := range groups {
		result := report.evaluate(group.Path, acfLocationGroupInput{Active: group.Active, Location: group.Location}, context)
		if result.Status == acfLocationMatched {
			// Keep the original ordinal for issue paths and the original keys for UUIDs.
			selected = append(selected, group)
		} else if result.Status == acfLocationNeedsReview && uncertain.Path == "" {
			uncertain = result
		}
	}
	if report.NeedsReview != 0 {
		return nil, report, fmt.Errorf("ACF screen selection needs review at %s (%s). Verify the screen context and group location rules", uncertain.Path, uncertain.Reason)
	}
	if report.Matched == 0 {
		return nil, report, errors.New("ACF screen selection matched no field groups")
	}
	return selected, report, nil
}

// Schema generation and WXR import must index the same field occurrences.
// The original catalog already enforces whole-export bounds. Most single-group
// exports match in full and can reuse its field index and aggregate counts.
func (catalog acfCatalog) forScreen(screen ACFLocationContext) (acfCatalog, *ACFGroupSelection, error) {
	groups, locations, err := selectACFGroups(catalog.groups, screen)
	if err != nil {
		return acfCatalog{}, nil, err
	}
	if locations.Excluded > 0 {
		catalog, err = catalogACFGroups(groups)
		if err != nil {
			return acfCatalog{}, nil, err
		}
	}
	counts := &ACFGroupSelection{Matched: locations.Matched, Excluded: locations.Excluded}
	return catalog, counts, nil
}

type acfLocationGroupInput struct {
	Active   jsonv1.RawMessage `json:"active"`
	Location jsonv1.RawMessage `json:"location"`
	Fields   acfFieldsArray    `json:"fields"`
}

// Location checks need to distinguish a field group from arbitrary JSON. The
// fields array can occupy nearly the whole export, so check its shape without
// allocating or indexing the field definitions.
type acfFieldsArray bool

func (present *acfFieldsArray) UnmarshalJSONFrom(decoder *jsontext.Decoder) error {
	*present = decoder.PeekKind() == '['
	return decoder.SkipValue()
}

func acfGroupDisabled(active jsonv1.RawMessage) bool {
	switch string(bytes.TrimSpace(active)) {
	case "false", "0", `"0"`:
		return true
	default:
		return false
	}
}

func hasACFLocationRules(location jsonv1.RawMessage) bool {
	var alternatives []jsonv1.RawMessage
	if json.Unmarshal(location, &alternatives) != nil {
		return false
	}
	for _, alternative := range alternatives {
		var rules []jsonv1.RawMessage
		if json.Unmarshal(alternative, &rules) == nil && len(rules) > 0 {
			return true
		}
	}
	return false
}

func evaluateACFGroupLocation(group acfLocationGroupInput, context ACFLocationContext) (status, reason string) {
	if acfGroupDisabled(group.Active) {
		return acfLocationExcluded, "group_disabled"
	}
	switch string(bytes.TrimSpace(group.Active)) {
	case "", "true", "1", `"1"`:
	default:
		return acfLocationNeedsReview, "active_malformed"
	}
	location := bytes.TrimSpace(group.Location)
	if len(location) == 0 {
		return acfLocationNeedsReview, "location_unconfigured"
	}
	var alternatives []jsonv1.RawMessage
	if location[0] != '[' || json.Unmarshal(location, &alternatives) != nil {
		return acfLocationNeedsReview, "location_malformed"
	}
	if len(alternatives) == 0 {
		return acfLocationNeedsReview, "location_unconfigured"
	}
	var reviewReason string
	for _, alternative := range alternatives {
		status, reason := evaluateACFLocationAlternative(alternative, context)
		// One satisfied alternative is enough even if another needs review.
		if status == acfLocationMatched {
			return acfLocationMatched, "location_matched"
		}
		if status == acfLocationNeedsReview && reviewReason == "" {
			reviewReason = reason
		}
	}
	if reviewReason != "" {
		return acfLocationNeedsReview, reviewReason
	}
	return acfLocationExcluded, "location_excluded"
}

func evaluateACFLocationAlternative(alternative jsonv1.RawMessage, context ACFLocationContext) (status, reason string) {
	var rules []jsonv1.RawMessage
	if json.Unmarshal(alternative, &rules) != nil || len(rules) == 0 {
		return acfLocationNeedsReview, "location_malformed"
	}
	var reviewReason string
	for _, rule := range rules {
		status, reason := evaluateACFLocationRule(rule, context)
		// One failed rule rules out the alternative even if another needs review.
		if status == acfLocationExcluded {
			return acfLocationExcluded, ""
		}
		if status == acfLocationNeedsReview && reviewReason == "" {
			reviewReason = reason
		}
	}
	if reviewReason != "" {
		return acfLocationNeedsReview, reviewReason
	}
	return acfLocationMatched, ""
}

func evaluateACFLocationRule(raw jsonv1.RawMessage, context ACFLocationContext) (status, reason string) {
	var rule struct {
		Param    string `json:"param"`
		Operator string `json:"operator"`
		Value    string `json:"value"`
	}
	if json.Unmarshal(raw, &rule) != nil || rule.Param == "" || rule.Operator == "" || rule.Value == "" {
		return acfLocationNeedsReview, "location_malformed"
	}
	if rule.Operator != "==" && rule.Operator != "!=" {
		return acfLocationNeedsReview, "unsupported_rule"
	}
	var value string
	switch rule.Param {
	case "post_type":
		value = context.PostType
	case "post_template":
		if context.PostType == "" {
			return acfLocationNeedsReview, "context_missing"
		}
		if context.NoPostTemplates {
			return acfLocationExcluded, ""
		}
		value = context.PostTemplate
	default:
		return acfLocationNeedsReview, "unsupported_rule"
	}
	if value == "" {
		return acfLocationNeedsReview, "context_missing"
	}
	matches := value == rule.Value || rule.Value == "all"
	if rule.Operator == "!=" {
		matches = !matches
	}
	if matches {
		return acfLocationMatched, ""
	}
	return acfLocationExcluded, ""
}
