package app

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/backup"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

func backupCommand(output io.Writer) *cli.Command {
	return &cli.Command{
		Name: "backup", Usage: "Back up the installation database, private blobs and installed themes into a new directory",
		Flags: []cli.Flag{installedSiteFlag(), &cli.StringFlag{Name: "output", Required: true, Usage: "New backup directory"},
			privateFilesDirFlag(), themesDirFlag()},
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.NArg() != 0 {
				return errors.New("backup accepts flags only")
			}
			site, err := optionalUUID(c, "site-id")
			if err != nil {
				return err
			}
			engine, dsn, err := databaseConfig(c)
			if err != nil {
				return err
			}
			if err = backup.CheckNativeTools(engine, dsn, false); err != nil {
				return err
			}
			store, err := storage.Open(ctx, engine, dsn)
			if err != nil {
				return err
			}
			defer store.Close()
			if err := createSiteBackup(ctx, store, commandRegistry(c), site, engine, dsn, c.String("output"), c.String("private-files-dir"), c.String("themes-dir")); err != nil {
				return err
			}
			_, err = fmt.Fprintln(output, "Backup complete.")
			return err
		},
	}
}

// All entry points check the source before dumping and the actual copied
// assets before the manifest can identify the bundle as complete.
func createSiteBackup(ctx context.Context, store *storage.Store, registry *extension.Registry, site uuid.UUID, engine storage.Engine, dsn, output, private, themes string) error {
	if err := store.CheckReady(ctx); err != nil {
		return err
	}
	site, err := store.BackupSiteID(ctx, site)
	if err != nil {
		return err
	}
	if err := verifyBackupData(ctx, store, registry, private, themes); err != nil {
		return err
	}
	inventory, _, err := backupModules(registry)
	if err != nil {
		return err
	}
	dump, check := siteBackupSteps(ctx, store, func(w io.Writer) error {
		return backup.DumpDatabase(ctx, engine, dsn, w)
	})
	return backup.CreateVerified(ctx, output, private, themes, site, engine, inventory, dump, check)
}

// siteBackupSteps lists the assets that the records name as soon as the dump
// is complete, and checks the copied files against that list. A blob or theme
// is on disk before a record names it, so the copy that follows holds every
// listed one. The live records can name a file added after the copy: checking
// those would fail the backup of a site in use.
func siteBackupSteps(ctx context.Context, store *storage.Store, dump func(io.Writer) error) (func(io.Writer) error, func(private, themes string) error) {
	var named []siteAssets
	return func(w io.Writer) error {
			if err := dump(w); err != nil {
				return err
			}
			return eachArtifactSite(ctx, store, func(site uuid.UUID) error {
				assets, err := listSiteAssets(ctx, store, site)
				named = append(named, assets)
				return err
			})
		}, func(private, themes string) error {
			for _, assets := range named {
				if err := assets.verify(ctx, private, themes); err != nil {
					return err
				}
			}
			return nil
		}
}

// siteAssets holds the distinct blobs and theme releases one site's records name.
type siteAssets struct {
	site   uuid.UUID
	blobs  map[assetBlob]struct{}
	themes []storage.ThemeReference
}

type assetBlob struct {
	checksum string
	size     int64
}

func listSiteAssets(ctx context.Context, store *storage.Store, site uuid.UUID) (siteAssets, error) {
	assets := siteAssets{site: site, blobs: make(map[assetBlob]struct{})}
	for _, page := range []assetPage{store.PrivateFileVerificationPage, store.FeaturedVerificationPage, store.InlineVerificationPage} {
		if err := eachAssetBlob(ctx, site, page, func(file storage.PrivateFileVersion) error {
			assets.blobs[assetBlob{file.Checksum, file.Size}] = struct{}{}
			return nil
		}); err != nil {
			return assets, err
		}
	}
	err := eachThemeRelease(ctx, store, site, func(ref storage.ThemeReference) {
		assets.themes = append(assets.themes, ref)
	})
	return assets, err
}

func (a siteAssets) verify(ctx context.Context, private, themesDir string) error {
	var counts verificationCounts
	for blob := range a.blobs {
		counts.record(downloads.VerifyBlob(ctx, private, storage.PrivateFileVersion{Checksum: blob.checksum, Size: blob.size}))
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	repo, err := themes.Open(themesDir)
	if err != nil {
		return err
	}
	for _, ref := range a.themes {
		counts.record(checkThemeRelease(repo, ref))
	}
	if counts.failed() {
		return assetProblem(a.site)
	}
	return nil
}

func assetProblem(site uuid.UUID) error {
	return fmt.Errorf("backup verification found missing, corrupt or unreadable assets for site %s", site)
}

func restoreCommand(output io.Writer) *cli.Command {
	assetFlag := func() cli.Flag {
		return &cli.StringFlag{Name: "assets-dir", Required: true, Usage: "Restore root for private blobs and installed themes"}
	}
	return &cli.Command{
		Name: "restore", Usage: "Restore a trusted backup into an empty database and new asset directory",
		// Parent flags are checked in the action so the finish subcommand can
		// run from the restored database and files without the original bundle.
		Flags: []cli.Flag{&cli.StringFlag{Name: "input", Usage: "Backup directory"}, &cli.StringFlag{Name: "assets-dir", Usage: "New restore directory"}},
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.NArg() != 0 || c.String("input") == "" || c.String("assets-dir") == "" {
				return errors.New("restore requires --input and --assets-dir")
			}
			return restoreBundle(ctx, c, output)
		},
		Commands: []*cli.Command{{
			Name: "finish", Usage: "Recheck restored data and release serving and workers from maintenance",
			Flags: []cli.Flag{installedSiteFlag(), assetFlag()},
			Action: func(ctx context.Context, c *cli.Command) error {
				if c.NArg() != 0 {
					return errors.New("restore finish accepts flags only")
				}
				site, err := optionalUUID(c, "site-id")
				if err != nil {
					return err
				}
				store, err := openCommandStore(ctx, c)
				if err != nil {
					return err
				}
				defer store.Close()
				site, err = store.BackupSiteID(ctx, site)
				if err != nil {
					return err
				}
				registry := commandRegistry(c)
				_, digest, err := backupModules(registry)
				if err != nil {
					return err
				}
				assets, err := filepath.Abs(c.String("assets-dir"))
				if err != nil {
					return err
				}
				epoch, err := store.FinishRestore(ctx, site, digest, func() error {
					return verifyRestore(ctx, store, registry, assets)
				})
				if err != nil {
					return err
				}
				_, err = fmt.Fprintf(output, "Restored installation ready. Cache epoch %s.\nPrivate files: %s\nThemes: %s\nNote: Remote MCP and all previously connected agents remain disabled after restore; re-enable Remote MCP and reconnect agents after verifying the restored site.\n", epoch, filepath.Join(assets, backup.PrivateDirectory), filepath.Join(assets, backup.ThemesDirectory))
				return err
			},
		}},
	}
}

func restoreBundle(ctx context.Context, c *cli.Command, output io.Writer) error {
	bundle, err := backup.Open(ctx, c.String("input"))
	if err != nil {
		return err
	}
	engine, dsn, err := databaseConfig(c)
	if err != nil {
		return err
	}
	if engine != bundle.Engine {
		return errors.New("backup engine differs from the destination engine")
	}
	if err = backup.CheckNativeTools(engine, dsn, true); err != nil {
		return err
	}
	registry := commandRegistry(c)
	inventory, digest, err := backupModules(registry)
	if err != nil {
		return err
	}
	if !slices.Equal(inventory, bundle.Modules) {
		return errors.New("backup requires a matching compiled module inventory")
	}
	store, err := storage.Open(ctx, engine, dsn)
	if err != nil {
		return err
	}
	defer store.Close()
	root := c.String("assets-dir")
	var dump *os.File
	err = store.RestoreIntoEmpty(ctx, bundle.SiteID, digest, func() error {
		var stageErr error
		dump, stageErr = bundle.Stage(ctx, root)
		return stageErr
	}, func() error {
		restoreErr := backup.RestoreDatabase(ctx, engine, dsn, dump)
		// The database copy can contain private data. Remove the staging
		// copy before the installation becomes eligible to leave maintenance.
		closeErr := discardStagedDump(dump)
		dump = nil
		if err := errors.Join(restoreErr, closeErr); err != nil {
			return err
		}
		if err := verifyRestore(ctx, store, registry, root); err != nil {
			return err
		}
		if _, err := store.BackupSiteID(ctx, bundle.SiteID); err != nil {
			return err
		}
		// An external client may still hold a token issued by the source. A
		// restored installation requires the editor to share its draft anew.
		if err := store.PurgeEditorialMCP(ctx); err != nil {
			return fmt.Errorf("discard restored editorial connections: %w", err)
		}
		// The snapshot can predate a sign-out or mailbox change. Require a
		// fresh sign-in and recovery enrollment on the restored installation.
		if err := store.ClearRestoredAccountAccess(ctx); err != nil {
			return fmt.Errorf("discard restored sessions and account recovery: %w", err)
		}
		// A relay may have accepted mail on the source since this snapshot.
		// Place uncertain work on hold once, before an operator can reconcile it.
		if err := store.HoldRestoredMail(ctx); err != nil {
			return err
		}
		// Work still queued in the snapshot may since have reached the image
		// daemon on the source installation.
		if err := store.HoldRestoredImageJobs(ctx); err != nil {
			return err
		}
		// Queued/leased background jobs and recurring schedules may have already
		// produced external side effects since this snapshot was taken.
		return store.HoldRestoredBackgroundJobs(ctx)
	})
	if dump != nil {
		err = errors.Join(err, discardStagedDump(dump))
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(output, "Restored site %s is in maintenance. Inspect held mail with mail list --state unknown, reconcile pending deliveries, then run restore finish. Start the server and review held background jobs and paused schedules in Tools > Queue and unfinished image requests in Media. Remote MCP and all connected agents were disabled by the restore and must be re-enabled explicitly.\n", bundle.SiteID)
	return err
}

func discardStagedDump(f *os.File) error {
	name := f.Name()
	closeErr := f.Close()
	return errors.Join(closeErr, os.Remove(name))
}

func verifyRestore(ctx context.Context, s *storage.Store, registry *extension.Registry, dir string) error {
	if err := s.CheckSchema(ctx); err != nil {
		return err
	}
	private, themes := filepath.Join(dir, backup.PrivateDirectory), filepath.Join(dir, backup.ThemesDirectory)
	for _, name := range []string{private, themes} {
		info, err := os.Lstat(name)
		if err != nil || !info.IsDir() {
			return errors.New("restored private and theme directories are required")
		}
	}
	return verifyBackupData(ctx, s, registry, private, themes)
}

func verifyBackupData(ctx context.Context, s *storage.Store, registry *extension.Registry, private, themes string) error {
	if err := s.VerifyConsent(ctx); err != nil {
		return err
	}
	if err := s.VerifyMeasurementSettings(ctx); err != nil {
		return err
	}
	if err := s.VerifyModuleAggregates(ctx, registry); err != nil {
		return err
	}
	if err := s.VerifyPersonalKeys(ctx); err != nil {
		return err
	}
	if err := s.VerifyDocumentationImports(ctx); err != nil {
		return err
	}
	if err := s.VerifyUserTOTP(ctx); err != nil {
		return err
	}
	if err := s.VerifyReadingSettings(ctx); err != nil {
		return err
	}
	if err := s.VerifyLimitsSettings(ctx); err != nil {
		return err
	}
	if err := s.VerifySearchSettings(ctx); err != nil {
		return err
	}
	if err := s.VerifyAnnouncements(ctx); err != nil {
		return err
	}
	if err := s.VerifyNetworkDirectory(ctx); err != nil {
		return err
	}
	if err := s.VerifySiteOptionPages(ctx); err != nil {
		return err
	}
	if err := s.VerifyTaxonomyFields(ctx); err != nil {
		return err
	}
	if err := s.VerifyUserFields(ctx); err != nil {
		return err
	}
	if err := s.VerifyFormNotifications(ctx); err != nil {
		return err
	}
	if err := s.VerifyPatternRedirects(ctx); err != nil {
		return err
	}
	if err := s.VerifyWordPressListCheckpoints(ctx); err != nil {
		return err
	}
	if err := s.VerifyWordPressSEOFocusCheckpoints(ctx); err != nil {
		return err
	}
	if err := s.VerifyDownloadTerms(ctx); err != nil {
		return err
	}
	if err := s.VerifyDownloadTransferLimits(ctx); err != nil {
		return err
	}
	if err := s.VerifyDownloadPackagePasswords(ctx); err != nil {
		return err
	}
	if err := checkActiveModules(ctx, s, registry); err != nil {
		return err
	}
	if err := s.VerifyContentPromotionSources(ctx); err != nil {
		return err
	}
	if err := s.VerifyContentSelections(ctx); err != nil {
		return err
	}
	if err := s.VerifyMailState(ctx); err != nil {
		return err
	}
	if err := s.VerifyRemoteMCPState(ctx); err != nil {
		return err
	}
	if err := s.VerifyPasswordRecovery(ctx); err != nil {
		return err
	}
	return verifyBackupAssets(ctx, s, private, themes)
}

func verifyBackupAssets(ctx context.Context, s *storage.Store, private, themes string) error {
	return eachArtifactSite(ctx, s, func(site uuid.UUID) error {
		report, err := verifySiteAssets(ctx, s, site, private, themes)
		if err != nil {
			return err
		}
		if report.failed() {
			return assetProblem(site)
		}
		return nil
	})
}

func eachArtifactSite(ctx context.Context, s *storage.Store, visit func(uuid.UUID) error) error {
	var after uuid.UUID
	for {
		sites, err := s.ArtifactSitePage(ctx, after)
		if err != nil || len(sites) == 0 {
			return err
		}
		for _, site := range sites {
			if err := visit(site); err != nil {
				return err
			}
		}
		after = sites[len(sites)-1]
	}
}

// Module code ships in the binary. Its compiled manifests travel in the
// backup so restore can check the runtime against the recovered module data.
func backupModules(registry *extension.Registry) ([]backup.Module, [32]byte, error) {
	packages := registry.Packages()
	result := make([]backup.Module, 0, len(packages))
	for _, pkg := range packages {
		result = append(result, backup.Module{ID: pkg.ID, Version: pkg.Version, SHA256: pkg.Digest})
	}
	slices.SortFunc(result, func(a, b backup.Module) int { return cmp.Compare(a.ID, b.ID) })
	raw, err := json.Marshal(result)
	return result, sha256.Sum256(raw), err
}
