package diagnostics

import (
	"context"
	"fmt"
	"log"
	"log/slog"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

const (
	DefaultLogCapacity = 500
	MaxLogCapacity     = 4096
	maxLogAttrs        = 16
	maxLogValueBytes   = 256
	maxLogMessageBytes = 1024
)

// LogEntry records one warning or error emitted by Pressprout (slog, recovered
// panics, HTTP 5xx, template render errors, or worker/job failures).
type LogEntry struct {
	ID      uuid.UUID         `json:"id"`
	Time    time.Time         `json:"time"`
	Level   string            `json:"level"` // "warn" | "error"
	Message string            `json:"message"`
	Source  string            `json:"source,omitempty"`
	TraceID uuid.UUID         `json:"trace_id,omitzero"`
	Attrs   map[string]string `json:"attrs,omitempty"`
}

// LogFilter narrows entries returned by LogStore.List.
type LogFilter struct {
	Level   string
	Query   string
	TraceID uuid.UUID
	Limit   int
}

// LogCounts summarizes warning and error activity for metrics and toolbar badges.
type LogCounts struct {
	Warnings      int64     `json:"warnings"`
	Errors        int64     `json:"errors"`
	TotalWarnings int64     `json:"total_warnings"`
	TotalErrors   int64     `json:"total_errors"`
	Since         time.Time `json:"since"`
}

// LogStore is a bounded, thread-safe in-memory ring of warnings and errors with
// optional live subscribers (for SSE streaming in the operator inspector).
type LogStore struct {
	mu            sync.Mutex
	ring          []LogEntry
	next          int
	count         int
	startedAt     time.Time
	totalWarnings atomic.Int64
	totalErrors   atomic.Int64
	subs          map[int]chan LogEntry
	nextSub       int
}

// NewLogStore creates a bounded warning/error ring buffer.
func NewLogStore(capacity int) *LogStore {
	if capacity <= 0 {
		capacity = DefaultLogCapacity
	}
	if capacity > MaxLogCapacity {
		capacity = MaxLogCapacity
	}
	return &LogStore{
		ring:      make([]LogEntry, capacity),
		startedAt: time.Now().UTC(),
		subs:      make(map[int]chan LogEntry),
	}
}

// Record stores a warning or error entry and fans out to non-blocking live listeners.
func (s *LogStore) Record(entry LogEntry) {
	if s == nil {
		return
	}
	if entry.ID == uuid.Nil {
		entry.ID = uuid.New()
	}
	if entry.Time.IsZero() {
		entry.Time = time.Now().UTC()
	} else {
		entry.Time = entry.Time.UTC()
	}
	if entry.Level != "error" {
		entry.Level = "warn"
	}
	entry.Message = redactSensitiveText(entry.Message)
	if len(entry.Message) > maxLogMessageBytes {
		entry.Message = entry.Message[:maxLogMessageBytes]
	}
	if len(entry.Attrs) > 0 {
		clean := make(map[string]string, len(entry.Attrs))
		for k, v := range entry.Attrs {
			if sensitiveAttrKey(k) {
				clean[k] = "[redacted]"
				continue
			}
			v = redactSensitiveText(v)
			if len(v) > maxLogValueBytes {
				v = v[:maxLogValueBytes] + "…"
			}
			clean[k] = v
		}
		entry.Attrs = clean
	}
	if entry.Level == "error" {
		s.totalErrors.Add(1)
	} else {
		s.totalWarnings.Add(1)
	}

	s.mu.Lock()
	s.ring[s.next] = cloneLogEntry(entry)
	s.next = (s.next + 1) % len(s.ring)
	if s.count < len(s.ring) {
		s.count++
	}
	for _, ch := range s.subs {
		select {
		case ch <- cloneLogEntry(entry):
		default:
		}
	}
	s.mu.Unlock()
}

// List returns matching log entries in reverse chronological order.
func (s *LogStore) List(filter LogFilter) []LogEntry {
	if s == nil {
		return []LogEntry{}
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > MaxLogCapacity {
		limit = MaxLogCapacity
	}
	level := strings.ToLower(strings.TrimSpace(filter.Level))
	query := strings.ToLower(strings.TrimSpace(filter.Query))

	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]LogEntry, 0, min(limit, s.count))
	for i := 1; i <= s.count && len(out) < limit; i++ {
		idx := (s.next + len(s.ring) - i) % len(s.ring)
		e := s.ring[idx]
		if level != "" && level != "all" && e.Level != level {
			continue
		}
		if filter.TraceID != uuid.Nil && e.TraceID != filter.TraceID {
			continue
		}
		if query != "" && !matchesLogQuery(e, query) {
			continue
		}
		out = append(out, cloneLogEntry(e))
	}
	return out
}

// Counts returns retained ring counts and monotonic totals since process startup.
func (s *LogStore) Counts() LogCounts {
	if s == nil {
		return LogCounts{}
	}
	s.mu.Lock()
	var w, e int64
	for i := 0; i < s.count; i++ {
		idx := (s.next + len(s.ring) - 1 - i) % len(s.ring)
		if s.ring[idx].Level == "error" {
			e++
		} else {
			w++
		}
	}
	since := s.startedAt
	s.mu.Unlock()
	return LogCounts{
		Warnings:      w,
		Errors:        e,
		TotalWarnings: s.totalWarnings.Load(),
		TotalErrors:   s.totalErrors.Load(),
		Since:         since,
	}
}

// Clear empties the retained warning/error ring without resetting monotonic totals.
func (s *LogStore) Clear() {
	if s == nil {
		return
	}
	s.mu.Lock()
	clear(s.ring)
	s.next = 0
	s.count = 0
	s.mu.Unlock()
}

// Subscribe registers a live listener for newly recorded entries.
func (s *LogStore) Subscribe() (<-chan LogEntry, func()) {
	if s == nil {
		ch := make(chan LogEntry)
		close(ch)
		return ch, func() {}
	}
	ch := make(chan LogEntry, 32)
	s.mu.Lock()
	id := s.nextSub
	s.nextSub++
	s.subs[id] = ch
	s.mu.Unlock()
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			s.mu.Lock()
			delete(s.subs, id)
			s.mu.Unlock()
		})
	}
}

func matchesLogQuery(e LogEntry, query string) bool {
	if strings.Contains(strings.ToLower(e.Message), query) || strings.Contains(strings.ToLower(e.Source), query) {
		return true
	}
	for k, v := range e.Attrs {
		if strings.Contains(strings.ToLower(k), query) || strings.Contains(strings.ToLower(v), query) {
			return true
		}
	}
	return false
}

func cloneLogEntry(e LogEntry) LogEntry {
	if len(e.Attrs) > 0 {
		copied := make(map[string]string, len(e.Attrs))
		for k, v := range e.Attrs {
			copied[k] = v
		}
		e.Attrs = copied
	}
	return e
}

// sensitiveAttrKey reports whether a log attribute key may carry secrets or PII.
func sensitiveAttrKey(key string) bool {
	k := strings.ToLower(key)
	for _, needle := range []string{"password", "secret", "token", "key", "dsn", "auth", "cookie", "email", "credential", "bearer"} {
		if strings.Contains(k, needle) {
			return true
		}
	}
	return false
}

var (
	bearerPathPattern = regexp.MustCompile(`(/(?:preview|downloads/grant|account/recovery)/)[^\s?#"'<>]+`)
	urlCredsPattern   = regexp.MustCompile(`(https?://)([^/\s@]+@)`)
	urlQueryPattern   = regexp.MustCompile(`(https?://[^\s?#]+)\?[^\s"'<>]+`)
)

// SanitizeRoutePath removes query strings and redacts bearer-token path segments
// (such as private preview links) before recording a request path in diagnostics.
func SanitizeRoutePath(raw string) string {
	path := raw
	if idx := strings.IndexAny(path, "?#"); idx >= 0 {
		path = path[:idx]
	}
	return bearerPathPattern.ReplaceAllString(path, "${1}[redacted]")
}

func redactSensitiveText(text string) string {
	if text == "" {
		return ""
	}
	out := bearerPathPattern.ReplaceAllString(text, "${1}[redacted]")
	out = urlCredsPattern.ReplaceAllString(out, "${1}[redacted]@")
	out = urlQueryPattern.ReplaceAllString(out, "${1}?[redacted]")
	return out
}

// InstallSlogTee installs a process-wide slog tee into store without creating a
// re-entrant cycle through the standard library log.Logger mutex. The returned
// restore callback resets both slog.Default and the standard log writer/flags.
func InstallSlogTee(store *LogStore) func() {
	prevLogger := slog.Default()
	prevOut := log.Writer()
	prevFlags := log.Flags()
	prevPrefix := log.Prefix()

	sink := prevLogger.Handler()
	if sink == nil || reflect.TypeOf(sink).String() == "*slog.defaultHandler" {
		// Go's stock defaultHandler delegates to log.Output; wrapping it inside
		// slog.SetDefault redirects log.Default's output back to our tee and
		// deadlocks on log.Logger's mutex. Write directly to the saved sink.
		sink = slog.NewTextHandler(prevOut, nil)
	}
	slog.SetDefault(slog.New(NewSlogTeeHandler(sink, store)))

	var once sync.Once
	return func() {
		once.Do(func() {
			slog.SetDefault(prevLogger)
			log.SetOutput(prevOut)
			log.SetFlags(prevFlags)
			log.SetPrefix(prevPrefix)
		})
	}
}

// SlogTeeHandler wraps an existing slog.Handler and tees all Warn and Error
// records into a LogStore (correlating with any active diagnostics.Capture in ctx).
type SlogTeeHandler struct {
	next   slog.Handler
	store  *LogStore
	attrs  []slog.Attr
	groups []string
}

// NewSlogTeeHandler returns a handler that forwards all logs to next while
// capturing warnings and errors in store.
func NewSlogTeeHandler(next slog.Handler, store *LogStore) slog.Handler {
	if next == nil {
		next = slog.DiscardHandler
	}
	if store == nil {
		return next
	}
	return &SlogTeeHandler{next: next, store: store}
}

func (h *SlogTeeHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return level >= slog.LevelWarn || h.next.Enabled(ctx, level)
}

func (h *SlogTeeHandler) Handle(ctx context.Context, r slog.Record) error {
	if r.Level >= slog.LevelWarn && h.store != nil {
		level := "warn"
		if r.Level >= slog.LevelError {
			level = "error"
		}
		var traceID uuid.UUID
		if capture := FromContext(ctx); capture != nil {
			traceID = capture.NoteLog(level)
		}
		var source string
		if r.PC != 0 {
			frames := runtime.CallersFrames([]uintptr{r.PC})
			if f, _ := frames.Next(); f.File != "" {
				source = fmt.Sprintf("%s:%d", filepath.Base(f.File), f.Line)
			}
		}
		attrs := make(map[string]string)
		prefix := ""
		if len(h.groups) > 0 {
			prefix = strings.Join(h.groups, ".") + "."
		}
		collect := func(a slog.Attr) bool {
			if len(attrs) >= maxLogAttrs {
				return false
			}
			a.Value = a.Value.Resolve()
			if a.Equal(slog.Attr{}) {
				return true
			}
			key := prefix + a.Key
			if sensitiveAttrKey(key) {
				attrs[key] = "[redacted]"
				return true
			}
			val := a.Value.String()
			if len(val) > maxLogValueBytes {
				val = val[:maxLogValueBytes] + "…"
			}
			attrs[key] = val
			return true
		}
		for _, a := range h.attrs {
			if !collect(a) {
				break
			}
		}
		r.Attrs(collect)
		h.store.Record(LogEntry{
			Time:    r.Time,
			Level:   level,
			Message: r.Message,
			Source:  source,
			TraceID: traceID,
			Attrs:   attrs,
		})
	}
	if h.next.Enabled(ctx, r.Level) {
		return h.next.Handle(ctx, r)
	}
	return nil
}

func (h *SlogTeeHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	merged := make([]slog.Attr, 0, len(h.attrs)+len(attrs))
	merged = append(merged, h.attrs...)
	merged = append(merged, attrs...)
	return &SlogTeeHandler{next: h.next.WithAttrs(attrs), store: h.store, attrs: merged, groups: h.groups}
}

func (h *SlogTeeHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	groups := make([]string, 0, len(h.groups)+1)
	groups = append(groups, h.groups...)
	groups = append(groups, name)
	return &SlogTeeHandler{next: h.next.WithGroup(name), store: h.store, attrs: h.attrs, groups: groups}
}
