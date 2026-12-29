package importer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"

	"github.com/google/uuid"
)

// ACFScreenInventory counts WXR records of one scoped source post type.
// An excluded record with an approved path contributes to both counts.
type ACFScreenInventory struct {
	Matched               int     `json:"matched"`
	Excluded              int     `json:"excluded"`
	InvalidTemplate       int     `json:"invalid_template"`
	ExcludedApprovedPaths int     `json:"excluded_approved_paths"`
	ReviewIDExamples      []int64 `json:"review_id_examples,omitempty"`
	// MatchedByType includes zeroes so an operator can see a configured
	// destination that received no records in this export.
	MatchedByType map[uuid.UUID]int `json:"matched_by_type,omitempty"`
}

func (screen *ACFScreenInventory) observe(id int64, matched bool, err error, approvedPath string, destination uuid.UUID) {
	if screen == nil {
		return
	}
	switch {
	case err != nil:
		screen.InvalidTemplate++
	case matched:
		screen.Matched++
		if screen.MatchedByType != nil {
			screen.MatchedByType[destination]++
		}
		return
	default:
		screen.Excluded++
		if approvedPath == "" {
			return
		}
		screen.ExcludedApprovedPaths++
	}
	// Keep complete counts for large exports and limit identifying examples
	// to a handful of numeric WXR IDs an operator can look up locally.
	if len(screen.ReviewIDExamples) < 20 {
		screen.ReviewIDExamples = append(screen.ReviewIDExamples, id)
	}
}

// InspectWithUploads inventories an offline export and optionally checks each
// attachment's uploads-relative path. The checker may return typed attachment
// errors or fs.ErrNotExist. Cancellation stops the scan. A nil checker produces
// the same receipt as Inspect.
func InspectWithUploads(wxr, acf io.Reader, check func(relativePath string) error) (Inventory, error) {
	return InspectWordPress(wxr, acf, check, "")
}

// InspectWordPress previews the same per-item SEO conversion used by Apply,
// including publication holds, without requiring a destination database.
func InspectWordPress(wxr, acf io.Reader, check func(string) error, seoProvider string) (Inventory, error) {
	return InspectWordPressWithOptions(wxr, acf, check, Options{SEOProvider: seoProvider})
}

// InspectWordPressWithOptions previews the SEOProvider and ConvertLists
// options without requiring a destination database.
func InspectWordPressWithOptions(wxr, acf io.Reader, check func(string) error, opts Options) (Inventory, error) {
	return InspectWordPressWithMapping(wxr, acf, check, opts, Mapping{})
}

// InspectWordPressWithMapping evaluates source-side conditions in one WXR
// pass. Only Apply can check previous imports and destination state.
func InspectWordPressWithMapping(wxr, acf io.Reader, check func(string) error, opts Options, mapping Mapping) (Inventory, error) {
	info := newInventory()
	if err := validateMappingRoutes(mapping); err != nil {
		return info, err
	}
	if err := opts.applyMappingOptions(mapping); err != nil {
		return info, err
	}
	if err := info.selectSEOProvider(opts.SEOProvider); err != nil {
		return info, err
	}
	if _, err := loadImportACF(acf, mapping, &info); err != nil {
		return info, err
	}
	if check != nil {
		report := &AttachmentReport{Outcomes: make(map[string]int), Details: make([]AttachmentResult, 0)}
		defer report.finalizeDetails()
		info.Uploads = report
	}
	visit := func(id int64, item sourceItem) error {
		if screen := info.ACFScreens[item.Type]; screen != nil {
			_, target, matches, err := mapping.selectRoute(item)
			screen.observe(id, matches, err, mapping.Items[strconv.FormatInt(id, 10)].PublishPath, target.TypeID)
		}
		if opts.ConvertLists && articleType(item.Type) {
			var lists listConversion
			convertBlocks(uuid.Nil, item.Body, nil, &lists)
			lists.record(&info)
		}
		if check != nil && item.Type == "attachment" {
			result, err := inspectOfflineAttachment(id, item, check)
			if err != nil {
				return err
			}
			info.Uploads.record(result)
		}
		return nil
	}
	if err := scanWXRWithLimit(wxr, &info, visit, info.recordDuplicatePostID, nil, nil, false, opts.MaxWXRBytes); err != nil {
		return info, err
	}
	var err error
	if duplicates := info.Unsupported["duplicate_post_ids"]; duplicates > 0 {
		err = fmt.Errorf("%w: %d repeated records", ErrDuplicatePostIDs, duplicates)
	}
	for _, screen := range info.ACFScreens {
		if screen.InvalidTemplate > 0 || screen.ExcludedApprovedPaths > 0 {
			return info, errors.Join(err, ErrUnreconciled)
		}
	}
	if info.Uploads != nil && info.Uploads.Outcomes["missing"]+info.Uploads.Outcomes["rejected"] > 0 {
		return info, errors.Join(err, ErrUnreconciled)
	}
	return info, err
}

func (opts *Options) applyMappingOptions(mapping Mapping) error {
	opts.ConvertLists = opts.ConvertLists || mapping.ConvertLists
	if opts.SEOProvider == "" {
		opts.SEOProvider = mapping.SEOProvider
	} else if mapping.SEOProvider != "" && mapping.SEOProvider != opts.SEOProvider {
		return errors.New("SEO provider differs between the mapping and --seo-provider")
	}
	return nil
}

func inspectOfflineAttachment(id int64, item sourceItem, check func(string) error) (AttachmentResult, error) {
	result := AttachmentResult{ExternalID: id}
	name, reason := offlineAttachmentPath(item)
	if reason != "" {
		result.Outcome, result.Reason = "rejected", reason
		return result, nil
	}
	err := check(name)
	switch {
	case err == nil:
		result.Outcome = "available"
	case errors.Is(err, context.Canceled):
		return result, context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return result, context.DeadlineExceeded
	default:
		if errors.Is(err, fs.ErrNotExist) {
			err = ErrOfflineAttachmentMissing
		}
		result.Outcome, result.Reason = offlineAttachmentFailure(err)
		if result.Outcome != "missing" && result.Outcome != "rejected" {
			return result, fmt.Errorf("check WXR attachment %d: %w", id, err)
		}
	}
	return result, nil
}
