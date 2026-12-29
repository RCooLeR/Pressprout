package app

import (
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/aiorigin"
	"github.com/RCooLeR/Pressprout/internal/imagegen"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Image generation can run independently of the editorial text model. A
// missing or stopped daemon leaves ordinary publishing and job history usable.
func configuredImageGeneration(c *cli.Command, store *storage.Store, site uuid.UUID) (*imagegen.Service, error) {
	if !c.IsSet("ai-image-model-file") && !c.IsSet("ai-image-provider-id") && !c.IsSet("ai-image-origin") && !c.IsSet("ai-image-daily-limit") {
		return nil, nil
	}
	id, err := uuid.Parse(c.String("ai-image-provider-id"))
	file, directory := c.String("ai-image-model-file"), c.String("private-files-dir")
	if err != nil || id == uuid.Nil || file == "" || directory == "" || c.String("admin-origin") == "" {
		return nil, errors.New("image generation requires admin-origin, private-files-dir, ai-image-model-file and a nonzero ai-image-provider-id UUID")
	}
	config, err := readBoundedTextFile(file, 16<<10)
	if err != nil {
		return nil, fmt.Errorf("read image model selection: %w", err)
	}
	origin := c.String("ai-image-origin")
	if origin == "" {
		origin = "http://127.0.0.1:1234"
	}
	provider, err := imagegen.NewLocal(origin, config)
	if err != nil {
		return nil, fmt.Errorf("configure image generator: %w", err)
	}
	key, err := aiorigin.ReadKey(c.String("ai-image-key-file"))
	if err != nil {
		return nil, fmt.Errorf("configure image generator: %w", err)
	}
	provider.Authorize(key)
	dailyLimit := store.Limits().AIImageDailyLimit
	return imagegen.NewService(store, site, id, directory, dailyLimit, provider)
}
