package diagnostics

import (
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Server defaults bound how many sampled requests remain available on an instance.
const (
	DefaultCapacity  = 200
	MaxCapacity      = 4096
	DefaultRetention = 15 * time.Minute
)

// Store is an in-memory, per-instance trace ring. A separate authenticated
// caller must authorize retrieval before selecting the site.
type Store struct {
	mu        sync.Mutex
	ring      []Trace
	byID      map[uuid.UUID]int
	next      int
	retention time.Duration
	now       func() time.Time
}

// Summary contains the fields needed to choose a retained trace from a list.
type Summary struct {
	ID                 uuid.UUID          `json:"id"`
	StartedAt          time.Time          `json:"started_at"`
	DurationUS         int64              `json:"duration_us"`
	Method             string             `json:"method"`
	RoutePath          string             `json:"route_path,omitempty"`
	StatusCode         int                `json:"status_code,omitempty"`
	Cache              string             `json:"cache"`
	Outcome            string             `json:"outcome"`
	SQLCalls           int                `json:"sql_calls,omitempty"`
	RepeatedSQLCount   int                `json:"repeated_sql_count,omitempty"`
	Warnings           int                `json:"warnings,omitempty"`
	Errors             int                `json:"errors,omitempty"`
	AssistantOperation AssistantOperation `json:"assistant_operation,omitempty"`
	ModuleHook         ModuleHook         `json:"module_hook,omitzero"`
}

func NewStore(maxTraces int, retention time.Duration) *Store {
	if maxTraces <= 0 {
		maxTraces = DefaultCapacity
	}
	if retention <= 0 {
		retention = DefaultRetention
	}
	capacity := min(maxTraces, MaxCapacity)
	return &Store{
		ring: make([]Trace, capacity), byID: make(map[uuid.UUID]int, capacity),
		retention: retention, now: time.Now,
	}
}

// SetRetention updates the trace retention window live without restarting the server.
func (s *Store) SetRetention(retention time.Duration) {
	if s == nil || retention <= 0 {
		return
	}
	s.mu.Lock()
	s.retention = retention
	s.mu.Unlock()
}

func (s *Store) add(trace Trace) {
	s.mu.Lock()
	defer s.mu.Unlock()
	oldID := s.ring[s.next].ID
	if oldID != uuid.Nil {
		delete(s.byID, oldID)
	}
	s.ring[s.next] = trace
	s.byID[trace.ID] = s.next
	s.next = (s.next + 1) % len(s.ring)
}

func (s *Store) Get(siteID, traceID uuid.UUID) (Trace, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if index, ok := s.byID[traceID]; ok {
		trace := &s.ring[index]
		if trace.SiteID == siteID && live(trace, s.now(), s.retention) {
			return clone(*trace), true
		}
	}
	return Trace{}, false
}

func (s *Store) Latest(siteID uuid.UUID, limit int) []Trace {
	return latest(s, siteID, limit, func(trace *Trace) Trace { return clone(*trace) })
}

// LatestSummaries returns live summaries for the site in reverse insertion order.
func (s *Store) LatestSummaries(siteID uuid.UUID, limit int) []Summary {
	return latest(s, siteID, limit, func(trace *Trace) Summary {
		return Summary{
			ID: trace.ID, StartedAt: trace.StartedAt, DurationUS: trace.DurationUS,
			Method: trace.Method, RoutePath: trace.RoutePath, StatusCode: trace.StatusCode,
			Cache: trace.Cache, Outcome: trace.Outcome,
			SQLCalls: trace.SQLCalls, RepeatedSQLCount: len(trace.RepeatedSQL),
			Warnings: trace.Warnings, Errors: trace.Errors,
			AssistantOperation: trace.AssistantOperation,
			ModuleHook:         trace.ModuleHook,
		}
	})
}

func latest[T any](s *Store, siteID uuid.UUID, limit int, project func(*Trace) T) []T {
	s.mu.Lock()
	defer s.mu.Unlock()
	occupied := len(s.byID)
	limit = min(max(limit, 0), occupied)
	traces := make([]T, 0, limit)
	if limit == 0 {
		return traces
	}
	now := s.now()
	for offset := 1; offset <= occupied && len(traces) < limit; offset++ {
		index := (s.next + len(s.ring) - offset) % len(s.ring)
		trace := &s.ring[index]
		if trace.SiteID == siteID && live(trace, now, s.retention) {
			traces = append(traces, project(trace))
		}
	}
	return traces
}

func live(trace *Trace, now time.Time, retention time.Duration) bool {
	return trace.ID != uuid.Nil && now.Before(trace.StartedAt.Add(retention))
}

func clone(trace Trace) Trace {
	trace.TemplateLookup = trace.TemplateLookup.clone()
	trace.Operations = slices.Clone(trace.Operations)
	trace.RepeatedSQL = slices.Clone(trace.RepeatedSQL)
	trace.BlockRenders = slices.Clone(trace.BlockRenders)
	trace.OutboundHTTP = slices.Clone(trace.OutboundHTTP)
	if trace.NavigationGeneration != nil {
		generation := *trace.NavigationGeneration
		trace.NavigationGeneration = &generation
	}
	return trace
}
