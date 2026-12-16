package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

const webhookKeyName = "webhook-secrets.key"

func loadWebhookKey(path string) ([]byte, error) {
	raw, err := readBoundedTextFile(path, 66)
	if err != nil {
		return nil, errors.New("cannot read webhook encryption key file")
	}
	key, err := hex.DecodeString(strings.TrimSuffix(strings.TrimSuffix(raw, "\n"), "\r"))
	if err != nil || len(key) != 32 {
		return nil, errors.New("webhook encryption key file must contain 64 hexadecimal digits")
	}
	return key, nil
}

// Publish only a complete key. Concurrent first starts must all load the
// same winning file, even if serve and worker run in separate processes.
func publishWebhookKey(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	pending, err := os.CreateTemp(dir, ".webhook-key-*")
	if err != nil {
		return err
	}
	defer os.Remove(pending.Name())
	var key [32]byte
	rand.Read(key[:])
	defer clear(key[:])
	_, err = pending.WriteString(hex.EncodeToString(key[:]) + "\n")
	if err == nil {
		err = pending.Sync()
	}
	if err = errors.Join(err, pending.Close()); err != nil {
		return err
	}
	err = os.Link(pending.Name(), filepath.Join(dir, webhookKeyName))
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	return err
}

func prepareWebhookSecrets(ctx context.Context, c *cli.Command, store *storage.Store) error {
	path := c.String("webhook-secret-key-file")
	if path == "" {
		dir := c.String("private-files-dir")
		if dir == "" {
			return nil
		}
		path = filepath.Join(dir, webhookKeyName)
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			sealed, checkErr := store.HasSealedWebhookSecrets(ctx)
			if checkErr != nil {
				return checkErr
			}
			// Recheck after querying the database in case a peer just created it.
			if !sealed {
				if err := publishWebhookKey(dir); err != nil {
					return errors.New("cannot create a webhook encryption key in private storage")
				}
			}
			info, err = os.Lstat(path)
		}
		if err != nil || !info.Mode().IsRegular() {
			return errors.New("restore webhook-secrets.key in private storage or set --webhook-secret-key-file")
		}
	}
	key, err := loadWebhookKey(path)
	if err != nil {
		return err
	}
	store.SetWebhookSecretKey(key)
	clear(key)
	return store.PrepareWebhookSecrets(ctx)
}
