package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/quality"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type qualityWorkReceipt struct {
	Claimed           int  `json:"claimed"`
	Checked           int  `json:"checked"`
	Deferred          int  `json:"retry_deferred"`
	Changed           int  `json:"changed_during_check"`
	Failed            int  `json:"failed_checks"`
	UncheckedLinks    int  `json:"unchecked_links"`
	UncheckedSections int  `json:"unchecked_sections"`
	ReadyDrained      bool `json:"ready_drained"`
	Paused            bool `json:"paused,omitempty"`
}

func runChangedQuality(ctx context.Context, store *storage.Store, site, actor uuid.UUID, origin *url.URL,
	check quality.LinkChecker, size int, every time.Duration, output *json.Encoder) error {
	for {
		report, err := changedQualityBatch(ctx, store, site, actor, origin, check, size)
		report.Paused = errors.Is(err, storage.ErrModuleDisabled)
		if err != nil && !report.Paused {
			return err
		}
		if err := output.Encode(report); err != nil {
			return err
		}
		if err := nextQualityPass(ctx, every, report.Paused); err != nil || every == 0 {
			return err
		}
	}
}

func changedQualityBatch(ctx context.Context, store *storage.Store, site, actor uuid.UUID, origin *url.URL,
	check quality.LinkChecker, size int) (qualityWorkReceipt, error) {
	var report qualityWorkReceipt
	for range size {
		work, err := store.ClaimContentQualityWork(ctx, site, actor)
		if errors.Is(err, storage.ErrNotFound) {
			report.ReadyDrained = true
			break
		}
		if err != nil {
			return report, err
		}
		report.Claimed++
		workCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		probe, findings, checkErr := analyzeQualityArticle(workCtx, store, site, origin, check, work.Item)
		cancel()
		if err := ctx.Err(); err != nil {
			return report, err
		}
		if checkErr == nil {
			checkErr = store.ReconcileContentQualityWork(ctx, work, probe.CompleteRules, findings, probe.ClearedLinks, probe.UncheckedOccurrences, probe.UncheckedLinks != 0)
		}
		if errors.Is(checkErr, storage.ErrQualityForbidden) {
			return report, checkErr
		}
		off := errors.Is(checkErr, storage.ErrModuleDisabled)
		changed := errors.Is(checkErr, storage.ErrConflict) || errors.Is(checkErr, storage.ErrNotFound)
		if checkErr != nil {
			err := store.RetryContentQualityWork(ctx, work)
			if errors.Is(err, storage.ErrConflict) {
				// A new save or a recovered lease now owns this queue row.
				report.Changed++
				continue
			}
			if err != nil {
				return report, err
			}
		}
		if off {
			report.Deferred++
			return report, checkErr
		}
		report.UncheckedLinks += probe.UncheckedLinks
		report.UncheckedSections += probe.UncheckedSections
		switch {
		case changed:
			report.Changed++
		case checkErr != nil:
			report.Failed++
		default:
			report.Checked++
		}
		if checkErr != nil || probe.UncheckedLinks != 0 {
			report.Deferred++
		}
	}
	return report, nil
}
