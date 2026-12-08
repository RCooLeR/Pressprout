package app

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// The receipt identifies unresolved source articles without copying any author
// names or discussion text into an operator's logs.
type discussionReceipt struct {
	Articles           int               `json:"articles"`
	Open               int               `json:"open"`
	Closed             int               `json:"closed"`
	Comments           int               `json:"comments"`
	AppliedArticles    int               `json:"applied_articles"`
	Created            int               `json:"created"`
	Updated            int               `json:"updated"`
	Unchanged          int               `json:"unchanged"`
	Preserved          int               `json:"locally_moderated_preserved"`
	UnmappedArticles   int               `json:"unmapped_articles"`
	UnmappedComments   int               `json:"unmapped_comments"`
	ConflictedArticles int               `json:"conflicted_articles"`
	Issues             []discussionIssue `json:"issue_examples,omitempty"`
}

type discussionIssue struct {
	PostID int64  `json:"post_id"`
	Reason string `json:"reason"`
}

func wordpressDiscussionCommand(output io.Writer) *cli.Command {
	return &cli.Command{
		Name: "discussion", Usage: "Validate WordPress discussion threads or import them into previously mapped articles",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "wxr", Required: true, Usage: "Local WordPress WXR file"},
			&cli.BoolFlag{Name: "apply", Usage: "Store comments and discussion settings, making approved comments visible on published articles"},
			&cli.StringFlag{Name: "site-id", Usage: "Destination site UUID for apply"},
			&cli.StringFlag{Name: "source-key", Usage: "Same source_key used for the article import"},
		},
		Action: func(ctx context.Context, c *cli.Command) error { return runWordPressDiscussion(ctx, c, output) },
	}
}

func runWordPressDiscussion(ctx context.Context, c *cli.Command, output io.Writer) error {
	if c.NArg() != 0 {
		return errors.New("supply the discussion export through --wxr")
	}
	apply, source := c.Bool("apply"), c.String("source-key")
	var site uuid.UUID
	var err error
	if apply {
		if site, err = scheduleUUID(c, "site-id"); err != nil {
			return err
		}
		if !storage.ValidWordPressSourceKey(source) {
			return errors.New("supply the article import's source_key through --source-key")
		}
	}
	file, err := os.Open(c.String("wxr"))
	if err != nil {
		return errors.New("could not open discussion WXR")
	}
	defer file.Close()

	// An invalid reply near the end of an export must not leave earlier
	// threads committed. Stage just the normalized fields in a private file.
	// This also prevents a changing input file from bypassing the validation
	// pass, without holding the complete export in memory.
	var staged *os.File
	var buffer *bufio.Writer
	var encoder *json.Encoder
	if apply {
		staged, err = os.CreateTemp("", "pressprout-discussion-*")
		if err != nil {
			return errors.New("could not stage discussion import")
		}
		defer os.Remove(staged.Name())
		defer staged.Close()
		buffer = bufio.NewWriter(staged)
		encoder = json.NewEncoder(buffer)
	}
	var report discussionReceipt
	err = importer.ReadWordPressDiscussion(file, func(article importer.WordPressDiscussionArticle) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		report.Articles++
		report.Comments += len(article.Entries)
		switch article.CommentStatus {
		case "open":
			report.Open++
		case "closed":
			report.Closed++
		}
		if encoder != nil {
			return encoder.Encode(article)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !apply {
		return json.NewEncoder(output).Encode(report)
	}
	if err := buffer.Flush(); err != nil {
		return err
	}
	if _, err := staged.Seek(0, io.SeekStart); err != nil {
		return err
	}
	store, err := openContentStore(ctx, c)
	if err != nil {
		return err
	}
	defer store.Close()
	err = applyStagedDiscussion(ctx, store, site, source, staged, &report)
	return errors.Join(err, json.NewEncoder(output).Encode(report))
}

func applyStagedDiscussion(ctx context.Context, store *storage.Store, site uuid.UUID, source string, staged io.Reader, report *discussionReceipt) error {
	decoder := json.NewDecoder(staged)
	for {
		var article importer.WordPressDiscussionArticle
		err := decoder.Decode(&article)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		snapshot := storage.DiscussionSnapshot{
			SiteID: site, SourceKey: source, ExternalID: article.PostID, CommentStatus: article.CommentStatus,
			Comments: make([]storage.DiscussionSourceComment, 0, len(article.Entries)),
		}
		for _, entry := range article.Entries {
			snapshot.Comments = append(snapshot.Comments, storage.DiscussionSourceComment{
				ExternalID: entry.ID, ParentExternalID: entry.ParentID, CreatedAt: entry.CreatedAt,
				AuthorName: entry.Author, Body: entry.Body, Kind: storage.DiscussionKind(entry.Kind), Status: storage.DiscussionStatus(entry.Status),
			})
		}
		result, err := store.ImportDiscussion(ctx, snapshot)
		var reason string
		switch {
		case errors.Is(err, storage.ErrNotFound):
			report.UnmappedArticles++
			report.UnmappedComments += len(snapshot.Comments)
			// WXR also assigns open/closed to attachments and menu records.
			// Only missing articles with actual comments need reconciliation.
			if len(snapshot.Comments) > 0 {
				reason = "unmapped_comments"
			}
		case errors.Is(err, storage.ErrConflict), errors.Is(err, storage.ErrImportEdited):
			report.ConflictedArticles++
			reason = "target_conflict"
		case err != nil:
			return fmt.Errorf("apply discussion for source post %d: %w", article.PostID, err)
		default:
			report.AppliedArticles++
			report.Created += result.Created
			report.Updated += result.Updated
			report.Unchanged += result.Unchanged
			report.Preserved += result.Preserved
		}
		if reason != "" && len(report.Issues) < 100 {
			report.Issues = append(report.Issues, discussionIssue{PostID: article.PostID, Reason: reason})
		}
	}
	if report.UnmappedComments > 0 || report.ConflictedArticles > 0 {
		return importer.ErrUnreconciled
	}
	return nil
}
