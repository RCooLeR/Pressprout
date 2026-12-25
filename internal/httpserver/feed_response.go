package httpserver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Small feeds stay in memory. Large full-text feeds go to a private temporary
// file so a slow subscriber never holds the database snapshot open and a
// failed read cannot publish half of a feed or an invalid ETag.
type feedBuffer struct {
	memory bytes.Buffer
	file   *os.File
	path   string
	size   int64
}

const feedMemoryLimit = 256 << 10

func (b *feedBuffer) Write(p []byte) (int, error) {
	if b.file == nil && b.size+int64(len(p)) > feedMemoryLimit {
		file, err := os.CreateTemp("", "pressprout-feed-*")
		if err != nil {
			return 0, err
		}
		b.file = file
		// Unix can unlink an open file immediately, including across a
		// process crash. Platforms that require closing it first use close().
		if err := os.Remove(file.Name()); err != nil {
			b.path = file.Name()
		}
		if _, err := b.memory.WriteTo(file); err != nil {
			return 0, err
		}
		b.memory = bytes.Buffer{}
	}
	var writer io.Writer = &b.memory
	if b.file != nil {
		writer = b.file
	}
	n, err := writer.Write(p)
	b.size += int64(n)
	return n, err
}

func (b *feedBuffer) reader() (io.Reader, error) {
	if b.file != nil {
		_, err := b.file.Seek(0, io.SeekStart)
		return b.file, err
	}
	return bytes.NewReader(b.memory.Bytes()), nil
}

func (b *feedBuffer) close() {
	if b.file != nil {
		_ = b.file.Close()
		if b.path != "" {
			_ = os.Remove(b.path)
		}
	}
}

func (h *publicHandler) serveArticleFeed(w http.ResponseWriter, r *http.Request, locale, kind string) {
	h.serveSyndication(w, r, locale, kind, "", nil)
}

func (h *publicHandler) serveSyndication(w http.ResponseWriter, r *http.Request, locale, kind, atomSelf string, event *wordPressEventFeed) {
	h.serveScopedFeed(w, r, locale, kind, atomSelf, event, "")
}

func (h *publicHandler) serveScopedFeed(w http.ResponseWriter, r *http.Request, locale, kind, atomSelf string, event *wordPressEventFeed, scope string) {
	// A full-text feed can cover up to 100 revisions. Reserve a slot before
	// opening a snapshot and leave time in the server's write deadline to send it.
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	select {
	case h.feedSlots <- struct{}{}:
		defer func() { <-h.feedSlots }()
	case <-ctx.Done():
		publicReadError(w, r, ctx.Err())
		return
	}
	policy := h.addressPolicyOrDefault(ctx)
	entries := feedEntries{scope: scope, origin: h.origin, policy: policy, locale: locale, atom: kind == "feed.atom", atomSelf: atomSelf, event: event}
	// A compatibility feed spans languages and reads its captured Atom ID
	// in the same snapshot as the entries. Native feeds have a locale.
	if locale == "" && event == nil {
		entries.wordPress = h.wordPressFeed
	}
	entries.walk = func(begin func(string, storage.FeedMetadata) error, emit func(string, storage.FeedEntry) error) error {
		if event != nil {
			return event.reader.WalkWordPressEventFeed(ctx, h.siteID, h.hostID, event.source, !entries.atom, func(id string) error {
				return begin(id, storage.FeedMetadata{})
			}, emit)
		}
		if entries.wordPress != nil {
			return entries.wordPress.reader.WalkWordPressFeed(ctx, h.siteID, h.hostID, entries.wordPress.source, func(id string) error {
				return begin(id, storage.FeedMetadata{})
			}, emit)
		}
		namespace, key, _ := strings.Cut(strings.TrimPrefix(scope, "/"), "/")
		if reader, ok := h.collections.(archiveFeedReader); ok {
			return reader.WalkArchiveFeed(ctx, h.siteID, h.hostID, locale, namespace, key, func(meta storage.FeedMetadata) error {
				return begin("", meta)
			}, emit)
		}
		if scope != "" {
			reader, ok := h.collections.(typedCollectionReader)
			if !ok {
				return storage.ErrNotFound
			}
			label, items, err := reader.ListPublishedType(ctx, storage.ArchiveQuery{SiteID: h.siteID, HostID: h.hostID, Locale: locale, Limit: archivePageSize}, namespace, key)
			if err != nil {
				return err
			}
			if err := begin("", storage.FeedMetadata{TypeLabel: label}); err != nil {
				return err
			}
			for _, row := range items[:min(len(items), archivePageSize)] {
				if err := emit(storage.FeedContentLinks, storage.FeedEntry{PublishedItem: row}); err != nil {
					return err
				}
			}
			return nil
		}
		if reader, ok := h.collections.(localizedSyndicationReader); ok {
			return reader.WalkPublicFeedWithProfile(ctx, h.siteID, h.hostID, locale, func(profile storage.SiteProfile) error {
				return begin("", storage.FeedMetadata{Profile: profile})
			}, emit)
		}
		if err := begin("", storage.FeedMetadata{}); err != nil {
			return err
		}
		if reader, ok := h.collections.(syndicationReader); ok {
			return reader.WalkPublicFeed(ctx, h.siteID, h.hostID, locale, emit)
		}
		// Custom PublicReaders that implement only the original collection
		// interface still serve their link feed with the original limit.
		rows, err := h.collections.ListPublished(ctx, storage.ArchiveQuery{
			SiteID: h.siteID, HostID: h.hostID, Locale: locale, Limit: archivePageSize,
		})
		if err != nil {
			return err
		}
		for _, row := range rows[:min(len(rows), archivePageSize)] {
			if err := emit(storage.FeedContentLinks, storage.FeedEntry{PublishedItem: row}); err != nil {
				return err
			}
		}
		return nil
	}
	var buffer feedBuffer
	defer buffer.close()
	digest := sha256.New()
	if err := writeArticleFeed(io.MultiWriter(&buffer, digest), entries); err != nil {
		publicReadError(w, r, err)
		return
	}
	src, err := buffer.reader()
	if err != nil {
		publicReadError(w, r, err)
		return
	}
	mime := "application/rss+xml; charset=utf-8"
	if entries.atom {
		mime = "application/atom+xml; charset=utf-8"
	}
	w.Header().Set("Content-Type", mime)
	if locale != "" {
		w.Header().Set("Content-Language", locale)
	}
	// The recognized WordPress query is a format selector. It has the same
	// representation and validator as the corresponding pretty URL.
	if bypass := cacheBypass(r); bypass == "" || (entries.legacy() && bypass == "bypass_query") {
		etag := `"` + hex.EncodeToString(digest.Sum(nil)) + `"`
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("ETag", etag)
		if matchesETag(r.Header.Values("If-None-Match"), etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	w.Header().Set("Content-Length", strconv.FormatInt(buffer.size, 10))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = io.Copy(w, src)
	}
}
