package importer

import (
	"errors"
	"maps"
	"slices"
)

// SEOInventory counts WXR metadata rows and article records before destination
// mapping. Examples contain only source IDs and reason codes, never field values.
type SEOInventory struct {
	Provider          string         `json:"provider"`
	ConvertedMetadata int            `json:"converted_metadata"`
	ConvertedItems    int            `json:"converted_items"`
	BlockedItems      int            `json:"blocked_items"`
	Issues            map[string]int `json:"issues"`
	Examples          []SEOIssueItem `json:"examples,omitempty"`
	OmittedExamples   int            `json:"omitted_examples,omitempty"`
	advisorySlots     []int
	focusLocale       func(int64, sourceItem, string) string
}

type SEOIssueItem struct {
	ExternalID        int64    `json:"external_id"`
	Issues            []string `json:"issues"`
	BlocksPublication bool     `json:"blocks_publication,omitempty"`
}

func validateSEOProvider(provider string) error {
	switch provider {
	case "", "yoast", "rank-math":
		return nil
	default:
		return errors.New("SEO provider must be yoast or rank-math")
	}
}

func (info *Inventory) selectSEOProvider(provider string) error {
	if err := validateSEOProvider(provider); err != nil {
		return err
	}
	if provider != "" {
		info.SEO = &SEOInventory{Provider: provider, Issues: make(map[string]int)}
	}
	return nil
}

func (info *Inventory) recordSEO(id int64, conversion seoConversion) {
	report := info.SEO
	if conversion.Converted != 0 {
		report.ConvertedMetadata += conversion.Converted
		report.ConvertedItems++
		info.Unsupported["seo_metadata"] -= conversion.Converted
		if info.Unsupported["seo_metadata"] == 0 {
			delete(info.Unsupported, "seo_metadata")
		}
	}
	if conversion.BlockPublication {
		report.BlockedItems++
	}
	if len(conversion.Issues) == 0 {
		return
	}
	for key, count := range conversion.Issues {
		report.Issues[key] += count
	}
	slot := len(report.Examples)
	if slot == maxReportDetails {
		report.OmittedExamples++
		// On a large export, show an actionable late blocker in preference to
		// a previously sampled advisory. Keep both memory and insertion bounded.
		if !conversion.BlockPublication || len(report.advisorySlots) == 0 {
			return
		}
		last := len(report.advisorySlots) - 1
		slot = report.advisorySlots[last]
		report.advisorySlots = report.advisorySlots[:last]
	} else {
		if !conversion.BlockPublication {
			report.advisorySlots = append(report.advisorySlots, slot)
		}
		report.Examples = append(report.Examples, SEOIssueItem{})
	}
	report.Examples[slot] = SEOIssueItem{id, slices.Sorted(maps.Keys(conversion.Issues)), conversion.BlockPublication}
}
