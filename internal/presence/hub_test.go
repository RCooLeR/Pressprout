package presence

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

type fakeSource struct {
	mu        sync.Mutex
	states    map[uuid.UUID]storage.EditingState
	exclusive bool
	fail      bool
	reads     int
}

func (f *fakeSource) EditingStates(_ context.Context, _ uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]storage.EditingState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	if f.fail {
		return nil, errors.New("unavailable")
	}
	if len(ids) > 100 {
		return nil, storage.ErrInvalid
	}
	out := map[uuid.UUID]storage.EditingState{}
	for _, id := range ids {
		if state, ok := f.states[id]; ok {
			// Hand out copies, as a database read does.
			state.Presence = append([]storage.EditingPresence(nil), state.Presence...)
			state.Locks = append([]storage.EditingLock(nil), state.Locks...)
			out[id] = state
		}
	}
	return out, nil
}

func (f *fakeSource) EditingSettings(context.Context, uuid.UUID) (storage.EditingSettings, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return storage.EditingSettings{Exclusive: f.exclusive}, nil
}

func (f *fakeSource) set(id uuid.UUID, change func(*storage.EditingState)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	state := f.states[id]
	change(&state)
	f.states[id] = state
}

func receive(t *testing.T, sub *Subscription) State {
	t.Helper()
	select {
	case state := <-sub.Updates():
		return state
	case <-time.After(2 * time.Second):
		t.Fatal("no state delivered")
		return State{}
	}
}

func quiet(t *testing.T, sub *Subscription, wait time.Duration) {
	t.Helper()
	select {
	case state := <-sub.Updates():
		t.Fatalf("unexpected state %+v", state)
	case <-time.After(wait):
	}
}

func TestHubDeliversChangesOnly(t *testing.T) {
	article := uuid.New()
	source := &fakeSource{states: map[uuid.UUID]storage.EditingState{article: {ContentID: article, Locale: "en", Version: 3, DraftRevision: 2}}}
	hub := NewHub(source, uuid.New(), 10*time.Millisecond)
	sub := hub.Subscribe(article)
	defer sub.Close()
	first := receive(t, sub)
	if !first.Found || first.Version != 3 {
		t.Fatalf("first state = %+v", first)
	}
	// A lease renewal is not a change.
	presence := storage.EditingPresence{PresenceID: uuid.New(), Name: "olena", Kind: storage.EditingDesk, ExpiresAt: time.Now()}
	source.set(article, func(s *storage.EditingState) { s.Presence = []storage.EditingPresence{presence} })
	joined := receive(t, sub)
	if len(joined.Presence) != 1 || !joined.Presence[0].ExpiresAt.IsZero() {
		t.Fatalf("joined state = %+v", joined.Presence)
	}
	source.set(article, func(s *storage.EditingState) { s.Presence[0].ExpiresAt = time.Now().Add(time.Minute) })
	quiet(t, sub, 60*time.Millisecond)

	// A second subscriber gets the current state at once, the first one nothing new.
	second := hub.Subscribe(article)
	defer second.Close()
	if state := receive(t, second); len(state.Presence) != 1 {
		t.Fatalf("second subscriber state = %+v", state)
	}
	quiet(t, sub, 40*time.Millisecond)

	source.set(article, func(s *storage.EditingState) { s.DraftRevision, s.Version = 3, 4 })
	if receive(t, sub).DraftRevision != 3 || receive(t, second).DraftRevision != 3 {
		t.Fatal("saved revision not delivered to both subscribers")
	}
	source.mu.Lock()
	source.exclusive = true
	source.mu.Unlock()
	if !receive(t, sub).Exclusive {
		t.Fatal("exclusive setting not delivered")
	}
}

func TestHubReportsMissingArticle(t *testing.T) {
	article := uuid.New()
	source := &fakeSource{states: map[uuid.UUID]storage.EditingState{article: {ContentID: article, Version: 1, DraftRevision: 1}}}
	hub := NewHub(source, uuid.New(), 10*time.Millisecond)
	sub := hub.Subscribe(article)
	defer sub.Close()
	receive(t, sub)
	source.mu.Lock()
	delete(source.states, article)
	source.mu.Unlock()
	if receive(t, sub).Found {
		t.Fatal("a purged article is still found")
	}
}

func TestHubKeepsLatestForSlowReader(t *testing.T) {
	article := uuid.New()
	source := &fakeSource{states: map[uuid.UUID]storage.EditingState{article: {ContentID: article, Version: 1, DraftRevision: 1}}}
	hub := NewHub(source, uuid.New(), 5*time.Millisecond)
	sub := hub.Subscribe(article)
	defer sub.Close()
	receive(t, sub)
	for version := int64(2); version <= 6; version++ {
		source.set(article, func(s *storage.EditingState) { s.Version = version })
		time.Sleep(15 * time.Millisecond)
	}
	if state := receive(t, sub); state.Version != 6 {
		t.Fatalf("slow reader got version %d, want 6", state.Version)
	}
}

func TestHubSkipsFailedPollsAndStops(t *testing.T) {
	article := uuid.New()
	source := &fakeSource{states: map[uuid.UUID]storage.EditingState{article: {ContentID: article, Version: 1, DraftRevision: 1}}, fail: true}
	hub := NewHub(source, uuid.New(), 5*time.Millisecond)
	sub := hub.Subscribe(article)
	quiet(t, sub, 40*time.Millisecond)
	source.mu.Lock()
	source.fail = false
	source.mu.Unlock()
	receive(t, sub)
	sub.Close()
	sub.Close()
	deadline := time.Now().Add(2 * time.Second)
	for {
		hub.mu.Lock()
		running := hub.running
		hub.mu.Unlock()
		if !running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("poll loop did not stop after the last subscriber left")
		}
		time.Sleep(5 * time.Millisecond)
	}
	source.mu.Lock()
	reads := source.reads
	source.mu.Unlock()
	time.Sleep(30 * time.Millisecond)
	source.mu.Lock()
	defer source.mu.Unlock()
	if source.reads != reads {
		t.Fatal("a stopped hub kept polling")
	}
}

func TestHubBoundsFollowedArticles(t *testing.T) {
	source := &fakeSource{states: map[uuid.UUID]storage.EditingState{}}
	hub := NewHub(source, uuid.New(), time.Hour)
	var subs []*Subscription
	for range MaxArticles {
		sub := hub.Subscribe(uuid.New())
		if sub == nil {
			t.Fatal("refused an article below the bound")
		}
		subs = append(subs, sub)
	}
	if hub.Subscribe(uuid.New()) != nil {
		t.Fatal("followed more than MaxArticles articles")
	}
	// Another reader of a followed article is always accepted.
	extra := hub.Subscribe(subs[0].id)
	if extra == nil {
		t.Fatal("refused a reader of a followed article")
	}
	extra.Close()
	subs[1].Close()
	if again := hub.Subscribe(uuid.New()); again == nil {
		t.Fatal("refused an article after one was released")
	} else {
		again.Close()
	}
	for _, sub := range subs {
		sub.Close()
	}
}

func TestHubConcurrentSubscribers(t *testing.T) {
	articles := make([]uuid.UUID, 150)
	source := &fakeSource{states: map[uuid.UUID]storage.EditingState{}}
	for i := range articles {
		articles[i] = uuid.New()
		source.states[articles[i]] = storage.EditingState{ContentID: articles[i], Version: 1, DraftRevision: 1}
	}
	hub := NewHub(source, uuid.New(), time.Millisecond)
	var wg sync.WaitGroup
	for i := range 300 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			article := articles[i%len(articles)]
			sub := hub.Subscribe(article)
			defer sub.Close()
			if i%3 == 0 {
				source.set(article, func(s *storage.EditingState) { s.Version++ })
			}
			select {
			case state := <-sub.Updates():
				if state.ContentID != article {
					t.Errorf("subscriber of %s got %s", article, state.ContentID)
				}
			case <-time.After(5 * time.Second):
				t.Error("no state delivered")
			}
		}()
	}
	wg.Wait()
}
