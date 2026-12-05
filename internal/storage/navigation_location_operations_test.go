package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNavigationLocationOperationsContract(t *testing.T) {
	ctx, s, engine, dsn := contractStore(t, false)
	now := sharedMCPClock
	s.now = func() time.Time { return now }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want := func(err, expected error) {
		t.Helper()
		if !errors.Is(err, expected) {
			t.Fatalf("got %v want %v", err, expected)
		}
	}
	owner := analyticsOperationSession(t, s, contractSite, "navigation-location-owner", UserGrant{Role: "admin"}, true)
	menu, err := s.SaveNavigationMenu(ctx, contractSite, owner.ActorID, "en", "main", 0, []NavigationEntry{})
	must(err)
	_, err = s.SaveNavigationMenu(ctx, contractSite, owner.ActorID, "uk", "uk-only", 0, []NavigationEntry{})
	must(err)
	operations := []string{"getNavigationLocations", "assignNavigationLocations", "deleteNavigationMenu"}
	deadline := now.Add(45 * time.Minute)
	issued, err := s.CreatePersonalKey(ctx, owner, "Location operations", PersonalKeyPolicy{Capabilities: keyCapabilities(operations), ExpiresAt: deadline})
	must(err)
	_, digest, err := ParsePersonalKeyCredential(issued.Credential)
	must(err)
	key := OperationAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: owner.ActorID, ExpectedEpoch: owner.ExpectedEpoch, KeyID: issued.Key.ID, KeyDigest: digest, KeyVersion: 1, Operation: "getNavigationLocations"}
	read, err := s.ReadOperationNavigationLocations(ctx, key, "en")
	must(err)
	must(s.FenceNavigationLocationsRelease(ctx, read.Release))
	if read.Theme != nil || len(read.Assignments) != 0 {
		t.Fatal("initial theme/location state changed")
	}
	theme := &ThemeReference{ID: "fixture.theme", Version: "1.0.0", Digest: strings.Repeat("a", 64)}
	state, err := s.SetTheme(ctx, contractSite, 0, theme)
	must(err)
	want(s.FenceNavigationLocationsRelease(ctx, read.Release), ErrConflict)
	_, err = s.SetTheme(ctx, contractSite, state.Generation, nil)
	must(err)
	want(s.FenceNavigationLocationsRelease(ctx, read.Release), ErrConflict)
	key.Operation = "assignNavigationLocations"
	change := []NavigationLocation{{Location: "primary", MenuKey: "main"}, {Location: "retained", MenuKey: "main"}}
	assigned, err := s.WriteOperationNavigationLocations(ctx, key, "en", change)
	must(err)
	must(s.FenceNavigationLocationsRelease(ctx, assigned.Release))
	if !assigned.Release.Committed() || len(assigned.Assignments) != 2 {
		t.Fatal("native partial assignment changed")
	}
	generation := func(location string) int64 {
		t.Helper()
		var n int64
		must(s.db.QueryRowContext(ctx, s.bind("SELECT generation FROM dependency_generations WHERE site_id=? AND scope='navigation' AND scope_key=?"), s.id(contractSite), navigationScopeKey("en", location)).Scan(&n))
		return n
	}
	before := generation("primary")
	_, err = s.WriteOperationNavigationLocations(ctx, key, "en", []NavigationLocation{{Location: "primary", MenuKey: "main"}})
	must(err)
	if generation("primary") != before {
		t.Fatal("same assignment invalidated public navigation")
	}
	partial, err := s.WriteOperationNavigationLocations(ctx, key, "en", []NavigationLocation{{Location: "primary", MenuKey: ""}})
	must(err)
	if len(partial.Assignments) != 1 || partial.Assignments[0].Location != "retained" || generation("primary") != before+1 {
		t.Fatal("clear lost retained assignments/invalidation")
	}
	_, err = s.WriteOperationNavigationLocations(ctx, key, "en", []NavigationLocation{{Location: "wrong", MenuKey: "uk-only"}})
	want(err, ErrInvalid)
	_, err = s.WriteOperationNavigationLocations(ctx, key, "en", []NavigationLocation{{Location: "twice", MenuKey: "main"}, {Location: "twice", MenuKey: ""}})
	want(err, ErrInvalid)
	// A known commit-time expiry refusal rolls back assignments and generations.
	s.provisionHook = func(point string) error {
		if point == "navigation-locations-operation:before-commit" {
			now = deadline
		}
		return nil
	}
	expired, err := s.WriteOperationNavigationLocations(ctx, key, "en", []NavigationLocation{{Location: "expired", MenuKey: "main"}})
	s.provisionHook = nil
	now = sharedMCPClock
	want(err, ErrEditorialCredentials)
	if expired.Release.Committed() {
		t.Fatal("expired write marked committed")
	}
	after, err := s.NavigationLocations(ctx, contractSite, "en")
	must(err)
	if len(after) != 1 {
		t.Fatal("expired assignment escaped rollback")
	}
	key.Operation = "deleteNavigationMenu"
	s.provisionHook = func(point string) error {
		if point == "navigation-delete-operation:before-commit" {
			now = deadline
		}
		return nil
	}
	expiredDelete, err := s.DeleteOperationNavigationMenu(ctx, key, "en", "main", menu.Version)
	s.provisionHook = nil
	now = sharedMCPClock
	want(err, ErrEditorialCredentials)
	if expiredDelete.Release.Committed() {
		t.Fatal("expired deletion marked committed")
	}
	kept, err := s.NavigationMenu(ctx, contractSite, "en", "main")
	must(err)
	if kept.Version != menu.Version {
		t.Fatal("expired delete escaped rollback")
	}
	config, err := s.ConfigureRemoteMCP(ctx, contractSite, 0, true, [32]byte{1})
	must(err)
	delegated := issueAnalyticsOAuth(t, ctx, s, owner, config, "admin:write", "deleteNavigationMenu")
	oauth, err := s.LookupRemoteMCPOperation(ctx, delegated.authority, "deleteNavigationMenu")
	must(err)
	before = generation("retained")
	deleted, err := s.DeleteOperationNavigationMenu(ctx, oauth, "en", "main", menu.Version)
	must(err)
	must(s.FenceOperationRelease(ctx, deleted.Release))
	if !deleted.Release.Committed() || generation("retained") != before+1 {
		t.Fatal("delete lost public invalidation")
	}
	after, err = s.NavigationLocations(ctx, contractSite, "en")
	must(err)
	if len(after) != 0 {
		t.Fatal("delete did not cascade location assignment")
	}
	var actor string
	must(s.db.QueryRowContext(ctx, s.bind("SELECT actor_id FROM navigation_menu_audit WHERE site_id=? AND locale=? AND menu_key=? AND version=?"), s.id(contractSite), "en", "main", menu.Version+1).Scan(&actor))
	if actor != owner.ActorID.String() {
		t.Fatal("OAuth delete lost real native audit actor")
	}
	recreated, err := s.SaveNavigationMenu(ctx, contractSite, owner.ActorID, "en", "main", 0, []NavigationEntry{})
	must(err)
	if recreated.Version != menu.Version+2 {
		t.Fatal("recreated menu reused audited version")
	}
	stale, err := s.DeleteOperationNavigationMenu(ctx, key, "en", "main", menu.Version)
	must(err)
	if !stale.Conflict || stale.Missing || stale.Version != recreated.Version || stale.Release.Committed() {
		t.Fatal("native delete CAS changed")
	}
	must(s.FenceOperationRelease(ctx, stale.Release))
	key.Operation = "getNavigationLocations"
	read, err = s.ReadOperationNavigationLocations(ctx, key, "en")
	must(err)
	_, err = s.RevokePersonalKey(ctx, owner, issued.Key.ID, 1)
	must(err)
	want(s.FenceNavigationLocationsRelease(ctx, read.Release), ErrEditorialCredentials)
	// Both mutations use the shared real lost-ack wrapper, never replaying a commit.
	connector, err := s.db.Driver().(driver.DriverContext).OpenConnector(dsn)
	must(err)
	var commits atomic.Int32
	db := sql.OpenDB(navigationAckConnector{connector, &commits})
	wrapped, err := Open(ctx, engine, dsn, WithClock(s.now))
	must(err)
	must(wrapped.db.Close())
	wrapped.db = db
	defer wrapped.Close()
	op := OperationAuthority(owner)
	_, err = wrapped.WriteOperationNavigationLocations(ctx, op, "en", []NavigationLocation{{Location: "ack", MenuKey: "main"}})
	want(err, ErrWriteOutcomeUnknown)
	want(err, navigationCommitAckLost)
	if commits.Load() != 1 {
		t.Fatal("assignment replayed uncertain commit")
	}
	_, err = wrapped.DeleteOperationNavigationMenu(ctx, op, "en", "main", recreated.Version)
	want(err, ErrWriteOutcomeUnknown)
	want(err, navigationCommitAckLost)
	if commits.Load() != 2 {
		t.Fatal("deletion replayed uncertain commit")
	}
	final, err := s.NavigationMenu(ctx, contractSite, "en", "main")
	must(err)
	if final.Version != 0 {
		t.Fatal("lost delete acknowledgement undid durable commit")
	}
}

func TestNavigationAssignmentDeleteConcurrencyContract(t *testing.T) {
	parent, s, _, _ := contractStore(t, false)
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	owner := analyticsOperationSession(t, s, contractSite, "navigation-location-race", UserGrant{Role: "admin"}, true)
	menu, err := s.SaveNavigationMenu(ctx, contractSite, owner.ActorID, "en", "main", 0, []NavigationEntry{})
	if err != nil {
		t.Fatal(err)
	}
	ready, resume := make(chan struct{}), make(chan struct{})
	deleteReady := make(chan struct{})
	var first atomic.Bool
	s.provisionHook = func(point string) error {
		if point == "navigation-locations:menu-locked" && first.CompareAndSwap(false, true) {
			close(ready)
			select {
			case <-resume:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if point == "navigation-delete:before-menu-lock" {
			select {
			case <-deleteReady:
			default:
				close(deleteReady)
			}
		}
		return nil
	}
	assigned := make(chan error, 1)
	deleted := make(chan error, 1)
	go func() {
		_, err := s.WriteOperationNavigationLocations(ctx, OperationAuthority(owner), "en", []NavigationLocation{{Location: "header", MenuKey: "main"}})
		assigned <- err
	}()
	select {
	case <-ready:
	case <-ctx.Done():
		t.Fatal("assignment did not acquire target menu")
	}
	go func() {
		_, err := s.DeleteOperationNavigationMenu(ctx, OperationAuthority(owner), "en", "main", menu.Version)
		deleted <- err
	}()
	select {
	case <-deleteReady:
	case <-ctx.Done():
		t.Fatal("delete did not reach the target lock")
	}
	// The held target-menu share lock orders deletion after assignment commit.
	close(resume)
	for _, done := range []<-chan error{assigned, deleted} {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal("assignment/delete ordering stalled")
		}
	}
	s.provisionHook = nil
	entries, err := s.NavigationLocations(ctx, contractSite, "en")
	if err != nil || len(entries) != 0 {
		t.Fatal("delete missed concurrent assignment cascade", err)
	}
}

func TestNavigationConcurrentFirstAssignmentContract(t *testing.T) {
	parent, s, _, _ := contractStore(t, false)
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	owner := analyticsOperationSession(t, s, contractSite, "navigation-first-location", UserGrant{Role: "admin"}, true)
	for _, key := range []string{"first", "second"} {
		if _, err := s.SaveNavigationMenu(ctx, contractSite, owner.ActorID, "en", key, 0, []NavigationEntry{}); err != nil {
			t.Fatal(err)
		}
	}
	ready1, ready2, resume1, resume2 := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	var arrivals atomic.Int32
	s.provisionHook = func(point string) error {
		if point != "navigation-locations:before-first-insert" {
			return nil
		}
		ready, resume := ready1, resume1
		if arrivals.Add(1) == 2 {
			ready, resume = ready2, resume2
		}
		close(ready)
		select {
		case <-resume:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	first, second := make(chan error, 1), make(chan error, 1)
	start := func(menu string, done chan<- error) {
		go func() {
			_, err := s.WriteOperationNavigationLocations(ctx, OperationAuthority(owner), "en", []NavigationLocation{{Location: "header", MenuKey: menu}})
			done <- err
		}()
	}
	wait := func(ch <-chan struct{}) {
		t.Helper()
		select {
		case <-ch:
		case <-ctx.Done():
			t.Fatal("first assignment barrier stalled")
		}
	}
	start("first", first)
	wait(ready1)
	start("second", second)
	wait(ready2)
	close(resume1)
	select {
	case err := <-first:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("first assignment stalled")
	}
	close(resume2)
	select {
	case err := <-second:
		if !errors.Is(err, ErrConflict) || errors.Is(err, ErrWriteOutcomeUnknown) {
			t.Fatal("known first-insert rollback misclassified", err)
		}
	case <-ctx.Done():
		t.Fatal("second assignment stalled")
	}
	s.provisionHook = nil
	entries, err := s.NavigationLocations(ctx, contractSite, "en")
	if err != nil || len(entries) != 1 || entries[0].MenuKey != "first" {
		t.Fatal("first assignment lost atomicity", err)
	}
}
