package app

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"os"

	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func contentSyndicationCommand(output io.Writer) *cli.Command {
	command := &cli.Command{Name: "syndication", Usage: "Sign public updates or review a destination subscription"}
	for _, mode := range []string{"keygen", "register", "identity", "export", "review"} {
		sub := &cli.Command{Name: mode, Action: func(ctx context.Context, c *cli.Command) error {
			return runContentSyndication(ctx, c, output)
		}}
		if mode != "keygen" {
			sub.Flags = append(sub.Flags, &cli.StringFlag{Name: "site-id", Required: true}, &cli.StringFlag{Name: "actor-id", Required: true})
		}
		if mode == "keygen" || mode == "register" || mode == "export" {
			sub.Flags = append(sub.Flags, &cli.StringFlag{Name: "key-file", Required: true, Usage: "Private Ed25519 seed file"})
		}
		if mode == "export" || mode == "review" {
			sub.Flags = append(sub.Flags, &cli.StringFlag{Name: "content-id", Required: true})
		}
		if mode == "export" {
			sub.Flags = append(sub.Flags, &cli.StringFlag{Name: "output", Required: true, Usage: "New local signed proposal file"})
		}
		if mode == "review" {
			sub.Flags = append(sub.Flags, &cli.StringFlag{Name: "file", Required: true, Usage: "Local receiver action JSON"})
		}
		command.Commands = append(command.Commands, sub)
	}
	return command
}

func runContentSyndication(ctx context.Context, c *cli.Command, output io.Writer) error {
	if c.Name == "keygen" {
		_, key, err := ed25519.GenerateKey(nil)
		if err != nil {
			return err
		}
		seed := key.Seed()
		defer clear(seed)
		defer clear(key)
		return createSyndicationKeyFile(c.String("key-file"), seed)
	}
	site, err := scheduleUUID(c, "site-id")
	if err != nil {
		return err
	}
	actor, err := scheduleUUID(c, "actor-id")
	if err != nil {
		return err
	}
	var key ed25519.PrivateKey
	if c.IsSet("key-file") {
		key, err = readSyndicationKeyFile(c.String("key-file"))
		if err != nil {
			return err
		}
		defer clear(key)
	}
	store, err := openCommandStore(ctx, c)
	if err != nil {
		return err
	}
	defer store.Close()
	encoder := json.NewEncoder(output)
	switch c.Name {
	case "register":
		identity, err := store.RegisterSyndicationKey(ctx, site, actor, key.Public().(ed25519.PublicKey))
		if err != nil {
			return err
		}
		return encoder.Encode(identity)
	case "identity":
		identity, err := store.SyndicationIdentity(ctx, site, actor)
		if err != nil {
			return err
		}
		return encoder.Encode(identity)
	}
	id, err := scheduleUUID(c, "content-id")
	if err != nil {
		return err
	}
	if c.Name == "export" {
		update, err := store.ExportSyndicationUpdate(ctx, site, actor, id, key)
		if err != nil {
			return err
		}
		name := c.String("output")
		file, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		if err := errors.Join(json.NewEncoder(file).Encode(update), file.Close()); err != nil {
			return errors.Join(err, os.Remove(name))
		}
		return encoder.Encode(struct {
			Generation int64  `json:"generation"`
			Kind       string `json:"kind"`
		}{update.Generation, update.Kind})
	}
	file, err := os.Open(c.String("file"))
	if err != nil {
		return err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, storage.MaxSyndicationRequestBytes+1))
	if err != nil || len(data) > storage.MaxSyndicationRequestBytes {
		return storage.ErrInvalid
	}
	var input storage.SyndicationInput
	if err := jsonv2.Unmarshal(data, &input, jsonv2.RejectUnknownMembers(true)); err != nil {
		return storage.ErrInvalid
	}
	input.SiteID, input.ActorID, input.ContentID = site, actor, id
	result, err := store.Syndication(ctx, input)
	if err != nil {
		return err
	}
	return encoder.Encode(result)
}

func readSyndicationKeyFile(path string) (ed25519.PrivateKey, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, storage.ErrSyndicationUnavailable
	}
	defer file.Close()
	if !restrictedSyndicationKeyFile(file) {
		return nil, storage.ErrSyndicationUnavailable
	}
	seed, err := io.ReadAll(io.LimitReader(file, ed25519.SeedSize+1))
	defer clear(seed)
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, storage.ErrSyndicationUnavailable
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func writeSyndicationKeyFile(file *os.File, path string, seed []byte) error {
	_, err := file.Write(seed)
	if err := errors.Join(err, file.Close()); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}
