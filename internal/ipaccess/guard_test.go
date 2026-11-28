package ipaccess

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

func rule(prefix string, allow bool) Rule {
	return Rule{ID: uuid.New(), Prefix: netip.MustParsePrefix(prefix), Allow: allow}
}

func TestGuardMatchesListsAndCountsRefusals(t *testing.T) {
	wide, narrow, office := rule("203.0.113.0/24", false), rule("203.0.113.128/25", false), rule("203.0.113.7/32", true)
	v6 := rule("2001:db8::/32", false)
	rules := []Rule{wide, narrow, office, v6}
	g := New(func(context.Context) ([]Rule, error) { return rules, nil })
	if err := g.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		addr    string
		blocked uuid.UUID
		allowed bool
	}{
		{"203.0.113.5", wide.ID, false},
		{"203.0.113.200", narrow.ID, false},
		{"203.0.113.7", uuid.Nil, true},
		{"::ffff:203.0.113.5", wide.ID, false},
		{"2001:db8::1", v6.ID, false},
		{"198.51.100.1", uuid.Nil, false},
	} {
		id, blocked := g.Blocked(netip.MustParseAddr(test.addr))
		if id != test.blocked || blocked != (test.blocked != uuid.Nil) || g.Allowed(netip.MustParseAddr(test.addr)) != test.allowed {
			t.Errorf("%s: blocked by %v (%t), allowed %t", test.addr, id, blocked, g.Allowed(netip.MustParseAddr(test.addr)))
		}
	}
	if _, blocked := g.Blocked(netip.Addr{}); blocked || g.Allowed(netip.Addr{}) {
		t.Fatal("an unknown client address matched a list")
	}

	served := 0
	handler := g.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { served++ }),
		func(r *http.Request) netip.Addr { return netip.MustParseAddr(r.Header.Get("X-Test-Client")) }, true)
	for _, client := range []string{"203.0.113.5", "203.0.113.6", "203.0.113.7", "198.51.100.1"} {
		request := httptest.NewRequest("POST", "/api/v1/session", nil)
		request.Header.Set("X-Test-Client", client)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if blocked := response.Code == http.StatusForbidden; blocked != (client == "203.0.113.5" || client == "203.0.113.6") {
			t.Fatalf("%s answered %d", client, response.Code)
		}
		if response.Code == http.StatusForbidden && response.Header().Get("Content-Type") != "application/problem+json" {
			t.Fatal("a blocked API request did not get a problem response")
		}
	}
	if served != 2 {
		t.Fatalf("served %d requests, want 2", served)
	}
	hits := g.Hits()
	if len(hits) != 1 || hits[wide.ID].Count != 2 || hits[wide.ID].Last.IsZero() {
		t.Fatalf("unexpected hits: %+v", hits)
	}
}

func TestGuardKeepsListsWhenReloadFails(t *testing.T) {
	block := rule("192.0.2.0/24", false)
	fail := false
	now := time.Unix(1_800_000_000, 0)
	g := New(func(context.Context) ([]Rule, error) {
		if fail {
			return nil, errors.New("database unavailable")
		}
		return []Rule{block}, nil
	})
	g.now = func() time.Time { return now }
	if err := g.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	fail = true
	if err := g.Refresh(t.Context()); err == nil {
		t.Fatal("a failed reload reported success")
	}
	if _, blocked := g.Blocked(netip.MustParseAddr("192.0.2.9")); !blocked {
		t.Fatal("a failed reload dropped the block list")
	}
}

func TestGuardIgnoresOlderSnapshots(t *testing.T) {
	old, current := rule("192.0.2.0/24", false), rule("198.51.100.0/24", false)
	release := make(chan struct{})
	var calls atomic.Int32
	g := New(func(context.Context) ([]Rule, error) {
		if calls.Add(1) == 1 {
			<-release
			return []Rule{old}, nil
		}
		return []Rule{current}, nil
	})
	done := make(chan struct{})
	go func() {
		_ = g.Refresh(context.Background())
		close(done)
	}()
	// Let the slow reload take its generation before the newer one starts.
	for calls.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	if err := g.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	close(release)
	<-done
	if _, blocked := g.Blocked(netip.MustParseAddr("198.51.100.1")); !blocked {
		t.Fatal("an older reload replaced the newer lists")
	}
}
