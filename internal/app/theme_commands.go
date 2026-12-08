package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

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
				Action: changeTheme(output, false),
			},
			{
				Name: "rollback", Usage: "Restore the previous theme or the built-in theme",
				Flags:  []cli.Flag{themesDirFlag(), siteFlag(), expectedFlag()},
				Action: changeTheme(output, true),
			},
		},
	}
}

func changeTheme(output io.Writer, rollback bool) cli.ActionFunc {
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
		ref := themeReference(c)
		next := &ref
		if rollback {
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
