package downloads

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// RebuildRenditionsOptions controls regenerating approved public image
// renditions from their immutable private originals.
type RebuildRenditionsOptions struct {
	// SiteID limits rebuilding to one site. When uuid.Nil, every site with
	// approved renditions is inspected.
	SiteID uuid.UUID
	// Format selects which approved renditions to re-evaluate: "webp" (default)
	// re-evaluates existing WebP renditions; "all" re-evaluates all raster
	// renditions (JPEG and WebP). SVG renditions are skipped.
	Format string
	// Apply writes updated renditions and releases superseded blobs for media
	// prune. When false, the command runs as a read-only dry run.
	Apply bool
}

// RebuildRenditionsReport summarizes one dry run or applied rendition rebuild.
type RebuildRenditionsReport struct {
	SiteID          uuid.UUID `json:"site_id,omitzero"`
	Format          string    `json:"format"`
	Applied         bool      `json:"applied"`
	Checked         int       `json:"checked"`
	Updated         int       `json:"updated"`
	Unchanged       int       `json:"unchanged"`
	ConvertedToJPEG int       `json:"converted_to_jpeg"`
	KeptWebP        int       `json:"kept_webp"`
	BytesBefore     int64     `json:"bytes_before"`
	BytesAfter      int64     `json:"bytes_after"`
	SavedBytes      int64     `json:"saved_bytes"`
	// Skipped counts renditions that were withdrawn or approved anew during the run.
	Skipped int `json:"skipped"`
	// Failed lists the versions whose original could not be read or decoded.
	// Their renditions stay as they were.
	Failed []uuid.UUID `json:"failed,omitempty"`
}

// RebuildRenditions re-renders approved featured and inline raster renditions
// under the current encoding policy. With Apply, each changed rendition replaces
// its approved row in a transaction of its own and releases the old bytes for
// media prune, so a stopped run continues where it ended. An original that
// cannot be read does not stop the others; the run then ends with an error.
func RebuildRenditions(ctx context.Context, dir string, store *storage.Store, opts RebuildRenditionsOptions) (RebuildRenditionsReport, error) {
	format := opts.Format
	if format == "" {
		format = "webp"
	}
	var filterMediaType string
	switch format {
	case "webp":
		filterMediaType = content.WebPRendition
	case "all":
	default:
		return RebuildRenditionsReport{}, storage.ErrInvalid
	}
	report := RebuildRenditionsReport{SiteID: opts.SiteID, Format: format, Applied: opts.Apply}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return report, err
	}
	defer root.Close()

	sites := []uuid.UUID{opts.SiteID}
	if opts.SiteID == uuid.Nil {
		if sites, err = store.RenditionSiteIDs(ctx); err != nil {
			return report, err
		}
	}
	for _, siteID := range sites {
		// A version approved for both placements is rendered once. Only its
		// description stays in memory, never its bytes; nil marks a failure.
		made := map[uuid.UUID]*storage.FeaturedRendition{}
		for _, placement := range []struct {
			name    string
			replace func(context.Context, uuid.UUID, uuid.UUID, string, storage.FeaturedRendition) error
		}{{"featured", store.ReplaceFeaturedRendition}, {"inline", store.ReplaceInlineRendition}} {
			var after uuid.UUID
			for {
				page, err := store.ApprovedRenditionsPage(ctx, siteID, placement.name, filterMediaType, after, 100)
				if err != nil {
					return report, err
				}
				if len(page) == 0 {
					break
				}
				for _, rec := range page {
					after = rec.VersionID
					if rec.Rendition.MediaType == content.SVGRendition {
						continue
					}
					rendition, known := made[rec.VersionID]
					if !known {
						rendition, err = remakeRendition(ctx, root, store, siteID, rec, opts.Apply)
						if errors.Is(err, storage.ErrNotFound) {
							report.Skipped++
							continue
						}
						if ctx.Err() != nil {
							return report, ctx.Err()
						}
						if err != nil {
							report.Failed = append(report.Failed, rec.VersionID)
						}
						made[rec.VersionID] = rendition
					}
					report.Checked++
					if rendition == nil {
						continue
					}
					report.BytesBefore += rec.Rendition.Size
					report.BytesAfter += rendition.Size
					if rendition.MediaType == content.WebPRendition {
						report.KeptWebP++
					}
					if *rendition == rec.Rendition {
						report.Unchanged++
						continue
					}
					if opts.Apply {
						err := placement.replace(ctx, siteID, rec.VersionID, rec.Rendition.Checksum, *rendition)
						if errors.Is(err, storage.ErrConflict) || errors.Is(err, storage.ErrNotFound) {
							report.Skipped++
							continue
						}
						if err != nil {
							return report, err
						}
					}
					report.Updated++
					if rec.Rendition.MediaType == content.WebPRendition && rendition.MediaType == content.JPEGRendition {
						report.ConvertedToJPEG++
					}
				}
			}
		}
	}
	report.SavedBytes = report.BytesBefore - report.BytesAfter
	if len(report.Failed) > 0 {
		return report, fmt.Errorf("%d originals could not be read or decoded; their renditions are unchanged", len(report.Failed))
	}
	return report, nil
}

// remakeRendition renders the original of rec anew using the site's configured
// image limits. With stage it also stores the bytes, unless they are already approved.
func remakeRendition(ctx context.Context, root *os.Root, store *storage.Store, siteID uuid.UUID, rec storage.ApprovedRenditionRecord, stage bool) (*storage.FeaturedRendition, error) {
	source, err := store.FeaturedImageSource(ctx, siteID, rec.VersionID)
	if err != nil {
		return nil, err
	}
	limits := store.Limits()
	if saved, err := store.ReadLimitsSettings(ctx, siteID); err == nil && saved.Version > 0 {
		limits = saved
	}
	if err := admitImageDecodeWithLimit(ctx, source, MaxConfigurableFileBytes, true); err != nil {
		return nil, err
	}
	data, width, height, mediaType, err := func() ([]byte, int, int, string, error) {
		defer func() { <-featuredDecodes }()
		return privateImageRenditionWithLimits(ctx, root, source, limits.MaxImageEdgePx, limits.MaxImagePixels(), limits.ImageQuality)
	}()
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	rendition := &storage.FeaturedRendition{Checksum: hex.EncodeToString(sum[:]), Size: int64(len(data)), Width: width, Height: height, MediaType: mediaType}
	if stage && rendition.Checksum != rec.Rendition.Checksum {
		if _, err := stageBlobWithLimit(ctx, root, rendition.Checksum, bytes.NewReader(data), max(MaxFileBytes, limits.MaxUploadBytes())); err != nil {
			return nil, err
		}
	}
	return rendition, nil
}
