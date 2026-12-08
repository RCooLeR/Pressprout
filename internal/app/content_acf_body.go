package app

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"os"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/importer"
)

func contentACFBodyCommand(output io.Writer) *cli.Command {
	return &cli.Command{Name: "acf-body", Usage: "Review selected WordPress ACF prose and optionally save it as a new draft",
		Flags: []cli.Flag{installedSiteFlag(),
			&cli.StringFlag{Name: "content-id", Required: true, Usage: "Imported article UUID"},
			&cli.StringFlag{Name: "actor-id", Required: true, Usage: "Site operator UUID"},
			&cli.Int64Flag{Name: "expected-version", Required: true, Usage: "Current version from content status"},
			&cli.StringFlag{Name: "fields-file", Required: true, Usage: "JSON file containing the ordered fields to promote"},
			&cli.StringFlag{Name: "acf", Usage: "Original ACF Local JSON for fields with missing source references"},
			&cli.BoolFlag{Name: "apply", Usage: "Save the reviewed proposal to the draft"},
		},
		Action: func(ctx context.Context, c *cli.Command) error { return runContentACFBody(ctx, c, output) },
	}
}

func runContentACFBody(ctx context.Context, c *cli.Command, output io.Writer) error {
	expected := c.Int64("expected-version")
	if c.NArg() != 0 || expected < 1 {
		return errors.New("acf-body requires named flags and a positive expected version")
	}
	id, err := scheduleUUID(c, "content-id")
	if err != nil {
		return err
	}
	actor, err := scheduleUUID(c, "actor-id")
	if err != nil {
		return err
	}
	raw, err := readBoundedTextFile(c.String("fields-file"), importer.MaxACFBodyRequestBytes)
	if err != nil {
		return errors.New("could not read bounded ACF body selection file")
	}
	var in importer.ACFBodyReviewInput
	if err := jsonv2.Unmarshal([]byte(raw), &in, jsonv2.RejectUnknownMembers(true)); err != nil {
		return errors.New("invalid ACF body selection document")
	}
	var groups []importer.ACFGroup
	if c.IsSet("acf") {
		if len(in.ACF) > 0 {
			return errors.New("supply Local JSON either in the selection file or with --acf")
		}
		file, err := os.Open(c.String("acf"))
		if err != nil {
			return errors.New("could not open ACF Local JSON")
		}
		defer file.Close()
		groups, err = importer.ReadACFBodySchema(file)
		if err != nil {
			return err
		}
	} else if len(in.ACF) > 0 {
		groups, err = importer.ReadACFBodySchema(bytes.NewReader(in.ACF))
		if err != nil {
			return err
		}
	}
	store, err := openContentStore(ctx, c)
	if err != nil {
		return err
	}
	defer store.Close()
	site, err := optionalUUID(c, "site-id")
	if err != nil {
		return err
	}
	if site == uuid.Nil {
		installed, err := installedIdentity(ctx, store, "--site-id")
		if err != nil {
			return err
		}
		site = installed.SiteID
	}
	var review importer.ACFBodyReview
	apply := c.Bool("apply")
	snap, err := store.ReviewOperatorDraftBody(ctx, site, actor, id, expected, apply, func(body json.RawMessage) json.RawMessage {
		review = importer.PreviewACFBodyWithSchema(body, in.Fields, groups)
		return review.Body
	})
	if err != nil {
		return err
	}
	// Never print the proposed document: it carries the original opaque WXR
	// block, which can contain unrelated source metadata and private values.
	review.Body = nil
	receipt := struct {
		importer.ACFBodyReview
		ContentID uuid.UUID `json:"content_id"`
		Revision  int64     `json:"revision"`
		Version   int64     `json:"version"`
		Applied   bool      `json:"applied"`
	}{review, id, snap.Revision, snap.Version, apply && review.Held == ""}
	if err := json.NewEncoder(output).Encode(receipt); err != nil {
		return err
	}
	if review.Held != "" {
		return errors.New("ACF body conversion needs review")
	}
	return nil
}
