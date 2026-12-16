package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/apiversion"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
)

func themesDirFlag() *cli.StringFlag {
	return &cli.StringFlag{Name: "themes-dir", Usage: "Installed theme release directory", Value: "themes", Sources: cli.EnvVars("PRESSPROUT_THEMES_DIR")}
}

func themeCommand(output io.Writer) *cli.Command {
	siteFlag := func() cli.Flag {
		return &cli.StringFlag{Name: "site-id", Usage: "Site UUID", Required: true}
	}
	expectedFlag := func() cli.Flag {
		return &cli.Int64Flag{Name: "expected-generation", Usage: "Current theme generation", Required: true}
	}
	refFlags := func() []cli.Flag {
		return []cli.Flag{
			&cli.StringFlag{Name: "id", Usage: "Theme ID", Required: true},
			&cli.StringFlag{Name: "version", Usage: "Installed release version", Required: true},
		}
	}
	return &cli.Command{
		Name: "theme", Usage: "Create, install and manage theme releases",
		Commands: []*cli.Command{
			scaffoldThemeCommand(output),
			themeCapabilitiesCommand(output),
			themeInspectCommand(output),
			{
				Name: "list", Usage: "List installed releases in ID and version order",
				Flags: []cli.Flag{
					themesDirFlag(),
					&cli.StringFlag{Name: "after", Usage: "Resume after a release ID@version"},
					&cli.IntFlag{Name: "limit", Usage: "Maximum releases per page (1 to 100)", Value: 20},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					repo, err := themeRepository(c)
					if err != nil {
						return err
					}
					items, next, err := repo.List(ctx, c.String("after"), c.Int("limit"))
					if err != nil {
						return err
					}
					return json.NewEncoder(output).Encode(struct {
						Items []themes.Reference `json:"items"`
						Next  string             `json:"next,omitempty"`
					}{Items: items, Next: next})
				},
			},
			{
				Name: "install", Usage: "Validate and install a prepared theme directory or the bundled starter",
				Flags: []cli.Flag{
					themesDirFlag(),
					&cli.StringFlag{Name: "source", Usage: "Prepared theme directory"},
					&cli.BoolFlag{Name: "starter", Usage: "Install the bundled starter release"},
					&cli.StringFlag{Name: "expected-digest", Usage: "Require the reviewed release SHA-256, including its exact parent closure"},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					source, starter := c.String("source"), c.Bool("starter")
					if (c.IsSet("source") && c.IsSet("starter")) || (source != "") == starter {
						return errors.New("specify exactly one of --source DIR and --starter")
					}
					repo, err := themeRepository(c)
					if err != nil {
						return err
					}
					var release themes.Release
					if c.IsSet("expected-digest") {
						if starter {
							release, err = repo.InstallStarterExpected(c.String("expected-digest"))
						} else {
							release, err = repo.InstallExpected(source, c.String("expected-digest"))
						}
					} else if starter {
						release, err = repo.InstallStarter()
					} else {
						release, err = repo.Install(source)
					}
					if err != nil {
						return err
					}
					return json.NewEncoder(output).Encode(release)
				},
			},
			{
				Name: "validate", Usage: "Verify an installed theme release and its dependencies",
				Flags: append([]cli.Flag{themesDirFlag()}, refFlags()...),
				Action: func(ctx context.Context, c *cli.Command) error {
					repo, err := themeRepository(c)
					if err != nil {
						return err
					}
					release, err := repo.Validate(themeReference(c))
					if err != nil {
						return err
					}
					return json.NewEncoder(output).Encode(release)
				},
			},
			{
				Name: "status", Usage: "Print active and previous theme releases with their generation",
				Flags: []cli.Flag{siteFlag()},
				Action: func(ctx context.Context, c *cli.Command) error {
					siteID, err := themeSite(c)
					if err != nil {
						return err
					}
					store, err := openContentStore(ctx, c)
					if err != nil {
						return err
					}
					defer store.Close()
					state, err := store.ThemeStatus(ctx, siteID)
					if err != nil {
						return err
					}
					return json.NewEncoder(output).Encode(state)
				},
			},
			{
				Name: "activate", Usage: "Select a validated theme release for a site",
				Flags:  append([]cli.Flag{themesDirFlag(), siteFlag(), expectedFlag()}, refFlags()...),
				Action: changeTheme(output),
			},
			{
				Name: "rollback", Usage: "Restore the previous theme or the built-in theme",
				Flags:  []cli.Flag{themesDirFlag(), siteFlag(), expectedFlag()},
				Action: changeTheme(output),
			},
			{
				Name: "restore-default", Usage: "Restore the built-in theme for a site",
				Flags:  []cli.Flag{themesDirFlag(), siteFlag(), expectedFlag()},
				Action: changeTheme(output),
			},
			{
				Name:  "upgrade",
				Usage: "Install a theme release and activate it when the site runs an older version of the same theme",
				Flags: []cli.Flag{themesDirFlag(), installedSiteFlag(),
					&cli.StringFlag{Name: "source", Usage: "Prepared theme directory, such as the one an image carries", Required: true}},
				Action: upgradeTheme(output),
			},
		},
	}
}

// themeUpgrade is what theme upgrade did: the release it installed, the theme that was active,
// and either the new generation or why the active theme stayed.
type themeUpgrade struct {
	Installed  themes.Reference        `json:"installed"`
	Active     *storage.ThemeReference `json:"active"`
	Activated  bool                    `json:"activated"`
	Generation int64                   `json:"generation"`
	Reason     string                  `json:"reason,omitempty"`
}

// upgradeTheme brings a site to the theme release an image carries, so a deploy needs no manual
// install and activate. The release is installed (again harmlessly when it is already there),
// then activated only when the site runs an older version of the same theme; another theme,
// including the site's own Customize or Site design release, is never replaced. The activation
// is an ordinary generation, so rollback and the Themes screen undo it.
func upgradeTheme(output io.Writer) cli.ActionFunc {
	return func(ctx context.Context, c *cli.Command) error {
		repo, err := themeRepository(c)
		if err != nil {
			return err
		}
		release, err := repo.Install(c.String("source"))
		if err != nil {
			return err
		}
		site, err := optionalUUID(c, "site-id")
		if err != nil {
			return err
		}
		store, err := openContentStore(ctx, c)
		if err != nil {
			return err
		}
		defer store.Close()
		if site == uuid.Nil {
			installed, err := installedIdentity(ctx, store, "--site-id")
			if err != nil {
				return err
			}
			site = installed.SiteID
		}
		state, err := store.ThemeStatus(ctx, site)
		if err != nil {
			return err
		}
		result := themeUpgrade{Installed: release.Reference, Active: state.Active, Generation: state.Generation}
		activate, reason := themeUpgradeDecision(state.Active, release.Reference)
		if !activate {
			result.Reason = reason
			return json.NewEncoder(output).Encode(result)
		}
		if !themes.VisibleToSite(site, release.ID) {
			return errors.New("visual theme belongs to another site")
		}
		validated, err := repo.Validate(release.Reference)
		if err != nil {
			return err
		}
		useThemeModules(store, repo)
		// The expected generation makes a second instance starting at the same time fail
		// with a conflict instead of activating twice.
		next, err := store.SetTheme(ctx, site, state.Generation, &validated.Reference)
		if err != nil {
			return err
		}
		result.Activated, result.Generation = true, next.Generation
		return json.NewEncoder(output).Encode(result)
	}
}

// themeUpgradeDecision reports whether release should replace the active theme, and otherwise why not.
func themeUpgradeDecision(active *storage.ThemeReference, release themes.Reference) (bool, string) {
	if active == nil {
		return false, "no theme release is active; choose one in Appearance › Themes"
	}
	if active.ID != release.ID {
		return false, "the site uses another theme; switch it in Appearance › Themes"
	}
	order, ok := apiversion.Compare(release.Version, active.Version)
	switch {
	case !ok:
		return false, "the versions cannot be compared"
	case order < 0:
		return false, "a newer version of the theme is active"
	case order == 0 && active.Digest == release.Digest:
		return false, "this release is already active"
	case order == 0:
		return false, "another package with this version is active; give the release a new version"
	}
	return true, ""
}

func changeTheme(output io.Writer) cli.ActionFunc {
	return func(ctx context.Context, c *cli.Command) error {
		siteID, err := themeSite(c)
		if err != nil {
			return err
		}
		repo, err := themeRepository(c)
		if err != nil {
			return err
		}
		expected := c.Int64("expected-generation")
		if expected < 0 {
			return errors.New("expected-generation must be nonnegative")
		}
		store, err := openContentStore(ctx, c)
		if err != nil {
			return err
		}
		defer store.Close()
		var next *storage.ThemeReference
		switch c.Name {
		case "activate":
			ref := themeReference(c)
			next = &ref
		case "restore-default":
			// A nil selection restores the built-in theme.
		case "rollback":
			state, err := store.ThemeStatus(ctx, siteID)
			if err != nil {
				return err
			}
			if state.Generation != expected {
				return storage.ErrConflict
			}
			if state.Generation == 0 {
				return errors.New("site has no previous theme activation")
			}
			next = state.Previous
		default:
			return errors.New("unknown theme selection command")
		}
		if next != nil {
			if !themes.VisibleToSite(siteID, next.ID) {
				return errors.New("visual theme belongs to another site")
			}
			release, err := repo.Validate(*next)
			if err != nil {
				return err
			}
			next = &release.Reference
		}
		useThemeModules(store, repo)
		state, err := store.SetTheme(ctx, siteID, expected, next)
		if err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(state)
	}
}

func themeRepository(c *cli.Command) (*themes.Repository, error) {
	if c.NArg() != 0 {
		return nil, errors.New("theme commands accept flags only")
	}
	return themes.Open(c.String("themes-dir"))
}

func themeSite(c *cli.Command) (uuid.UUID, error) {
	if c.NArg() != 0 {
		return uuid.Nil, errors.New("theme commands accept flags only")
	}
	siteID, err := uuid.Parse(c.String("site-id"))
	if err != nil || siteID == uuid.Nil {
		return uuid.Nil, errors.New("site-id must be a nonzero UUID")
	}
	return siteID, nil
}

func themeReference(c *cli.Command) themes.Reference {
	return themes.Reference{ID: c.String("id"), Version: c.String("version")}
}
