package app

import (
	"context"
	"encoding/json"
	"io"

	"github.com/urfave/cli/v3"
	"github.com/RCooLeR/Pressprout/internal/themes"
)

func themeCapabilitiesCommand(output io.Writer) *cli.Command {
	return &cli.Command{
		Name: "capabilities", Usage: "List the theme API and supported required capabilities",
		Action: func(context.Context, *cli.Command) error {
			return json.NewEncoder(output).Encode(struct {
				ThemeAPI     string              `json:"theme_api"`
				Capabilities []themes.Capability `json:"capabilities"`
			}{ThemeAPI: themes.HostVersion, Capabilities: themes.Capabilities()})
		},
	}
}

func themeInspectCommand(output io.Writer) *cli.Command {
	return &cli.Command{
		Name: "inspect", Usage: "Validate a prepared source and its installed parents without installing",
		Flags: []cli.Flag{
			themesDirFlag(),
			&cli.StringFlag{Name: "source", Usage: "Prepared theme directory", Required: true},
		},
		Action: func(_ context.Context, c *cli.Command) error {
			repository, err := themeRepository(c)
			if err != nil {
				return err
			}
			report, err := repository.Inspect(c.String("source"))
			if err != nil {
				return err
			}
			return json.NewEncoder(output).Encode(report)
		},
	}
}
