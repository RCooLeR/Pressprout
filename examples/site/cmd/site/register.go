package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"strings"

	"github.com/RCooLeR/Pressprout/pkg/extension"
)

//go:embed module.json
var moduleFiles embed.FS

func register(builder *extension.Builder) error {
	return builder.ModuleWithHandlers(moduleFiles, extension.Handlers{
		Renderers: map[string]extension.BlockRenderer{"example.callout": renderCallout},
	})
}

// renderCallout returns plain text; the host escapes it for the active theme.
func renderCallout(ctx context.Context, input extension.BlockInput) (extension.BlockOutput, error) {
	if err := ctx.Err(); err != nil {
		return extension.BlockOutput{}, err
	}
	var attributes struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(input.Attributes, &attributes); err != nil {
		return extension.BlockOutput{}, err
	}
	text := strings.TrimSpace(attributes.Text)
	if text == "" {
		return extension.BlockOutput{}, errors.New("callout requires text")
	}
	return extension.BlockOutput{Text: text}, nil
}
