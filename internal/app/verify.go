package app

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
)

type verificationCounts struct {
	Verified   int64 `json:"verified"`
	Missing    int64 `json:"missing"`
	Corrupt    int64 `json:"corrupt"`
	Unreadable int64 `json:"unreadable"`
}

func (c *verificationCounts) record(err error) {
	switch {
	case err == nil:
		c.Verified++
	case errors.Is(err, fs.ErrNotExist):
		c.Missing++
	case errors.Is(err, downloads.ErrBlobCorrupt), errors.Is(err, storage.ErrInvalid):
		c.Corrupt++
	default:
		c.Unreadable++
	}
}

func (c verificationCounts) failed() bool { return c.Missing+c.Corrupt+c.Unreadable != 0 }

type verificationReport struct {
	SiteID   uuid.UUID          `json:"site_id"`
	Files    verificationCounts `json:"private_file_versions"`
	Featured verificationCounts `json:"featured_renditions"`
	Inline   verificationCounts `json:"inline_renditions"`
	Themes   verificationCounts `json:"theme_releases"`
}

func (r verificationReport) failed() bool {
	return r.Files.failed() || r.Featured.failed() || r.Inline.failed() || r.Themes.failed()
}

func verifyCommand(output io.Writer) *cli.Command {
	return &cli.Command{
		Name: "verify", Usage: "Verify a site's restored schema, private files and retained theme releases",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "site-id", Required: true, Usage: "Site UUID", Sources: cli.EnvVars("PRESSPROUT_SITE_ID")},
			privateFilesDirFlag(), themesDirFlag(),
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			site, err := scheduleUUID(c, "site-id")
			if err != nil {
				return err
			}
			store, err := openCommandStore(ctx, c)
			if err != nil {
				return err
			}
			defer store.Close()
			if err = store.CheckSchema(ctx); err != nil {
				return err
			}
			report, err := verifySiteAssets(ctx, store, site, c.String("private-files-dir"), c.String("themes-dir"))
			if err != nil {
				return err
			}
			if err = json.NewEncoder(output).Encode(report); err != nil {
				return err
			}
			if report.failed() {
				return errors.New("site artifact verification found missing, corrupt or unreadable data")
			}
			return nil
		},
	}
}

func verifySiteAssets(ctx context.Context, store *storage.Store, site uuid.UUID, filesDir, themesDir string) (verificationReport, error) {
	report := verificationReport{SiteID: site}
	for _, inventory := range []struct {
		page   assetPage
		counts *verificationCounts
	}{
		{store.PrivateFileVerificationPage, &report.Files},
		{store.FeaturedVerificationPage, &report.Featured},
		{store.InlineVerificationPage, &report.Inline},
	} {
		if err := eachAssetBlob(ctx, site, inventory.page, func(file storage.PrivateFileVersion) error {
			if filesDir == "" {
				return errors.New("set PRESSPROUT_PRIVATE_FILES_DIR or --private-files-dir to verify stored private files")
			}
			inventory.counts.record(downloads.VerifyBlob(ctx, filesDir, file))
			return ctx.Err()
		}); err != nil {
			return report, err
		}
	}
	repo, err := themes.Open(themesDir)
	if err != nil {
		return report, err
	}
	err = eachThemeRelease(ctx, store, site, func(ref storage.ThemeReference) {
		report.Themes.record(checkThemeRelease(repo, ref))
	})
	return report, err
}

// assetPage lists one kind of a site's stored blobs in version order.
type assetPage func(ctx context.Context, site, after uuid.UUID) ([]storage.PrivateFileVersion, error)

func eachAssetBlob(ctx context.Context, site uuid.UUID, page assetPage, visit func(storage.PrivateFileVersion) error) error {
	var after uuid.UUID
	for {
		files, err := page(ctx, site, after)
		if err != nil {
			return fmt.Errorf("read private file inventory: %w", err)
		}
		if len(files) == 0 {
			return nil
		}
		for _, file := range files {
			if err := visit(file); err != nil {
				return err
			}
		}
		after = files[len(files)-1].ID
	}
}

// eachThemeRelease visits the active, previous and preview-pinned releases once each.
func eachThemeRelease(ctx context.Context, store *storage.Store, site uuid.UUID, visit func(storage.ThemeReference)) error {
	state, err := store.ThemeStatus(ctx, site)
	if err != nil {
		return fmt.Errorf("read retained theme releases: %w", err)
	}
	seen := make(map[storage.ThemeReference]bool, 2)
	for _, ref := range []*storage.ThemeReference{state.Active, state.Previous} {
		if ref != nil && !seen[*ref] {
			visit(*ref)
			seen[*ref] = true
		}
	}
	gardenRefs, err := store.ActiveGardenThemeReferences(ctx, site)
	if err != nil {
		return fmt.Errorf("read retained garden theme releases: %w", err)
	}
	for _, ref := range gardenRefs {
		if !seen[ref] {
			visit(ref)
			seen[ref] = true
		}
	}
	var after storage.ThemeReference
	now := time.Now().UTC()
	for {
		refs, err := store.PinnedThemeVerificationPage(ctx, site, now, after)
		if err != nil {
			return fmt.Errorf("read preview-pinned theme releases: %w", err)
		}
		if len(refs) == 0 {
			return nil
		}
		for _, ref := range refs {
			if err := ctx.Err(); err != nil {
				return err
			}
			if !seen[ref] {
				visit(ref)
			}
		}
		after = refs[len(refs)-1]
	}
}

func checkThemeRelease(repo *themes.Repository, ref storage.ThemeReference) error {
	raw, err := hex.DecodeString(ref.Digest)
	if err != nil || len(raw) != 32 || ref.Digest != strings.ToLower(ref.Digest) {
		return storage.ErrInvalid
	}
	_, err = repo.Validate(themes.Reference{ID: ref.ID, Version: ref.Version, Digest: ref.Digest})
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		return err
	}
	// Filesystem failures can be repaired separately from a digest, package
	// identity or template that disagrees with the restored reference.
	var fsError *fs.PathError
	if errors.As(err, &fsError) {
		return err
	}
	return storage.ErrInvalid
}
