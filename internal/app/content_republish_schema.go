package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func contentRepublishSchemaCommand(output io.Writer) *cli.Command {
	return &cli.Command{
		Name:  "republish-schema",
		Usage: "Safely re-save and republish live items of a content type onto its active schema version (skips items with unpublished draft changes)",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "site-id", Required: true, Usage: "Site UUID"},
			&cli.StringFlag{Name: "type-id", Required: true, Usage: "Content type UUID"},
			&cli.StringFlag{Name: "actor-id", Usage: "UUID of the operator recording the republished revisions (required unless --dry-run)"},
			&cli.BoolFlag{Name: "dry-run", Usage: "Count outdated, eligible, and skipped items without writing"},
			&cli.BoolFlag{Name: "preserve-updated-at", Usage: "Keep each published item's existing updated_at timestamp instead of bumping dateModified"},
			&cli.IntFlag{Name: "limit", Usage: "Optional positive cap on the number of outdated items examined"},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.NArg() != 0 {
				return errors.New("content republish-schema accepts flags only")
			}
			siteID, err := scheduleUUID(c, "site-id")
			if err != nil {
				return err
			}
			typeID, err := scheduleUUID(c, "type-id")
			if err != nil {
				return err
			}
			dryRun := c.Bool("dry-run")
			var actorID uuid.UUID
			if c.IsSet("actor-id") {
				actorID, err = scheduleUUID(c, "actor-id")
				if err != nil {
					return err
				}
			} else if !dryRun {
				return errors.New("actor-id is required unless --dry-run is set")
			}
			limit := c.Int("limit")
			if c.IsSet("limit") && limit < 1 {
				return errors.New("limit must be positive")
			}
			store, err := openContentStore(ctx, c)
			if err != nil {
				return err
			}
			defer store.Close()
			result, err := store.RepublishOutdatedSchema(ctx, storage.RepublishSchemaInput{
				SiteID:            siteID,
				TypeID:            typeID,
				ActorID:           actorID,
				DryRun:            dryRun,
				PreserveUpdatedAt: c.Bool("preserve-updated-at"),
				Limit:             limit,
			})
			if err != nil {
				return err
			}
			return json.NewEncoder(output).Encode(result)
		},
	}
}

func contentPruneRevisionsSiteCommand(output io.Writer) *cli.Command {
	return &cli.Command{
		Name:  "prune-revisions-site",
		Usage: "Apply the site's configured revision retention policy across all articles",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "site-id", Required: true, Usage: "Site UUID"},
			&cli.BoolFlag{Name: "dry-run", Usage: "Preview eligible and protected revisions without deleting"},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.NArg() != 0 {
				return errors.New("content prune-revisions-site accepts --site-id and optional --dry-run")
			}
			siteID, err := scheduleUUID(c, "site-id")
			if err != nil {
				return err
			}
			dryRun := c.Bool("dry-run")
			store, err := openContentStore(ctx, c)
			if err != nil {
				return err
			}
			defer store.Close()
			var total storage.SiteRevisionPruneSummary
			for {
				more, batch, err := store.PruneSiteRevisions(ctx, siteID, dryRun)
				if err != nil {
					return err
				}
				total.KeepLatest = batch.KeepLatest
				total.KeepDays = batch.KeepDays
				total.ArticlesScanned += batch.ArticlesScanned
				total.ArticlesPruned += batch.ArticlesPruned
				total.RevisionsEligible += batch.RevisionsEligible
				total.RevisionsRemoved += batch.RevisionsRemoved
				if len(batch.Protected) > 0 {
					if total.Protected == nil {
						total.Protected = map[string]int{}
					}
					for reason, count := range batch.Protected {
						total.Protected[reason] += count
					}
				}
				if dryRun || !more {
					break
				}
			}
			return json.NewEncoder(output).Encode(total)
		},
	}
}
