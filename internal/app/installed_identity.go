package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func installedSiteFlag() cli.Flag {
	return &cli.StringFlag{Name: "site-id", Usage: "Site UUID (defaults to the installed site)", Sources: cli.EnvVars("PRESSPROUT_SITE_ID")}
}

func publicationHostFlag() cli.Flag {
	return &cli.StringFlag{Name: "host-id", Usage: "Publication host UUID for an explicit site", Sources: cli.EnvVars("PRESSPROUT_HOST_ID")}
}

// An absent flag allows lookup of the installation receipt. An explicitly
// supplied empty or invalid value is an operator error, including in the environment.
func optionalUUID(c *cli.Command, flag string) (uuid.UUID, error) {
	if c.IsSet(flag) {
		return scheduleUUID(c, flag)
	}
	return uuid.Nil, nil
}

func installedIdentity(ctx context.Context, store *storage.Store, flags string) (storage.InstalledSite, error) {
	site, err := store.InstalledSite(ctx)
	if errors.Is(err, storage.ErrNotFound) {
		return site, fmt.Errorf("no site initialized with site init; supply %s for a manually configured site", flags)
	}
	return site, err
}

// The public server and its indexer must address the same site and host. Never
// join an explicit site to a host taken from a different installation.
func publicationIdentity(ctx context.Context, c *cli.Command, store *storage.Store) (uuid.UUID, uuid.UUID, error) {
	if !c.IsSet("site-id") && !c.IsSet("host-id") {
		site, err := installedIdentity(ctx, store, "--site-id and --host-id")
		return site.SiteID, site.HostID, err
	}
	if !c.IsSet("site-id") || !c.IsSet("host-id") {
		return uuid.Nil, uuid.Nil, errors.New("supply both --site-id and --host-id to select a publication host")
	}
	site, err := scheduleUUID(c, "site-id")
	if err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	host, err := scheduleUUID(c, "host-id")
	return site, host, err
}
