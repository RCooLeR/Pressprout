package importer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// These errors let an offline loader report a per-attachment failure while
// allowing storage, I/O and cancellation errors to stop the run.
var (
	ErrOfflineAttachmentMissing          = errors.New("offline attachment file is missing")
	ErrOfflineAttachmentRejected         = errors.New("offline attachment file was rejected")
	ErrOfflineAttachmentSize       error = offlineAttachmentRejection("offline attachment file size is outside the supported range")
	ErrOfflineAttachmentName       error = offlineAttachmentRejection("offline attachment file name is invalid")
	ErrOfflineAttachmentNotRegular error = offlineAttachmentRejection("offline attachment is not a regular file")
	ErrOfflineAttachmentUnsafePath error = offlineAttachmentRejection("offline attachment path is outside the uploads directory or is inaccessible")
)

type offlineAttachmentRejection string

func (r offlineAttachmentRejection) Error() string { return string(r) }

func (r offlineAttachmentRejection) Is(target error) bool {
	return target == ErrOfflineAttachmentRejected
}

func offlineAttachmentFailure(err error) (outcome, reason string) {
	switch {
	case errors.Is(err, ErrOfflineAttachmentMissing):
		return "missing", ErrOfflineAttachmentMissing.Error()
	case errors.Is(err, storage.ErrConflict):
		return "conflict", "attachment was changed since the previous import"
	}
	for _, rejected := range []error{ErrOfflineAttachmentSize, ErrOfflineAttachmentName, ErrOfflineAttachmentNotRegular,
		ErrOfflineAttachmentUnsafePath, ErrOfflineAttachmentRejected} {
		if errors.Is(err, rejected) {
			return "rejected", rejected.Error()
		}
	}
	return "", ""
}

type AttachmentReport struct {
	Outcomes       map[string]int     `json:"outcomes"`
	Details        []AttachmentResult `json:"details"`
	OmittedDetails int                `json:"omitted_details"`

	successDetails []int
}

type AttachmentResult struct {
	ExternalID int64      `json:"external_id"`
	Outcome    string     `json:"outcome"`
	Reason     string     `json:"reason,omitempty"`
	VersionID  *uuid.UUID `json:"version_id,omitempty"`
}

func (r *AttachmentReport) record(result AttachmentResult) {
	r.Outcomes[result.Outcome]++
	needsReview := result.Outcome == "missing" || result.Outcome == "rejected" || result.Outcome == "conflict"
	if len(r.Details) < maxReportDetails {
		if !needsReview {
			r.successDetails = append(r.successDetails, len(r.Details))
		}
		r.Details = append(r.Details, result)
		return
	}
	r.OmittedDetails++
	if needsReview && len(r.successDetails) > 0 {
		last := len(r.successDetails) - 1
		// Evict the latest success. Append the failure in arrival order
		// and compact the discarded slots once when returning the report.
		r.Details[r.successDetails[last]] = AttachmentResult{}
		r.successDetails = r.successDetails[:last]
		r.Details = append(r.Details, result)
	}
}

func (r *AttachmentReport) finalizeDetails() {
	if len(r.Details) > maxReportDetails {
		r.Details = slices.DeleteFunc(r.Details, func(item AttachmentResult) bool { return item.Outcome == "" })
	}
	r.successDetails = nil
}

func offlineAttachmentPath(item sourceItem) (string, string) {
	var name string
	found := false
	for _, meta := range item.Meta {
		if meta.Key != "_wp_attached_file" {
			continue
		}
		if found {
			return "", "attachment contains repeated _wp_attached_file metadata"
		}
		name, found = meta.Value, true
	}
	if !found {
		return "", "attachment has no _wp_attached_file metadata"
	}
	if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\:") ||
		strings.ContainsFunc(name, unicode.IsControl) {
		return "", "_wp_attached_file must be a nonempty uploads-relative slash path"
	}
	for part := range strings.SplitSeq(name, "/") {
		if len(part) > 255 {
			return "", ErrOfflineAttachmentName.Error()
		}
	}
	return name, ""
}

func (run *wordpressRun) applyAttachments(ctx context.Context, input io.ReadSeeker) error {
	for _, id := range run.index.attachmentOrder {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := run.applyAttachment(ctx, input, id); err != nil {
			return err
		}
	}
	return nil
}

func (run *wordpressRun) applyAttachment(ctx context.Context, input io.ReadSeeker, id int64) error {
	idText := strconv.FormatInt(id, 10)
	report := run.report.Attachments
	if mapped, ok := run.attachments[idText]; ok {
		report.record(AttachmentResult{ExternalID: id, Outcome: "mapped", VersionID: &mapped.version})
		return nil
	}
	item, err := run.index.read(input, id)
	if err != nil {
		return fmt.Errorf("read WXR attachment %d: %w", id, err)
	}
	name, reason := offlineAttachmentPath(item)
	if reason != "" {
		report.record(AttachmentResult{ExternalID: id, Outcome: "rejected", Reason: reason})
		return nil
	}
	version, added, err := run.opts.ImportAttachment(ctx, id, name)
	result := AttachmentResult{ExternalID: id}
	if err != nil {
		result.Outcome, result.Reason = offlineAttachmentFailure(err)
		if result.Outcome == "" {
			return fmt.Errorf("import WXR attachment %d: %w", id, err)
		}
	} else if version.ID == uuid.Nil {
		return fmt.Errorf("import WXR attachment %d: target returned an empty version ID", id)
	} else {
		result.Outcome, result.VersionID = "unchanged", &version.ID
		if added {
			result.Outcome = "imported"
		}
		run.attachments[idText] = verifiedAttachment{version: version.ID, image: storage.IsEditorialImage(version.ContentType)}
	}
	report.record(result)
	return nil
}
