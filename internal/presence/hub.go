// Package presence fans out editing presence to the desk's live channels. Each instance polls
// the presence, lock and item rows of the articles it has subscribers for, at a bounded rate,
// and hands every subscriber the latest state of its article. Polling keeps presence working on
// every database engine and across instances without engine-specific notifications.
package presence

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Source reads editing state; *storage.Store implements it.
type Source interface {
	EditingStates(ctx context.Context, site uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]storage.EditingState, error)
	EditingSettings(ctx context.Context, site uuid.UUID) (storage.EditingSettings, error)
}

// State is one article's editing state as of a poll. Found is false once the article is gone.
// Lease expiry times are cleared: a renewal alone is not a change.
type State struct {
	storage.EditingState
	Found     bool
	Exclusive bool
}

func (s State) equal(other State) bool {
	return s.Found == other.Found && s.Exclusive == other.Exclusive && s.ContentID == other.ContentID && s.Locale == other.Locale &&
		s.Trashed == other.Trashed && s.Version == other.Version && s.DraftRevision == other.DraftRevision &&
		s.EditorID == other.EditorID && s.EditorName == other.EditorName && s.EditorAgent == other.EditorAgent &&
		slices.Equal(s.Presence, other.Presence) && slices.EqualFunc(s.Locks, other.Locks, func(a, b storage.EditingLock) bool {
		return a.Path == b.Path && a.PresenceID == b.PresenceID && a.ActorID == b.ActorID && (a.TakenFrom == nil) == (b.TakenFrom == nil) &&
			(a.TakenFrom == nil || *a.TakenFrom == *b.TakenFrom)
	})
}

// DefaultInterval is how often an instance polls while it has subscribers.
const DefaultInterval = time.Second

// MaxArticles bounds the articles one instance follows at once, and so the work of each poll.
const MaxArticles = 1000

const pollTimeout = 5 * time.Second

// Hub runs one poll loop while it has subscribers and stops when the last one leaves.
type Hub struct {
	source   Source
	site     uuid.UUID
	interval time.Duration

	mu      sync.Mutex
	subs    map[uuid.UUID]map[*Subscription]struct{}
	last    map[uuid.UUID]State
	running bool
	wake    chan struct{}
}

// NewHub returns a hub for one site; a zero interval uses DefaultInterval.
func NewHub(source Source, site uuid.UUID, interval time.Duration) *Hub {
	if interval <= 0 {
		interval = DefaultInterval
	}
	return &Hub{source: source, site: site, interval: interval, subs: map[uuid.UUID]map[*Subscription]struct{}{},
		last: map[uuid.UUID]State{}, wake: make(chan struct{}, 1)}
}

// Subscription receives the latest state of one article. A slow reader skips intermediate
// states and always gets the newest.
type Subscription struct {
	hub     *Hub
	id      uuid.UUID
	updates chan State
	fresh   bool // guarded by hub.mu: deliver the next state even if unchanged
	closed  sync.Once
}

// Updates delivers states; the channel is never closed.
func (s *Subscription) Updates() <-chan State { return s.updates }

// Close stops delivery. It is safe to call more than once.
func (s *Subscription) Close() {
	s.closed.Do(func() {
		h := s.hub
		h.mu.Lock()
		defer h.mu.Unlock()
		set := h.subs[s.id]
		delete(set, s)
		if len(set) == 0 {
			delete(h.subs, s.id)
			delete(h.last, s.id)
		}
	})
}

// Subscribe starts delivering the state of one article; the first state follows promptly. It
// returns nil while the instance already follows MaxArticles other articles.
func (h *Hub) Subscribe(id uuid.UUID) *Subscription {
	sub := &Subscription{hub: h, id: id, updates: make(chan State, 1), fresh: true}
	h.mu.Lock()
	set := h.subs[id]
	if set == nil && len(h.subs) >= MaxArticles {
		h.mu.Unlock()
		return nil
	}
	if set == nil {
		set = map[*Subscription]struct{}{}
		h.subs[id] = set
	}
	set[sub] = struct{}{}
	start := !h.running
	h.running = true
	h.mu.Unlock()
	if start {
		go h.run()
	}
	select {
	case h.wake <- struct{}{}:
	default:
	}
	return sub
}

func (h *Hub) run() {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-timer.C:
		case <-h.wake:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		}
		h.mu.Lock()
		if len(h.subs) == 0 {
			h.running = false
			h.mu.Unlock()
			return
		}
		ids := slices.Collect(maps.Keys(h.subs))
		h.mu.Unlock()
		states, ok := h.poll(ids)
		if ok {
			h.deliver(ids, states)
		}
		timer.Reset(h.interval)
	}
}

func (h *Hub) poll(ids []uuid.UUID) (map[uuid.UUID]State, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), pollTimeout)
	defer cancel()
	settings, err := h.source.EditingSettings(ctx, h.site)
	if err != nil {
		return nil, false
	}
	states := make(map[uuid.UUID]State, len(ids))
	for chunk := range slices.Chunk(ids, 100) {
		read, err := h.source.EditingStates(ctx, h.site, chunk)
		if err != nil {
			return nil, false
		}
		for _, id := range chunk {
			state, found := read[id]
			for i := range state.Presence {
				state.Presence[i].ExpiresAt = time.Time{}
			}
			for i := range state.Locks {
				state.Locks[i].ExpiresAt = time.Time{}
			}
			states[id] = State{EditingState: state, Found: found, Exclusive: settings.Exclusive}
		}
	}
	return states, true
}

func (h *Hub) deliver(ids []uuid.UUID, states map[uuid.UUID]State) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, id := range ids {
		set := h.subs[id]
		if set == nil {
			continue
		}
		state := states[id]
		previous, seen := h.last[id]
		changed := !seen || !previous.equal(state)
		h.last[id] = state
		for sub := range set {
			if changed || sub.fresh {
				sub.fresh = false
				sub.offer(state)
			}
		}
	}
}

// offer replaces an undelivered state with the newer one. Only the poll loop sends.
func (s *Subscription) offer(state State) {
	select {
	case s.updates <- state:
		return
	default:
	}
	select {
	case <-s.updates:
	default:
	}
	select {
	case s.updates <- state:
	default:
	}
}
