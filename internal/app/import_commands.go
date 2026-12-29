package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func importCommand(output io.Writer) *cli.Command {
	return &cli.Command{Name: "import", Usage: "Inventory or materialize offline exports", Commands: []*cli.Command{{
		Name: "wordpress", Usage: "Import a WordPress WXR 1.2 export", Commands: []*cli.Command{
			acfLocationsCommand(output),
			acfSchemaCommand(output),
			wordpressMenusCommand(output),
			wordpressMenuCommand(output),
			wordpressRedirectCommand(output),
			wordpressDiscussionCommand(output),
			wordpressFeedsCommand(output),
			wordpressTermMapCommand(output),
			{Name: "acf-inventory", Usage: "Count field groups, layouts and field kinds in local ACF JSON", Flags: []cli.Flag{
				&cli.StringFlag{Name: "acf", Required: true, Usage: "Local ACF definitions JSON file"},
			}, Action: func(_ context.Context, c *cli.Command) error { return acfInventoryCommand(c, output) }},
			{Name: "inventory", Usage: "Inspect WXR and optional ACF Local JSON and uploads without writing", DisableSliceFlagSeparator: true, Flags: append(wordpressInputFlags(),
				wordPressMappingFlag(false)),
				Action: func(ctx context.Context, c *cli.Command) error { return inventoryWordPressImport(ctx, c, output) }},
			{Name: "apply", Usage: "Resume materializing mapped drafts and explicitly approved publications", DisableSliceFlagSeparator: true,
				Flags: append(wordpressInputFlags(),
					wordPressMappingFlag(true),
					privateFilesDirFlag(),
					&cli.BoolFlag{Name: "featured-images", Usage: "Resolve WordPress featured image IDs to immutable media versions"},
					&cli.BoolFlag{Name: "inline-images", Usage: "Convert simple Gutenberg image blocks using verified attachment versions"},
					&cli.StringFlag{Name: "site-id", Required: true, Usage: "Destination site UUID"},
					&cli.StringFlag{Name: "actor-id", Required: true, Usage: "Import audit actor UUID"},
					&cli.StringFlag{Name: "host-id", Usage: "Destination public host UUID, required with --publish unless --garden or mapping gardens are set"},
					&cli.StringFlag{Name: "garden", Usage: "Default destination garden key or UUID (mappings may also target gardens per type or item)"},
					&cli.BoolFlag{Name: "publish", Usage: "Publish source-public posts with individually approved destination paths"},
					&cli.BoolFlag{Name: "path-templates", Usage: "With --publish, publish posts the mapping gives no publish_path at their type's permalink template"}),
				Action: func(ctx context.Context, c *cli.Command) error { return applyWordPressImport(ctx, c, output) }},
		},
	}}}
}

func acfInventoryCommand(c *cli.Command, output io.Writer) error {
	if c.NArg() != 0 {
		return errors.New("supply the ACF export through --acf")
	}
	file, err := os.Open(c.String("acf"))
	if err != nil {
		return errors.New("could not open ACF Local JSON")
	}
	defer file.Close()
	_, inventory, err := importer.ReadACFSchema(file)
	if err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(inventory)
}

func wordpressInputFlags() []cli.Flag {
	return []cli.Flag{
		&cli.StringFlag{Name: "wxr", Required: true, Usage: "Local WordPress WXR file"},
		&cli.StringFlag{Name: "acf", Usage: "Optional local ACF definitions JSON file"},
		&cli.StringFlag{Name: "uploads-dir", Usage: "Local copy of the WordPress uploads directory"},
		&cli.BoolFlag{Name: "lists", Usage: "Convert Gutenberg lists and hold articles with unsupported lists for review"},
		&cli.StringFlag{Name: "seo-provider", Usage: "Convert per-post SEO metadata from yoast or rank-math"},
	}
}

func openWordPressInputs(c *cli.Command) (*os.File, io.Reader, func(), error) {
	if c.NArg() != 0 {
		return nil, nil, nil, errors.New("supply WordPress import files as flags")
	}
	wxr, err := os.Open(c.String("wxr"))
	if err != nil {
		return nil, nil, nil, fmt.Errorf("open WXR: %w", err)
	}
	if c.String("acf") == "" {
		return wxr, nil, func() { wxr.Close() }, nil
	}
	acf, err := os.Open(c.String("acf"))
	if err != nil {
		wxr.Close()
		return nil, nil, nil, fmt.Errorf("open ACF Local JSON: %w", err)
	}
	return wxr, acf, func() { wxr.Close(); acf.Close() }, nil
}

func inventoryWordPressImport(ctx context.Context, c *cli.Command, output io.Writer) error {
	wxr, acf, closeFiles, err := openWordPressInputs(c)
	if err != nil {
		return err
	}
	defer closeFiles()
	mapping, err := readWordPressMappings(c.StringSlice("mapping"))
	if err != nil {
		return err
	}
	var checkUpload func(string) error
	if dir := c.String("uploads-dir"); dir != "" {
		root, err := os.OpenRoot(dir)
		if err != nil {
			return errors.New("could not open the WordPress uploads directory")
		}
		defer root.Close()
		checkUpload = func(relativePath string) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			file, err := openWordPressUpload(root, relativePath)
			if err != nil {
				return err
			}
			return withoutLocalPath(file.Close())
		}
	}
	inventory, err := importer.InspectWordPressWithMapping(wxr, acf, checkUpload, importer.Options{
		SEOProvider: c.String("seo-provider"), ConvertLists: c.Bool("lists"),
	}, mapping)
	if err != nil && !errors.Is(err, importer.ErrDuplicatePostIDs) && !errors.Is(err, importer.ErrUnreconciled) {
		return err
	}
	return errors.Join(err, json.NewEncoder(output).Encode(inventory))
}

// Each occurrence is a literal path, including commas. Commands that use
// this flag disable the CLI's default comma-separated slice syntax.
func wordPressMappingFlag(required bool) *cli.StringSliceFlag {
	return &cli.StringSliceFlag{Name: "mapping", Required: required, Usage: "WordPress mapping JSON file (repeat for additional types or templates from the same source)"}
}

func readWordPressMappings(paths []string) (importer.Mapping, error) {
	if len(paths) == 0 {
		return importer.Mapping{}, nil // The offline inventory also runs without mappings.
	}
	var remaining int64 = importer.MaxWordPressMappingBytes
	mappings := make([]importer.Mapping, 0, len(paths))
	for _, path := range paths {
		mapping, used, err := readWordPressMapping(path, remaining)
		if err != nil {
			return importer.Mapping{}, err
		}
		remaining -= used
		mappings = append(mappings, mapping)
	}
	if len(mappings) == 1 {
		return mappings[0], nil
	}
	return importer.CombineWordPressMappings(mappings...)
}

func readWordPressMapping(path string, remaining int64) (importer.Mapping, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return importer.Mapping{}, 0, fmt.Errorf("open WordPress mapping: %w", err)
	}
	defer f.Close()
	// Read one extra byte to distinguish an exact fit from a truncated file,
	// including when extra whitespace follows a valid JSON document.
	r := &io.LimitedReader{R: f, N: remaining + 1}
	mapping, err := importer.ReadMapping(r)
	if r.N == 0 {
		return importer.Mapping{}, 0, errors.New("WordPress mapping files exceed the combined size limit")
	}
	return mapping, remaining + 1 - r.N, err
}

func applyWordPressImport(ctx context.Context, c *cli.Command, output io.Writer) error {
	var opts importer.Options
	var err error
	opts.SiteID, err = uuid.Parse(c.String("site-id"))
	if err != nil || opts.SiteID == uuid.Nil {
		return errors.New("site-id must be a nonzero UUID")
	}
	opts.ActorID, err = uuid.Parse(c.String("actor-id"))
	if err != nil || opts.ActorID == uuid.Nil {
		return errors.New("actor-id must be a nonzero UUID")
	}
	opts.Publish = c.Bool("publish")
	opts.FeaturedImages = c.Bool("featured-images")
	opts.InlineImages = c.Bool("inline-images")
	opts.ConvertLists = c.Bool("lists")
	opts.SEOProvider = c.String("seo-provider")
	if c.String("host-id") != "" {
		opts.HostID, err = uuid.Parse(c.String("host-id"))
		if err != nil || opts.HostID == uuid.Nil {
			return errors.New("host-id must be a nonzero UUID")
		}
	}
	wxr, acf, closeFiles, err := openWordPressInputs(c)
	if err != nil {
		return err
	}
	defer closeFiles()
	mapping, err := readWordPressMappings(c.StringSlice("mapping"))
	if err != nil {
		return err
	}
	store, err := openContentStore(ctx, c)
	if err != nil {
		return err
	}
	defer store.Close()
	if c.Bool("path-templates") && !opts.Publish {
		return errors.New("--path-templates requires --publish")
	}
	if opts.Gardens, err = importer.LoadGardenTargets(ctx, store, opts.SiteID, c.Bool("path-templates")); err != nil {
		return err
	}
	if gardenFlag := c.String("garden"); gardenFlag != "" {
		target, err := importer.ResolveGardenRef(gardenFlag, opts.Gardens)
		if err != nil {
			return err
		}
		if opts.HostID != uuid.Nil && opts.HostID != target.GardenID {
			return errors.New("--garden and --host-id refer to different gardens")
		}
		opts.GardenID = target.GardenID
		if opts.HostID == uuid.Nil {
			opts.HostID = target.GardenID
		}
		opts.Languages = target.Languages
		opts.SuggestPath = target.SuggestPath
	} else if opts.HostID != uuid.Nil {
		// An import publishes only with a host; its routes must then fit that host's languages.
		if opts.Languages, err = store.LanguageLayout(ctx, opts.SiteID, opts.HostID); err != nil {
			return err
		}
		if c.Bool("path-templates") {
			opts.SuggestPath = store.PathSuggester(ctx, opts.SiteID, opts.HostID)
		}
	}
	if dir := c.String("uploads-dir"); dir != "" {
		privateDir := c.String("private-files-dir")
		if privateDir == "" {
			return errors.New("set PRESSPROUT_PRIVATE_FILES_DIR or --private-files-dir when importing uploads")
		}
		uploads, err := os.OpenRoot(dir)
		if err != nil {
			return errors.New("could not open the WordPress uploads directory")
		}
		defer uploads.Close()
		// Check the destination before the run, including when the first few
		// attachments have an explicit mapping and need no local file.
		private, err := os.OpenRoot(privateDir)
		if err != nil {
			return errors.New("could not open the destination private files directory")
		}
		defer private.Close()
		attachGarden := opts.GardenID
		if attachGarden == uuid.Nil && mapping.Garden != "" {
			if g, gErr := store.GardenByKey(ctx, opts.SiteID, mapping.Garden); gErr == nil {
				attachGarden = g.GardenID
			}
		}
		if attachGarden == uuid.Nil {
			attachGarden = opts.HostID
		}
		opts.ImportAttachment = func(ctx context.Context, externalID int64, relativePath string) (storage.PrivateFileVersion, bool, error) {
			file, err := openWordPressUpload(uploads, relativePath)
			if err != nil {
				return storage.PrivateFileVersion{}, false, err
			}
			defer file.Close()
			version, created, err := downloads.ImportWordPressAttachmentToGarden(ctx, private, store, opts.SiteID, attachGarden, mapping.SourceKey, externalID, path.Base(relativePath), file)
			return version, created, withoutLocalPath(err)
		}
	}
	report, err := importer.Apply(ctx, store, wxr, acf, mapping, opts)
	return errors.Join(err, json.NewEncoder(output).Encode(report))
}
