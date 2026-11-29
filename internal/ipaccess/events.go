package ipaccess

import (
	"context"
	"net/netip"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Event is a run of refused requests of one kind from one address. Scope
// names what refused them, such as a block entry's network or a limit.
type Event struct {
	ID       uuid.UUID
	Kind     string
	Address  netip.Addr
	Scope    string
	Attempts int
	First    time.Time
	Last     time.Time
}

type eventKey struct {
	kind, scope string
	addr        netip.Addr
}

type eventRun struct {
	id     uuid.UUID
	opened time.Time
}

// Recorder coalesces refusals in memory and hands them to a flush function
// in batches, so a flood from one address costs one row per run instead of a
// write per request. Repeated refusals with the same kind, address and scope
// stay one event (one ID) for RunWindow; each flush adds the attempts seen
// since the previous one. Pending events beyond MaxPending are counted as
// dropped, never queued without bound.
type Recorder struct {
	flush func(context.Context, []Event) error
	now   func() time.Time

	mu      sync.Mutex
	pending map[eventKey]*Event
	runs    map[eventKey]eventRun
	dropped int
}

const (
	// RunWindow is how long repeated refusals stay one event.
	RunWindow = 10 * time.Minute
	// FlushInterval is how often the recorder writes what it saw.
	FlushInterval = 10 * time.Second
	// MaxPending bounds the distinct events held between two flushes.
	MaxPending = 1024
)

// NewRecorder returns a recorder that writes batches with flush.
func NewRecorder(flush func(context.Context, []Event) error) *Recorder {
	return &Recorder{flush: flush, now: time.Now, pending: map[eventKey]*Event{}, runs: map[eventKey]eventRun{}}
}

// Record counts one refused request. It never blocks on storage.
func (r *Recorder) Record(kind string, addr netip.Addr, scope string) {
	if r == nil || !addr.IsValid() {
		return
	}
	addr = addr.Unmap().WithZone("")
	now := r.now().UTC()
	key := eventKey{kind: kind, scope: scope, addr: addr}
	r.mu.Lock()
	defer r.mu.Unlock()
	if event := r.pending[key]; event != nil {
		event.Attempts++
		event.Last = now
		return
	}
	if len(r.pending) >= MaxPending {
		r.dropped++
		return
	}
	run, ok := r.runs[key]
	if !ok || now.Sub(run.opened) >= RunWindow {
		id, err := uuid.NewV7()
		if err != nil {
			r.dropped++
			return
		}
		run = eventRun{id: id, opened: now}
		r.runs[key] = run
	}
	r.pending[key] = &Event{ID: run.id, Kind: kind, Address: addr, Scope: scope, Attempts: 1, First: now, Last: now}
}

// Dropped reports how many refusals were not recorded because too many
// distinct events were pending, since the recorder started.
func (r *Recorder) Dropped() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.dropped
}

// Flush writes the events seen since the previous flush. Events of a failed
// flush are lost: the record is best effort and never holds memory for long.
func (r *Recorder) Flush(ctx context.Context) error {
	r.mu.Lock()
	pending := r.pending
	r.pending = map[eventKey]*Event{}
	now := r.now().UTC()
	for key, run := range r.runs {
		if now.Sub(run.opened) >= RunWindow {
			delete(r.runs, key)
		}
	}
	r.mu.Unlock()
	if len(pending) == 0 {
		return nil
	}
	events := make([]Event, 0, len(pending))
	for _, event := range pending {
		events = append(events, *event)
	}
	return r.flush(ctx, events)
}

// Run flushes every FlushInterval until ctx ends, then flushes once more.
// Errors go to report, which may be nil.
func (r *Recorder) Run(ctx context.Context, report func(error)) {
	ticker := time.NewTicker(FlushInterval)
	defer ticker.Stop()
	flush := func(parent context.Context) {
		work, cancel := context.WithTimeout(parent, 5*time.Second)
		defer cancel()
		if err := r.Flush(work); err != nil && report != nil {
			report(err)
		}
	}
	for {
		select {
		case <-ctx.Done():
			flush(context.WithoutCancel(ctx))
			return
		case <-ticker.C:
			flush(ctx)
		}
	}
}
