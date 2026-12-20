// Package schedulemetadata is a custom host example for regional electricity
// schedules. Only the host knows which published editions share a schedule.
package schedulemetadata

import (
	"context"
	"fmt"
	"time"
	_ "time/tzdata" // Supply Europe/Kyiv in minimal host images.

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/pkg/host/metadata"
)

// Schedule is one committed snapshot. The importer advances Version and
// ChangedAt together only when the public schedule changes.
type Schedule struct {
	Version   string
	ChangedAt time.Time
}

// Hooks maps published content IDs to stable regional keys. Keep regions
// immutable and read the latest committed snapshot from a shared source.
func Hooks(regions map[uuid.UUID]string, latest func(context.Context, string) (Schedule, error)) (metadata.Hooks, error) {
	kyiv, err := time.LoadLocation("Europe/Kyiv")
	if err != nil {
		return metadata.Hooks{}, err
	}
	return metadata.Hooks{
		Page: func(ctx context.Context, page metadata.Page) (metadata.Overrides, error) {
			region, ok := regions[page.ContentID]
			if !ok {
				return metadata.Overrides{}, nil
			}
			today := page.RenderedAt.In(kyiv)
			var description string
			switch page.Locale {
			case "uk":
				description = fmt.Sprintf("%s. Графік відключень електроенергії на %s.", page.Title, today.Format("02.01.2006"))
			case "en":
				description = fmt.Sprintf("%s electricity outage schedule for %s.", page.Title, today.Format("2 January 2006"))
			default:
				return metadata.Overrides{}, nil
			}
			schedule, err := latest(ctx, region)
			if err != nil {
				return metadata.Overrides{}, err
			}
			year, month, day := today.Date()
			return metadata.Overrides{
				Description: &description, OpenGraphDescription: &description,
				TwitterDescription: &description, WebPageDescription: &description,
				WebPageDateModified: schedule.ChangedAt,
				ExpiresAt:           time.Date(year, month, day+1, 0, 0, 0, 0, kyiv),
				Dependencies:        []metadata.Dependency{{Key: region, Version: schedule.Version}},
			}, nil
		},
		Version: func(ctx context.Context, region string) (string, error) {
			schedule, err := latest(ctx, region)
			return schedule.Version, err
		},
		SitemapLastModified: func(ctx context.Context, page metadata.Identity) (time.Time, error) {
			region, ok := regions[page.ContentID]
			if !ok {
				return time.Time{}, nil
			}
			schedule, err := latest(ctx, region)
			return schedule.ChangedAt, err
		},
	}, nil
}
