package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func privateFilesDirFlag() *cli.StringFlag {
	return &cli.StringFlag{Name: "private-files-dir", Usage: "Root directory for private file blobs",
		Sources: cli.EnvVars("PRESSPROUT_PRIVATE_FILES_DIR")}
}

func downloadMirrorFlag() *cli.StringFlag {
	return &cli.StringFlag{Name: "download-s3-config-file", Usage: "Private JSON settings for the optional protected download mirror",
		Sources: cli.EnvVars("PRESSPROUT_DOWNLOAD_S3_CONFIG_FILE")}
}

func configuredDownloadMirror(c *cli.Command) (*downloads.S3Mirror, error) {
	path := c.String("download-s3-config-file")
	if path == "" {
		return nil, nil
	}
	if c.String("private-files-dir") == "" {
		return nil, errors.New("the download S3 mirror requires a local private-files-dir")
	}
	return downloads.LoadS3Mirror(path)
}

func downloadCommand(output io.Writer) *cli.Command {
	command := &cli.Command{Name: "download", Usage: "Manage private file versions, download packages and grants"}
	for _, sub := range []struct {
		name, usage string
	}{
		{"import", "Stream a local file into the private blob store"},
		{"bundle", "Build an immutable ZIP from selected private file versions"},
		{"recover", "Restore a missing local version from the private S3 mirror"},
		{"package", "Create a package granting access to immutable file versions"},
		{"terms", "Read current or historical download terms and acceptance count"},
		{"set-terms", "Set or remove a package's required download terms"},
		{"password-status", "Show redacted download package password state"},
		{"password", "Set, rotate or clear a package password"},
		{"public", "Publish a bound version at a stable public URL or withdraw the link"},
		{"grant", "Issue or recover an idempotent bearer grant"},
		{"statistics", "Report grant issuance and authorized transfers for one package"},
		{"revoke", "Revoke one grant"},
		{"revoke-package", "Revoke every grant in a package"},
		{"prune-staged", "Remove interrupted private uploads after their grace period"},
	} {
		flags := []cli.Flag{&cli.StringFlag{Name: "site-id", Usage: "Site UUID", Required: true, Sources: cli.EnvVars("PRESSPROUT_SITE_ID")}}
		switch sub.name {
		case "import":
			flags = append(flags, privateFilesDirFlag(), downloadMirrorFlag(),
				&cli.StringFlag{Name: "file", Usage: "Local file path", Required: true},
				&cli.StringFlag{Name: "file-id", Usage: "Existing logical file UUID for a replacement version"},
				&cli.StringFlag{Name: "name", Usage: "Suggested download filename"},
				&cli.StringFlag{Name: "sha256", Usage: "Expected SHA-256 checksum"})
		case "recover":
			flags = append(flags, privateFilesDirFlag(), downloadMirrorFlag(),
				&cli.StringFlag{Name: "version-id", Usage: "File version UUID to recover", Required: true})
		case "bundle":
			flags = append(flags, privateFilesDirFlag(), downloadMirrorFlag(),
				&cli.StringFlag{Name: "name", Usage: "Suggested ZIP filename", Required: true},
				&cli.StringSliceFlag{Name: "version-id", Usage: "File version UUID in archive order, repeatable", Required: true})
		case "package":
			flags = append(flags, &cli.StringFlag{Name: "label", Usage: "Internal package label", Required: true},
				&cli.StringSliceFlag{Name: "version-id", Usage: "File version UUID, repeatable", Required: true},
				&cli.StringFlag{Name: "content-id", Usage: "Pin eligibility to a currently public content item"},
				&cli.StringFlag{Name: "expires-at", Usage: "Optional expiry as an RFC3339 instant"},
				&cli.StringFlag{Name: "terms-file", Usage: "UTF-8 text the recipient must accept before downloading"},
				&cli.Int64Flag{Name: "quota", Usage: "Lifetime grant quota, zero for unlimited"},
				&cli.Int64Flag{Name: "download-limit", Usage: "Maximum GET transfers per issued grant, zero for unlimited"},
				&cli.Int64Flag{Name: "account-download-limit", Usage: "Maximum GET transfers across an account's grants for this package"})
		case "terms":
			flags = append(flags, &cli.StringFlag{Name: "package-id", Usage: "Package UUID", Required: true},
				&cli.Int64Flag{Name: "version", Usage: "Historical terms version (defaults to the current version)", Value: -1})
		case "set-terms":
			flags = append(flags, &cli.StringFlag{Name: "package-id", Usage: "Package UUID", Required: true},
				&cli.StringFlag{Name: "actor-id", Usage: "Site operator UUID", Required: true},
				&cli.Int64Flag{Name: "expected-version", Usage: "Current version from download terms", Required: true},
				&cli.StringFlag{Name: "terms-file", Usage: "UTF-8 terms, or an empty file to remove the requirement", Required: true})
		case "password-status", "password":
			flags = append(flags, downloadPasswordFlags(sub.name == "password")...)
		case "public":
			flags = append(flags, &cli.StringFlag{Name: "package-id", Usage: "Package UUID", Required: true},
				&cli.StringFlag{Name: "version-id", Usage: "Bound file version to make public"},
				&cli.BoolFlag{Name: "withdraw", Usage: "Stop public downloads without revoking private grants"})
		case "grant":
			flags = append(flags,
				&cli.StringFlag{Name: "account-id", Usage: "Enabled site's account UUID for a package with an account download limit"},
				&cli.StringFlag{Name: "package-id", Usage: "Package UUID", Required: true},
				&cli.StringFlag{Name: "version-id", Usage: "File version UUID", Required: true},
				&cli.StringFlag{Name: "idempotency-key", Usage: "Stable key for recovering this grant", Required: true},
				&cli.StringFlag{Name: "grant-key-file", Usage: "File containing 32 to 256 bytes of private key material", Required: true,
					Sources: cli.EnvVars("PRESSPROUT_DOWNLOAD_GRANT_KEY_FILE")},
				&cli.StringFlag{Name: "token-file", Usage: "New file to receive the bearer without printing it", Required: true},
				&cli.DurationFlag{Name: "ttl", Usage: "Grant lifetime, at most 24 hours", Value: 15 * time.Minute})
		case "revoke":
			flags = append(flags, &cli.StringFlag{Name: "grant-id", Usage: "Grant UUID", Required: true})
		case "revoke-package":
			flags = append(flags, &cli.StringFlag{Name: "package-id", Usage: "Package UUID", Required: true})
		case "statistics":
			flags = append(flags, &cli.StringFlag{Name: "package-id", Usage: "Package UUID", Required: true},
				&cli.StringFlag{Name: "from", Usage: "Include events starting at this RFC 3339 instant"},
				&cli.StringFlag{Name: "until", Usage: "Exclude events at or after this RFC 3339 instant"})
		case "prune-staged":
			flags = []cli.Flag{privateFilesDirFlag(),
				&cli.DurationFlag{Name: "older-than", Usage: "Staging grace period, at least one hour", Value: 24 * time.Hour}}
		}
		command.Commands = append(command.Commands, &cli.Command{Name: sub.name, Usage: sub.usage, Flags: flags,
			Action: func(ctx context.Context, c *cli.Command) error { return runDownloadCommand(ctx, c, output) }})
	}
	return command
}

func runDownloadCommand(ctx context.Context, c *cli.Command, output io.Writer) error {
	if c.Name == "prune-staged" {
		count, err := downloads.PruneStaged(ctx, c.String("private-files-dir"), c.Duration("older-than"))
		if err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(map[string]int{"removed_staged_files": count})
	}
	siteID, err := scheduleUUID(c, "site-id")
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
	var result any
	switch c.Name {
	case "import":
		result, err = importDownloadCommand(ctx, c, store, siteID)
	case "bundle":
		if c.NArg() != 0 || c.String("private-files-dir") == "" {
			return errors.New("download bundle requires a private files directory and named flags")
		}
		ids, err := downloadVersionIDs(c)
		if err != nil {
			return err
		}
		mirror, err := configuredDownloadMirror(c)
		if err != nil {
			return err
		}
		file, err := downloads.CreateBundle(ctx, c.String("private-files-dir"), store, siteID, c.String("name"), ids, mirror)
		if err != nil {
			return err
		}
		result = file
	case "recover":
		result, err = recoverDownloadCommand(ctx, c, store, siteID)
	case "package":
		result, err = packageDownloadCommand(ctx, c, store, siteID)
	case "terms", "set-terms":
		result, err = downloadTermsCommand(ctx, c, store, siteID)
	case "password-status", "password":
		result, err = downloadPasswordCommand(ctx, c, store, siteID)
	case "public":
		result, err = publicDownloadCommand(ctx, c, store, siteID)
	case "grant":
		result, err = grantDownloadCommand(ctx, c, store, siteID)
	case "statistics":
		id, idErr := scheduleUUID(c, "package-id")
		if idErr != nil {
			return idErr
		}
		if c.NArg() != 0 || (c.IsSet("from") && c.String("from") == "") || (c.IsSet("until") && c.String("until") == "") {
			return errors.New("download statistics accepts named flags with non-empty values")
		}
		from, until, rangeErr := downloads.StatisticsWindow(c.String("from"), c.String("until"), time.Now())
		if rangeErr != nil {
			return rangeErr
		}
		result, err = store.DownloadPackageStatistics(ctx, siteID, id, from, until)
	case "revoke":
		id, idErr := scheduleUUID(c, "grant-id")
		if idErr != nil {
			return idErr
		}
		err = store.RevokeDownloadGrant(ctx, siteID, id)
		result = map[string]string{"grant_id": id.String(), "state": "revoked"}
	case "revoke-package":
		id, idErr := scheduleUUID(c, "package-id")
		if idErr != nil {
			return idErr
		}
		err = store.RevokeDownloadPackage(ctx, siteID, id)
		result = map[string]string{"package_id": id.String(), "state": "revoked"}
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(result)
}

func importDownloadCommand(ctx context.Context, c *cli.Command, store *storage.Store, siteID uuid.UUID) (storage.PrivateFileVersion, error) {
	dir := c.String("private-files-dir")
	if dir == "" {
		return storage.PrivateFileVersion{}, errors.New("set PRESSPROUT_PRIVATE_FILES_DIR or --private-files-dir")
	}
	var fileID uuid.UUID
	if c.String("file-id") != "" {
		var err error
		fileID, err = scheduleUUID(c, "file-id")
		if err != nil {
			return storage.PrivateFileVersion{}, err
		}
	}
	source, err := os.Open(c.String("file"))
	if err != nil {
		return storage.PrivateFileVersion{}, errors.New("open source file")
	}
	defer source.Close()
	if info, err := source.Stat(); err != nil || !info.Mode().IsRegular() {
		return storage.PrivateFileVersion{}, errors.New("source must be a regular file")
	}
	name := c.String("name")
	if name == "" {
		name = filepath.Base(c.String("file"))
	}
	mirror, err := configuredDownloadMirror(c)
	if err != nil {
		return storage.PrivateFileVersion{}, err
	}
	return downloads.ImportWithMirror(ctx, dir, store, siteID, fileID, name, c.String("sha256"), source, mirror)
}

func recoverDownloadCommand(ctx context.Context, c *cli.Command, store *storage.Store, siteID uuid.UUID) (map[string]string, error) {
	versionID, err := scheduleUUID(c, "version-id")
	if err != nil {
		return nil, err
	}
	mirror, err := configuredDownloadMirror(c)
	if err != nil {
		return nil, err
	}
	if mirror == nil {
		return nil, errors.New("download recovery requires download-s3-config-file")
	}
	version, err := store.PrivateFileBlob(ctx, siteID, versionID)
	if err != nil {
		return nil, err
	}
	if err := mirror.Recover(ctx, c.String("private-files-dir"), siteID, version); err != nil {
		return nil, err
	}
	return map[string]string{"version_id": versionID.String(), "state": "available"}, nil
}

func packageDownloadCommand(ctx context.Context, c *cli.Command, store *storage.Store, siteID uuid.UUID) (map[string]string, error) {
	in := storage.DownloadPackageInput{SiteID: siteID, Label: c.String("label"), Quota: c.Int64("quota"),
		DownloadLimit: c.Int64("download-limit"), AccountDownloadLimit: c.Int64("account-download-limit")}
	var err error
	if c.IsSet("terms-file") {
		in.Terms, err = readBoundedTextFile(c.String("terms-file"), storage.MaxDownloadTermsBytes)
		if err != nil {
			return nil, err
		}
	}
	if c.String("content-id") != "" {
		in.ContentID, err = scheduleUUID(c, "content-id")
		if err != nil {
			return nil, err
		}
	}
	in.Versions, err = downloadVersionIDs(c)
	if err != nil {
		return nil, err
	}
	if raw := c.String("expires-at"); raw != "" {
		in.ExpiresAt, err = time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			return nil, errors.New("expires-at must be an RFC3339 instant")
		}
	}
	id, err := store.CreateDownloadPackage(ctx, in)
	if err != nil {
		return nil, err
	}
	return map[string]string{"package_id": id.String()}, nil
}

func downloadVersionIDs(c *cli.Command) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	for _, raw := range c.StringSlice("version-id") {
		id, err := uuid.Parse(raw)
		if err != nil || id == uuid.Nil {
			return nil, errors.New("version-id must be a nonzero UUID")
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func downloadTermsCommand(ctx context.Context, c *cli.Command, store *storage.Store, site uuid.UUID) (storage.DownloadPackageTerms, error) {
	id, err := scheduleUUID(c, "package-id")
	if err != nil {
		return storage.DownloadPackageTerms{}, err
	}
	if c.Name == "terms" {
		return store.DownloadPackageTerms(ctx, site, id, c.Int64("version"))
	}
	actor, err := scheduleUUID(c, "actor-id")
	if err != nil {
		return storage.DownloadPackageTerms{}, err
	}
	text, err := readBoundedTextFile(c.String("terms-file"), storage.MaxDownloadTermsBytes)
	if err != nil {
		return storage.DownloadPackageTerms{}, err
	}
	return store.SetDownloadPackageTerms(ctx, site, id, actor, c.Int64("expected-version"), text)
}

func publicDownloadCommand(ctx context.Context, c *cli.Command, store *storage.Store, site uuid.UUID) (map[string]string, error) {
	if c.NArg() != 0 || c.Bool("withdraw") == c.IsSet("version-id") {
		return nil, errors.New("download public requires either --version-id or --withdraw")
	}
	pack, err := scheduleUUID(c, "package-id")
	if err != nil {
		return nil, err
	}
	result := map[string]string{"package_id": pack.String(), "state": "withdrawn"}
	var version uuid.UUID
	if !c.Bool("withdraw") {
		version, err = scheduleUUID(c, "version-id")
		if err != nil {
			return nil, err
		}
		result["state"], result["version_id"], result["path"] = "public", version.String(), downloads.PublicPath(pack)
	}
	detail, err := store.DownloadPackage(ctx, site, pack)
	if err != nil {
		return nil, err
	}
	return result, store.SetPublicDownload(ctx, site, pack, version, detail.Revision)
}

func grantDownloadCommand(ctx context.Context, c *cli.Command, store *storage.Store, siteID uuid.UUID) (storage.DownloadGrant, error) {
	accountID, err := optionalUUID(c, "account-id")
	if err != nil {
		return storage.DownloadGrant{}, err
	}
	packageID, err := scheduleUUID(c, "package-id")
	if err != nil {
		return storage.DownloadGrant{}, err
	}
	versionID, err := scheduleUUID(c, "version-id")
	if err != nil {
		return storage.DownloadGrant{}, err
	}
	key, err := readBoundedTextFile(c.String("grant-key-file"), 256)
	if err != nil {
		return storage.DownloadGrant{}, errors.New("read grant key file")
	}
	token, requestDigest, tokenDigest, err := downloads.GrantCredentials([]byte(key), siteID, packageID, c.String("idempotency-key"))
	if err != nil {
		return storage.DownloadGrant{}, err
	}
	path := c.String("token-file")
	if err = availableTokenFile(path, token); err != nil {
		return storage.DownloadGrant{}, err
	}
	var grant storage.DownloadGrant
	if accountID == uuid.Nil {
		grant, err = store.IssueDownloadGrant(ctx, siteID, packageID, versionID, requestDigest, tokenDigest, c.Duration("ttl"))
	} else {
		grant, err = store.IssueAccountDownloadGrant(ctx, siteID, packageID, versionID, accountID, requestDigest, tokenDigest, c.Duration("ttl"))
	}
	if err != nil {
		return storage.DownloadGrant{}, err
	}
	if err = writeGrantToken(path, token); err != nil {
		return storage.DownloadGrant{}, err
	}
	return grant, nil
}

func availableTokenFile(path, token string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("token file must be new or contain this grant's bearer")
	}
	contents, err := readBoundedTextFile(path, len(token)+1)
	if err != nil || !bytes.Equal([]byte(contents), []byte(token+"\n")) {
		return errors.New("token file must be new or contain this grant's bearer")
	}
	return nil
}

func writeGrantToken(path, token string) error {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return errors.New("write token file using the same idempotency key to recover the grant")
	}
	defer root.Close()
	stage := ".grant-" + uuid.NewString()
	file, err := root.OpenFile(stage, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return errors.New("write token file using the same idempotency key to recover the grant")
	}
	defer root.Remove(stage)
	_, writeErr := io.WriteString(file, token+"\n")
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		return errors.New("write token file using the same idempotency key to recover the grant")
	}
	if err = root.Link(stage, filepath.Base(path)); errors.Is(err, os.ErrExist) {
		return availableTokenFile(path, token)
	}
	if err != nil {
		return errors.New("write token file using the same idempotency key to recover the grant")
	}
	return nil
}
