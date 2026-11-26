package httpserver

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/diagnostics"
	"pressprout/internal/quality"
	"pressprout/internal/storage"
)

const (
	notFoundFlushInterval = 15 * time.Second
	notFoundFlushTimeout  = 5 * time.Second
	notFoundPendingLimit  = 4096
	notFoundBatchSize     = 512
)

type notFoundWriter interface {
	RecordNotFound(context.Context, uuid.UUID, uuid.UUID, []storage.NotFoundHit) error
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
	day int64
}

// NotFoundRecorder aggregates public article misses across serving hosts.
// When the bounded buffer fills, only already admitted paths accrue hits.
type NotFoundRecorder struct {
	writer notFoundWriter

	mu      sync.Mutex
	pending map[notFoundKey]storage.NotFoundHit
	closed  bool
}

func NewNotFoundRecorder(writer notFoundWriter) *NotFoundRecorder {
	return &NotFoundRecorder{
		writer:  writer,
		pending: make(map[notFoundKey]storage.NotFoundHit),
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
	if r.closed {
		return
	}
	// Storage buckets by UTC day. Preserve both buckets across midnight.
	key := notFoundKey{
		notFoundBucket: notFoundBucket{notFoundHost: host, day: now.Unix() / 86400},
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
	if len(pending) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), notFoundFlushTimeout)
	defer cancel()
	byBucket := make(map[notFoundBucket][]storage.NotFoundHit)
	for key, hit := range pending {
		byBucket[key.notFoundBucket] = append(byBucket[key.notFoundBucket], hit)
	}
	var flushErr error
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

func (h *publicHandler) captureNotFound(r *http.Request, escapedPath string) {
	if h.notFound == nil || diagnostics.IsDebug(r.Context()) || quality.IsLinkProbe(r.Context()) || r.URL.User != nil ||
		len(r.Header.Values("Authorization")) != 0 || len(r.Header.Values("Cookie")) != 0 {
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
