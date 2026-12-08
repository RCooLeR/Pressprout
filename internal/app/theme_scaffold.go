package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"

	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/themes"
	bundledthemes "github.com/RCooLeR/Pressprout/themes"
)

func scaffoldThemeCommand(output io.Writer) *cli.Command {
	return &cli.Command{
		Name: "scaffold", Usage: "Create an editable theme package from the bundled starter",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "id", Usage: "Theme ID for the new package", Required: true},
			&cli.StringFlag{Name: "output", Usage: "New theme package directory under an existing parent", Required: true},
		},
		Action: func(_ context.Context, c *cli.Command) error {
			if c.NArg() != 0 {
				return errors.New("theme scaffold accepts no positional arguments")
			}
			directory := c.String("output")
			if directory == "" {
				return errors.New("theme scaffold output directory is required")
			}
			directory, err := filepath.Abs(directory)
			if err != nil {
				return err
			}
			id := c.String("id")
			if err := themes.Scaffold(bundledthemes.Starter(), id, directory); err != nil {
				return err
			}
			return json.NewEncoder(output).Encode(struct {
				ID      string `json:"id"`
				Version string `json:"version"`
				Output  string `json:"output"`
			}{ID: id, Version: themes.ScaffoldVersion, Output: directory})
		},
	}
}
