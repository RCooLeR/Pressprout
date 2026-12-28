package app

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/quality"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type qualityCursor struct {
	Site     uuid.UUID `json:"site_id"`
	Host     uuid.UUID `json:"host_id"`
	Actor    uuid.UUID `json:"actor_id"`
	Origin   string    `json:"public_origin"`
	After    uuid.UUID `json:"after,omitzero"`
	Complete bool      `json:"complete"`
}

func qualityCommand(output io.Writer) *cli.Command {
	cmd := &cli.Command{Name: "sweep", Usage: "Check saved editions in batches and reconcile the editorial quality queue",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "site-id", Required: true, Sources: cli.EnvVars("PRESSPROUT_SITE_ID")},
			&cli.StringFlag{Name: "host-id", Required: true, Sources: cli.EnvVars("PRESSPROUT_HOST_ID")},
			&cli.StringFlag{Name: "actor-id", Required: true, Usage: "Site account whose edit and read scopes apply to the sweep"},
			&cli.StringFlag{Name: "public-origin", Required: true, Sources: cli.EnvVars("PRESSPROUT_PUBLIC_ORIGIN")},
			&cli.StringFlag{Name: "checkpoint", Usage: "Private checkpoint file for resuming this sweep"},
			&cli.IntFlag{Name: "page-size", Value: 25, Usage: "Drafts per checkpoint, from 1 to 100"},
			&cli.DurationFlag{Name: "every", Usage: "Repeat after this interval; zero runs one pass"},
			&cli.BoolFlag{Name: "changed-only", Usage: "Process up to page-size saved drafts from the durable change queue per pass"},
			&cli.StringFlag{Name: "theme-dir", Sources: cli.EnvVars("PRESSPROUT_THEME_DIR")},
			themesDirFlag(), privateFilesDirFlag(),
		}, Action: func(ctx context.Context, c *cli.Command) error { return runQualitySweep(ctx, c, output) }}
	return &cli.Command{Name: "quality", Usage: "Manage content quality checks", Commands: []*cli.Command{cmd}}
}

func runQualitySweep(ctx context.Context, c *cli.Command, output io.Writer) error {
	site, err := scheduleUUID(c, "site-id")
	if err != nil {
		return err
	}
	host, err := scheduleUUID(c, "host-id")
	if err != nil {
		return err
	}
	actor, err := scheduleUUID(c, "actor-id")
	if err != nil {
		return err
	}
	size, every := c.Int("page-size"), c.Duration("every")
	if c.NArg() != 0 || size < 1 || size > 100 || (every != 0 && every < time.Minute) {
		return errors.New("quality sweep accepts named flags, 1 to 100 drafts per page and a repeat interval of at least one minute")
	}
	origin, err := httpserver.ParseOrigin(c.String("public-origin"))
	if err != nil {
		return err
	}
	cursor := qualityCursor{Site: site, Host: host, Actor: actor, Origin: origin.String()}
	checkpoint := c.String("checkpoint")
	if c.Bool("changed-only") && c.IsSet("checkpoint") {
		return errors.New("changed-only quality sweeps use the database queue instead of a checkpoint file")
	}
	if err := loadQualityCursor(checkpoint, &cursor); err != nil {
		return err
	}
	store, err := openContentStore(ctx, c)
	if err != nil {
		return err
	}
	defer store.Close()
	handler, err := newSiteHandler(ctx, site, host, store, commandRegistry(c), siteConfig{pages: commandPages(c), public: origin.String(), themeDir: c.String("theme-dir"),
		themesDir: c.String("themes-dir"), privateFiles: c.String("private-files-dir")})
	if err != nil {
		return err
	}
	check := quality.HandlerChecker(handler, origin)
	out := json.NewEncoder(output)
	if c.Bool("changed-only") {
		return runChangedQuality(ctx, store, site, actor, origin, check, size, every, out)
	}
	return runFullQuality(ctx, store, origin, check, size, every, checkpoint, cursor, out)
}

type qualityPassReceipt struct {
	Checked           int  `json:"checked"`
	Changed           int  `json:"changed_during_check"`
	Unchecked         int  `json:"unchecked_links"`
	UncheckedSections int  `json:"unchecked_sections"`
	Complete          bool `json:"pass_complete"`
	Paused            bool `json:"paused,omitempty"`
}

// runFullQuality pauses a repeating sweep while the quality module is off and
// resumes from the cursor, which keeps the last article it reconciled.
func runFullQuality(ctx context.Context, store *storage.Store, origin *url.URL, check quality.LinkChecker, size int,
	every time.Duration, checkpoint string, cursor qualityCursor, output *json.Encoder) error {
	for {
		receipt, err := fullQualityBatch(ctx, store, origin, check, size, &cursor)
		receipt.Paused = errors.Is(err, storage.ErrModuleDisabled)
		if err != nil && !receipt.Paused {
			return err
		}
		if err := saveQualityCursor(checkpoint, cursor); err != nil {
			return err
		}
		if err := output.Encode(receipt); err != nil {
			return err
		}
		if !cursor.Complete && !receipt.Paused {
			continue
		}
		if err := nextQualityPass(ctx, every, receipt.Paused); err != nil || every == 0 {
			return err
		}
	}
}

// nextQualityPass waits for the next pass. A single pass that the module
// switch cut short reports it, as starting the command would.
func nextQualityPass(ctx context.Context, every time.Duration, paused bool) error {
	if every == 0 {
		if paused {
			return moduleOffError(builtinmodules.Quality)
		}
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(every):
		return nil
	}
}

func fullQualityBatch(ctx context.Context, store *storage.Store, origin *url.URL, check quality.LinkChecker, size int,
	cursor *qualityCursor) (qualityPassReceipt, error) {
	var receipt qualityPassReceipt
	if cursor.Complete {
		cursor.After, cursor.Complete = uuid.Nil, false
	}
	scope, err := store.QualitySweepScope(ctx, cursor.Site, cursor.Actor)
	if err != nil {
		return receipt, err
	}
	items, err := store.EditorialList(ctx, scope, cursor.After, size+1)
	if err != nil {
		return receipt, err
	}
	for _, item := range items[:min(size, len(items))] {
		report, err := sweepQualityArticle(ctx, store, cursor.Site, cursor.Actor, origin, check, item)
		if errors.Is(err, storage.ErrConflict) || errors.Is(err, storage.ErrNotFound) {
			// A concurrent save or trash change invalidates this snapshot.
			// The next pass sees the replacement without closing its findings.
			receipt.Changed++
		} else if err != nil {
			return receipt, err
		} else {
			receipt.Checked++
			receipt.Unchecked += report.UncheckedLinks
			receipt.UncheckedSections += report.UncheckedSections
		}
		cursor.After = item.ContentID
	}
	cursor.Complete = len(items) <= size
	receipt.Complete = cursor.Complete
	return receipt, nil
}

func sweepQualityArticle(ctx context.Context, store *storage.Store, site, actor uuid.UUID, origin *url.URL,
	check quality.LinkChecker, item storage.EditorialItem) (quality.Report, error) {
	report, findings, err := analyzeQualityArticle(ctx, store, site, origin, check, item)
	if err != nil {
		return quality.Report{}, err
	}
	_, err = store.ReconcileContentQuality(ctx, storage.QualityCheck{
		SiteID: site, ContentID: item.ContentID, ActorID: actor, Revision: item.DraftRevision,
		ExpectedVersion: item.Version, CompleteRules: report.CompleteRules, Findings: findings, ClearedLinks: report.ClearedLinks, UncheckedOccurrences: report.UncheckedOccurrences,
	})
	return report, err
}

func analyzeQualityArticle(ctx context.Context, store *storage.Store, site uuid.UUID, origin *url.URL,
	check quality.LinkChecker, item storage.EditorialItem) (quality.Report, []storage.QualityCandidate, error) {
	draft, err := store.QualityDraft(ctx, storage.EditorialScope{SiteID: site, Reach: storage.EverythingReach(), Locale: item.Locale}, item.ContentID, item.DraftRevision)
	if err != nil {
		return quality.Report{}, nil, err
	}
	page := *origin
	if item.Path != nil {
		// Publication paths are stored as decoded paths (URL.Path semantics).
		page.Path = *item.Path
	}
	report, err := quality.AnalyzeAll(ctx, quality.Document(draft), &page, check)
	if err != nil {
		return quality.Report{}, nil, err
	}
	findings := make([]storage.QualityCandidate, 0, len(report.Findings))
	for _, finding := range report.Findings {
		findings = append(findings, storage.QualityCandidate(finding))
	}
	return report, findings, nil
}

func loadQualityCursor(path string, cursor *qualityCursor) error {
	if path == "" {
		return nil
	}
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, 4097))
	var saved qualityCursor
	if err != nil || len(raw) > 4096 || jsonv2.Unmarshal(raw, &saved, jsonv2.RejectUnknownMembers(true)) != nil ||
		saved.Site != cursor.Site || saved.Host != cursor.Host || saved.Actor != cursor.Actor || saved.Origin != cursor.Origin {
		return errors.New("invalid quality checkpoint or different site, host, origin or account")
	}
	*cursor = saved
	return nil
}

// Publishing the cursor after a whole page makes a process interruption
// repeat at most that page. Finding identities make replay idempotent.
func saveQualityCursor(path string, cursor qualityCursor) error {
	if path == "" {
		return nil
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".pressprout-quality-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err = json.NewEncoder(file).Encode(cursor); err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
