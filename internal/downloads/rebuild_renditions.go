package downloads

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/svgsanitize"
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
}

// RebuildRenditions re-renders approved featured and inline raster renditions
// under the current encoding policy. When Apply is true, changed renditions
// atomically replace their public_featured_media / public_inline_media rows
// and release the old rendition bytes for media prune.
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
		filterMediaType = ""
	default:
		return RebuildRenditionsReport{}, storage.ErrInvalid
	}
	report := RebuildRenditionsReport{
		SiteID:  opts.SiteID,
		Format:  format,
		Applied: opts.Apply,
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return report, err
	}
	defer root.Close()

	var sites []uuid.UUID
	if opts.SiteID != uuid.Nil {
		sites = []uuid.UUID{opts.SiteID}
	} else {
		sites, err = store.RenditionSiteIDs(ctx)
		if err != nil {
			return report, err
		}
	}

	type renderedAsset struct {
		rendition storage.FeaturedRendition
		data      []byte
		staged    bool
	}
	for _, siteID := range sites {
		// Cache decoded/rendered output per version within this site so versions
		// approved for both featured and inline placements are rendered once.
		cache := map[uuid.UUID]*renderedAsset{}
		for _, placement := range []string{"featured", "inline"} {
			var after uuid.UUID
			for {
				page, err := store.ApprovedRenditionsPage(ctx, siteID, placement, filterMediaType, after, 100)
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
					rendered, ok := cache[rec.VersionID]
					if !ok {
						source, err := store.FeaturedImageSource(ctx, siteID, rec.VersionID)
						if errors.Is(err, storage.ErrNotFound) {
							continue
						}
						if err != nil {
							return report, err
						}
						if source.ContentType == svgsanitize.MediaType {
							continue
						}
						if err := admitImageDecode(ctx, source, true); err != nil {
							return report, err
						}
						data, width, height, mediaType, renderErr := privateImageRendition(ctx, root, source, featuredMaxEdge)
						<-featuredDecodes
						if renderErr != nil {
							return report, renderErr
						}
						sum := sha256.Sum256(data)
						rendered = &renderedAsset{
							rendition: storage.FeaturedRendition{
								Checksum:  hex.EncodeToString(sum[:]),
								Size:      int64(len(data)),
								Width:     width,
								Height:    height,
								MediaType: mediaType,
							},
							data: data,
						}
						cache[rec.VersionID] = rendered
					}
					report.Checked++
					report.BytesBefore += rec.Rendition.Size
					report.BytesAfter += rendered.rendition.Size
					if rendered.rendition.MediaType == content.WebPRendition {
						report.KeptWebP++
					}
					changed := rendered.rendition.Checksum != rec.Rendition.Checksum ||
						rendered.rendition.MediaType != rec.Rendition.MediaType ||
						rendered.rendition.Size != rec.Rendition.Size ||
						rendered.rendition.Width != rec.Rendition.Width ||
						rendered.rendition.Height != rec.Rendition.Height
					if !changed {
						report.Unchanged++
						continue
					}
					report.Updated++
					if rec.Rendition.MediaType == content.WebPRendition && rendered.rendition.MediaType == content.JPEGRendition {
						report.ConvertedToJPEG++
					}
					if !opts.Apply {
						continue
					}
					if !rendered.staged {
						blob, err := stageBlob(ctx, root, rendered.rendition.Checksum, bytes.NewReader(rendered.data))
						if err != nil {
							return report, err
						}
						rendered.rendition.Checksum = blob.Checksum
						rendered.rendition.Size = blob.Size
						rendered.staged = true
					}
					r := rendered.rendition
					if placement == "featured" {
						err = store.SetFeaturedRendition(ctx, siteID, rec.VersionID, &r)
					} else {
						err = store.SetInlineRendition(ctx, siteID, rec.VersionID, &r)
					}
					if err != nil {
						return report, err
					}
				}
			}
		}
	}
	report.SavedBytes = report.BytesBefore - report.BytesAfter
	return report, nil
}
