package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func downloadPasswordFlags(write bool) []cli.Flag {
	flags := []cli.Flag{&cli.StringFlag{Name: "package-id", Usage: "Package UUID", Required: true}}
	if write {
		flags = append(flags,
			&cli.StringFlag{Name: "password-file", Usage: "Local file containing one package password"},
			&cli.BoolFlag{Name: "clear", Usage: "Remove the package password"},
			&cli.Int64Flag{Name: "expected-version", Usage: "Current version from download password-status, zero for unset", Required: true})
	}
	return flags
}

func downloadPasswordCommand(ctx context.Context, c *cli.Command, store *storage.Store, site uuid.UUID) (storage.DownloadPackagePasswordStatus, error) {
	if c.NArg() != 0 {
		return storage.DownloadPackagePasswordStatus{}, errors.New("download password commands accept named flags")
	}
	pack, err := scheduleUUID(c, "package-id")
	if err != nil {
		return storage.DownloadPackagePasswordStatus{}, err
	}
	if c.Name == "password-status" {
		return store.DownloadPackagePasswordStatus(ctx, site, pack)
	}
	if c.Bool("clear") == c.IsSet("password-file") {
		return storage.DownloadPackagePasswordStatus{}, errors.New("supply exactly one of --password-file or --clear")
	}
	var verifier string
	if !c.Bool("clear") {
		secret, err := readAccountPassword(c.String("password-file"))
		if err != nil {
			return storage.DownloadPackagePasswordStatus{}, errors.New("read a single package password from the file")
		}
		verifier, err = access.NewPasswordVerifier(secret)
		if err != nil {
			return storage.DownloadPackagePasswordStatus{}, err
		}
	}
	status, err := store.SetDownloadPackagePassword(ctx, site, pack, c.Int64("expected-version"), verifier)
	if errors.Is(err, storage.ErrConflict) {
		return storage.DownloadPackagePasswordStatus{}, fmt.Errorf("%w: reload the policy with download password-status", err)
	}
	return status, err
}
