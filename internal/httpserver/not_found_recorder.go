package httpserver

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/analytics"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/quality"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const (
	notFoundFlushInterval = 15 * time.Second
	notFoundFlushTimeout  = 5 * time.Second
	notFoundPendingLimit  = 4096
	notFoundBatchSize     = 512
	// Misses are kept per quarter hour, so each slot falls on one day in the
	// site time zone, which the store works out from LastSeen.
	notFoundSlotSeconds = 15 * 60
)

type notFoundWriter interface {
	RecordNotFound(context.Context, uuid.UUID, uuid.UUID, []storage.NotFoundHit) error
	// GetAnalyticsSetting says whether a site runs the 404 monitor (desk Analytics settings).
	GetAnalyticsSetting(context.Context, uuid.UUID) (storage.AnalyticsSetting, error)
	// ReadModules says whether the analytics module, which owns the monitor, is on.
	ReadModules(context.Context) (builtinmodules.Set, error)
}

type notFoundHost struct {
	site, host uuid.UUID
}

type notFoundKey struct {
	notFoundBucket
	path string
}

type notFoundBucket struct {
	notFoundHost
	slot int64
}

// NotFoundRecorder aggregates public article misses across serving hosts.
// When the bounded buffer fills, only already admitted paths accrue hits.
// Each site's 404 monitor setting is read on every flush: misses of a site
// whose monitor is off are dropped, and once known it is not counted at all.
type NotFoundRecorder struct {
	writer   notFoundWriter
	recorded atomic.Int64

	mu       sync.Mutex
	pending  map[notFoundKey]storage.NotFoundHit
	closed   bool
	disabled map[uuid.UUID]bool
}

// RecordedTotal returns the process-local count of captured 404 misses for /metrics.
func (r *NotFoundRecorder) RecordedTotal() int64 {
	if r == nil {
		return 0
	}
	return r.recorded.Load()
}

func NewNotFoundRecorder(writer notFoundWriter) *NotFoundRecorder {
	return &NotFoundRecorder{
		writer:   writer,
		pending:  make(map[notFoundKey]storage.NotFoundHit),
		disabled: make(map[uuid.UUID]bool),
	}
}

// Run flushes misses until ctx is canceled. Start it once per recorder and
// cancel it after stopping HTTP traffic. Wait for the final flush before
// closing the writer.
func (r *NotFoundRecorder) Run(ctx context.Context) error {
	ticker := time.NewTicker(notFoundFlushInterval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-ticker.C:
			if err := r.flush(r.takePending(false)); err != nil {
				slog.Warn("Could not save public article 404 counts")
			}
		}
	}
	return r.flush(r.takePending(true))
}

func (r *NotFoundRecorder) record(host notFoundHost, path string, now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.disabled[host.site] {
		return
	}
	r.recorded.Add(1)
	if _, known := r.disabled[host.site]; !known {
		r.disabled[host.site] = false
	}
	// Storage buckets by site day. Keep slots apart across any midnight.
	key := notFoundKey{
		notFoundBucket: notFoundBucket{notFoundHost: host, slot: now.Unix() / notFoundSlotSeconds},
		path:           path,
	}
	hit, exists := r.pending[key]
	if !exists && len(r.pending) >= notFoundPendingLimit {
		return
	}
	hit.Path = path
	hit.Hits++
	if now.After(hit.LastSeen) {
		hit.LastSeen = now
	}
	r.pending[key] = hit
}

func (r *NotFoundRecorder) takePending(closeRecorder bool) map[notFoundKey]storage.NotFoundHit {
	r.mu.Lock()
	defer r.mu.Unlock()
	pending := r.pending
	if closeRecorder {
		r.closed = true
		r.pending = nil
	} else if len(pending) != 0 {
		r.pending = make(map[notFoundKey]storage.NotFoundHit)
	} else {
		return nil
	}
	return pending
}

func (r *NotFoundRecorder) flush(pending map[notFoundKey]storage.NotFoundHit) error {
	ctx, cancel := context.WithTimeout(context.Background(), notFoundFlushTimeout)
	defer cancel()
	off, flushErr := r.refreshSettings(ctx)
	if len(pending) == 0 {
		return flushErr
	}
	byBucket := make(map[notFoundBucket][]storage.NotFoundHit)
	for key, hit := range pending {
		if off[key.site] {
			continue
		}
		byBucket[key.notFoundBucket] = append(byBucket[key.notFoundBucket], hit)
	}
	for bucket, hits := range byBucket {
		// The store limits admitted paths per host and day. Offer the hottest
		// paths first across the full flush even when it takes several writes.
		slices.SortFunc(hits, func(left, right storage.NotFoundHit) int {
			return cmp.Or(cmp.Compare(right.Hits, left.Hits), strings.Compare(left.Path, right.Path))
		})
		for len(hits) > 0 {
			if ctx.Err() != nil {
				return errors.Join(flushErr, ctx.Err())
			}
			n := min(len(hits), notFoundBatchSize)
			// A failed write may have committed before the connection dropped.
			// Discard the batch instead of risking duplicate counts.
			if err := r.writer.RecordNotFound(ctx, bucket.site, bucket.host, hits[:n]); err != nil {
				flushErr = errors.Join(flushErr, err)
			}
			hits = hits[n:]
		}
	}
	return flushErr
}

// refreshSettings reads the 404 monitor setting of every site seen so far and
// returns the sites whose monitor is off. A site whose setting cannot be read
// keeps its last known state.
func (r *NotFoundRecorder) refreshSettings(ctx context.Context) (map[uuid.UUID]bool, error) {
	r.mu.Lock()
	sites := make([]uuid.UUID, 0, len(r.disabled))
	for site := range r.disabled {
		sites = append(sites, site)
	}
	r.mu.Unlock()
	var readErr error
	off := make(map[uuid.UUID]bool, len(sites))
	modules, modulesErr := r.writer.ReadModules(ctx)
	for _, site := range sites {
		setting, err := r.writer.GetAnalyticsSetting(ctx, site)
		err = errors.Join(err, modulesErr)
		if err != nil {
			readErr = errors.Join(readErr, err)
			r.mu.Lock()
			off[site] = r.disabled[site]
			r.mu.Unlock()
			continue
		}
		off[site] = !setting.NotFoundMonitor || !modules.On(builtinmodules.Analytics)
	}
	r.mu.Lock()
	maps.Copy(r.disabled, off)
	r.mu.Unlock()
	return off, readErr
}

func (h *publicHandler) captureNotFound(r *http.Request, escapedPath string) {
	if h.notFound == nil || diagnostics.IsDebug(r.Context()) || quality.IsLinkProbe(r.Context()) || r.URL.User != nil ||
		len(r.Header.Values("Authorization")) != 0 || len(r.Header.Values("Cookie")) != 0 || analytics.IsExcludedIP(r.Context()) {
		return
	}
	path, err := storage.NormalizeArticleRedirectPath(escapedPath)
	if err != nil || path == "/" {
		return
	}
	prefix, _, _ := strings.Cut(path[1:], "/")
	if reservedArticlePrefix(prefix) {
		return
	}
	h.notFound.record(notFoundHost{site: h.siteID, host: h.hostID}, path, time.Now().UTC())
}
