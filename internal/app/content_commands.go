package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type contentReceipt struct {
	PublicationEventID uuid.UUID `json:"publication_event_id,omitzero"`
	ContentID          uuid.UUID `json:"content_id"`
	Revision           int64     `json:"revision,omitempty"`
	Version            int64     `json:"version"`
	Generation         int64     `json:"generation,omitempty"`
}

type trashReceipt struct {
	storage.ContentStatus
	PublicationEventID uuid.UUID `json:"publication_event_id,omitzero"`
}

type createDraftContentInput struct {
	storage.CreateDraftInput
	FeaturedImage content.FeaturedImageInput `json:"featured_image_version_id"`
}

type saveDraftContentInput struct {
	storage.SaveDraftInput
	FeaturedImage content.FeaturedImageInput `json:"featured_image_version_id"`
}

func contentCommand(output io.Writer) *cli.Command {
	return &cli.Command{
		Name:  "content",
		Usage: "Create, edit, publish, withdraw or trash content",
		Commands: []*cli.Command{
			contentACFBodyCommand(output),
			contentConvertHTMLCommand(output),
			contentPackageCommand(output),
			forModule(builtinmodules.Syndication, contentSyndicationCommand(output)),
			contentStatusCommand(output),
			contentReindexUsageCommand(output),
			contentSubcommand("prune-revisions", "Preview obsolete drafts or confirm the exact revisions to remove", output,
				func(ctx context.Context, store *storage.Store, in storage.PruneRevisionsInput) (storage.RevisionPrune, error) {
					return store.PruneRevisions(ctx, in)
				}, nil),
			contentPruneRevisionsSiteCommand(output),
			contentRepublishSchemaCommand(output),
			contentEnableSectionsCommand(output),
			contentSubcommand("create", "Create the first draft revision", output,
				func(ctx context.Context, store *storage.Store, in createDraftContentInput) (contentReceipt, error) {
					in.FeaturedImageVersionID = in.FeaturedImage.VersionID
					draft, err := store.CreateDraft(ctx, in.CreateDraftInput)
					return contentReceipt{ContentID: draft.ContentID, Revision: draft.Revision, Version: draft.Version}, err
				}, func(in *createDraftContentInput, layout string) { in.LayoutKey = layout }),
			contentSubcommand("transfer-owner", "Transfer an article to another site editor", output,
				func(ctx context.Context, store *storage.Store, in storage.TransferOwnerInput) (contentReceipt, error) {
					err := store.TransferOwner(ctx, in)
					return contentReceipt{ContentID: in.ContentID, Version: in.ExpectedVersion + 1}, err
				}, nil),
			contentSubcommand("save", "Save a new draft revision", output,
				func(ctx context.Context, store *storage.Store, in saveDraftContentInput) (contentReceipt, error) {
					in.FeaturedImageVersionID = in.FeaturedImage.VersionID
					draft, err := store.SaveDraft(ctx, in.SaveDraftInput)
					return contentReceipt{ContentID: draft.ContentID, Revision: draft.Revision, Version: draft.Version}, err
				}, func(in *saveDraftContentInput, layout string) { in.LayoutKey = &layout }),
			contentSubcommand("publish", "Publish a selected revision", output,
				func(ctx context.Context, store *storage.Store, in storage.PublishInput) (contentReceipt, error) {
					item, eventID, err := store.PublishWithEvent(ctx, in)
					if err != nil {
						return contentReceipt{}, err
					}
					return contentReceipt{ContentID: item.ContentID, Revision: item.Revision, Version: in.ExpectedVersion + 1, Generation: item.Generation, PublicationEventID: eventID}, nil
				}, nil),
			contentSubcommand("unpublish", "Withdraw the current publication", output,
				func(ctx context.Context, store *storage.Store, in storage.PublicationChange) (contentReceipt, error) {
					eventID, err := store.UnpublishWithEvent(ctx, in)
					if err != nil {
						return contentReceipt{}, err
					}
					return contentReceipt{ContentID: in.ContentID, Version: in.ExpectedVersion + 1, PublicationEventID: eventID}, nil
				}, nil),
			contentSubcommand("trash", "Move content to trash", output,
				func(ctx context.Context, store *storage.Store, in storage.PublicationChange) (trashReceipt, error) {
					status, eventID, err := store.TrashWithEvent(ctx, in)
					return trashReceipt{ContentStatus: status, PublicationEventID: eventID}, err
				}, nil),
			contentSubcommand("restore-trash", "Return trashed content to drafts", output,
				func(ctx context.Context, store *storage.Store, in storage.PublicationChange) (storage.ContentStatus, error) {
					return store.RestoreTrash(ctx, in)
				}, nil),
			contentSubcommand("purge", "Delete trashed content permanently, keeping only a purge record", output,
				func(ctx context.Context, store *storage.Store, in storage.PurgeContentInput) (storage.ContentPurge, error) {
					return store.PurgeTrashedContent(ctx, in)
				}, nil),
		},
	}
}

func contentEnableSectionsCommand(output io.Writer) *cli.Command {
	return &cli.Command{
		Name:  "enable-sections",
		Usage: "Provision the reusable section content type for a site",
		Flags: []cli.Flag{&cli.StringFlag{Name: "site-id", Required: true, Usage: "Site UUID"}},
		Action: func(ctx context.Context, c *cli.Command) error {
			site, err := uuid.Parse(c.String("site-id"))
			if err != nil || site == uuid.Nil || c.NArg() != 0 {
				return errors.New("content enable-sections requires a valid --site-id")
			}
			store, err := openContentStore(ctx, c)
			if err != nil {
				return err
			}
			defer store.Close()
			if err := store.EnableReusableSections(ctx, site); err != nil {
				return err
			}
			return json.NewEncoder(output).Encode(map[string]any{"type_id": storage.SectionTypeID(site)})
		},
	}
}

func contentReindexUsageCommand(output io.Writer) *cli.Command {
	return &cli.Command{
		Name:  "reindex-usage",
		Usage: "Resume rebuilding reference usage for a migrated site",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "site-id", Required: true, Usage: "Site UUID"},
			&cli.BoolFlag{Name: "restart", Usage: "Rebuild all existing revisions from the beginning"},
			&cli.IntFlag{Name: "max-batches", Usage: "Stop after this positive number of committed batches and report progress"},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			site, err := uuid.Parse(c.String("site-id"))
			if err != nil || site == uuid.Nil || c.NArg() != 0 {
				return errors.New("content reindex-usage requires a valid --site-id")
			}
			limit := c.Int("max-batches")
			if c.IsSet("max-batches") && limit < 1 {
				return errors.New("content reindex-usage requires a positive --max-batches")
			}
			store, err := openContentStore(ctx, c)
			if err != nil {
				return err
			}
			defer store.Close()
			if c.Bool("restart") {
				if err := store.RestartReferenceUsageRebuild(ctx, site); err != nil {
					return err
				}
			}
			processed := 0
			for batch := 1; ; batch++ {
				count, ready, err := store.ReindexReferenceUsageBatch(ctx, site)
				if err != nil {
					return err
				}
				processed += count
				if ready || (limit > 0 && batch == limit) {
					return json.NewEncoder(output).Encode(map[string]any{"ready": ready, "revisions_processed": processed})
				}
			}
		},
	}
}

func contentStatusCommand(output io.Writer) *cli.Command {
	return &cli.Command{
		Name:  "status",
		Usage: "Print current draft, publication and version details as JSON",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "site-id", Required: true, Usage: "Site UUID"},
			&cli.StringFlag{Name: "content-id", Required: true, Usage: "Content UUID"},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.NArg() != 0 {
				return errors.New("content status accepts --site-id and --content-id")
			}
			siteID, err := uuid.Parse(c.String("site-id"))
			if err != nil || siteID == uuid.Nil {
				return errors.New("site-id must be a nonzero UUID")
			}
			contentID, err := uuid.Parse(c.String("content-id"))
			if err != nil || contentID == uuid.Nil {
				return errors.New("content-id must be a nonzero UUID")
			}
			store, err := openContentStore(ctx, c)
			if err != nil {
				return err
			}
			defer store.Close()
			status, err := store.ContentStatus(ctx, siteID, contentID)
			if err != nil {
				return err
			}
			return json.NewEncoder(output).Encode(status)
		},
	}
}

func contentSubcommand[Input, Receipt any](name, usage string, output io.Writer, apply func(context.Context, *storage.Store, Input) (Receipt, error), setLayout func(*Input, string)) *cli.Command {
	flags := []cli.Flag{&cli.StringFlag{Name: "file", Required: true, Usage: "Content input in JSON"}}
	if setLayout != nil {
		flags = append(flags, &cli.StringFlag{Name: "layout", Usage: "Override layout_key in the file. Use an empty string for the theme default"})
	}
	return &cli.Command{
		Name:  name,
		Usage: usage,
		Flags: flags,
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.NArg() != 0 {
				return errors.New("content commands accept input through --file")
			}
			in, err := readContentInput[Input](c.String("file"))
			if err != nil {
				return err
			}
			if setLayout != nil && c.IsSet("layout") {
				layout := c.String("layout")
				// Trusted operators can stage an assignment before activating a
				// theme that declares it. Storage applies the same key grammar.
				if layout != "" && !content.ValidLayoutKey(layout) {
					return errors.New("layout must be a lowercase layout key of up to 64 characters")
				}
				setLayout(&in, layout)
			}
			store, err := openContentStore(ctx, c)
			if err != nil {
				return err
			}
			defer store.Close()
			receipt, err := apply(ctx, store, in)
			if err != nil {
				return err
			}
			return json.NewEncoder(output).Encode(receipt)
		},
	}
}

func openContentStore(ctx context.Context, c *cli.Command) (*storage.Store, error) {
	store, err := openCommandStore(ctx, c)
	if err != nil {
		return nil, err
	}
	if err := store.CheckSchema(ctx); err != nil {
		store.Close()
		return nil, err
	}
	if err := store.UseModuleRegistry(commandRegistry(c)); err != nil {
		store.Close()
		return nil, err
	}
	return store, nil
}

func readContentInput[Input any](path string) (Input, error) {
	var zero Input
	file, err := os.Open(path)
	if err != nil {
		return zero, fmt.Errorf("open content input: %w", err)
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	var input *Input
	if err := decoder.Decode(&input); err != nil {
		return zero, fmt.Errorf("read content input: %w", err)
	}
	if input == nil || decoder.Decode(&struct{}{}) != io.EOF {
		return zero, errors.New("content input must contain one JSON object")
	}
	return *input, nil
}
