package storage

import (
	"context"
	"crypto/sha256"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestNavigationConcurrentFirstSaveContract(t *testing.T) {
	parent, s, _, _ := contractStore(t, false)
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	admin := analyticsOperationSession(t, s, contractSite, "menu-first-save", UserGrant{Role: "admin"}, true)
	ready1, ready2 := make(chan struct{}), make(chan struct{})
	go1, go2 := make(chan struct{}), make(chan struct{})
	var arrivals atomic.Int32
	s.provisionHook = func(point string) error {
		if point != "navigation:before-first-insert" {
			return nil
		}
		ready, resume := ready1, go1
		if arrivals.Add(1) == 2 {
			ready, resume = ready2, go2
		}
		close(ready)
		select {
		case <-resume:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	wait := func(ch <-chan struct{}) {
		t.Helper()
		select {
		case <-ch:
		case <-ctx.Done():
			t.Fatal("menu save barrier stalled")
		}
	}
	nativeDone := make(chan error, 1)
	go func() {
		_, err := s.SaveNavigationMenu(ctx, contractSite, admin.ActorID, "en", "primary", 0, []NavigationEntry{{Label: "Native", URL: "/"}})
		nativeDone <- err
	}()
	wait(ready1)
	type response struct {
		result OperationNavigationResult
		err    error
	}
	machineDone := make(chan response, 1)
	go func() {
		result, err := s.WriteOperationNavigationMenu(ctx, OperationAuthority(admin), "en", "primary", 0, []NavigationEntry{{Label: "Machine", URL: "/"}}, nil)
		machineDone <- response{result, err}
	}()
	wait(ready2)
	close(go1)
	select {
	case err := <-nativeDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("native menu save stalled")
	}
	close(go2)
	var reply response
	select {
	case reply = <-machineDone:
	case <-ctx.Done():
		t.Fatal("machine menu save stalled")
	}
	s.provisionHook = nil
	if reply.err != nil {
		t.Fatal(reply.err)
	}
	if !reply.result.Conflict || reply.result.Release.Committed() || reply.result.Menu.Version != 1 || reply.result.Menu.Entries[0].Label != "Native" {
		t.Fatal("concurrent first menu save lost CAS")
	}
	if err := s.FenceOperationRelease(ctx, reply.result.Release); err != nil {
		t.Fatal(err)
	}
}

func TestNavigationTargetAndExpiryContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	now := sharedMCPClock
	s.now = func() time.Time { return now }
	owner := analyticsOperationSession(t, s, contractSite, "menu-expiry-admin", UserGrant{Role: "admin"}, true)
	if err := s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "menu", Label: "Menu"}); err != nil {
		t.Fatal(err)
	}
	draft, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: owner.ActorID, EditorID: owner.ActorID, Locale: "uk", Title: "Other locale", Slug: "other", Body: []byte(`[]`)})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.WriteOperationNavigationMenu(ctx, OperationAuthority(owner), "en", "primary", 0, []NavigationEntry{{Label: "Other", ContentID: &draft.ContentID}}, nil)
	if !errors.Is(err, ErrInvalid) {
		t.Fatal("cross-locale target accepted", err)
	}
	config, err := s.ConfigureRemoteMCP(ctx, contractSite, 0, true, sha256.Sum256([]byte("menu-expiry")))
	if err != nil {
		t.Fatal(err)
	}
	delegated := issueAnalyticsOAuth(t, ctx, s, owner, config, "saveNavigationMenu")
	authority, err := s.LookupRemoteMCPOperation(ctx, delegated.authority, "saveNavigationMenu")
	if err != nil {
		t.Fatal(err)
	}
	saved, err := s.WriteOperationNavigationMenu(ctx, authority, "en", "oauth-audit", 0, []NavigationEntry{{Label: "Home", URL: "/"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var auditedActor uuid.UUID
	err = s.db.QueryRowContext(ctx, s.bind("SELECT actor_id FROM navigation_menu_audit WHERE site_id=? AND locale=? AND menu_key=? AND version=?"), s.id(contractSite), "en", "oauth-audit", saved.Menu.Version).Scan(&auditedActor)
	if err != nil || auditedActor != owner.ActorID {
		t.Fatalf("MCP native menu audit lost real actor: %v %s", err, auditedActor)
	}
	s.provisionHook = func(point string) error {
		if point == "navigation-operation:before-commit" {
			now = sharedMCPClock.Add(16 * time.Minute)
		}
		return nil
	}
	result, err := s.WriteOperationNavigationMenu(ctx, authority, "en", "primary", 0, []NavigationEntry{{Label: "Home", URL: "/"}}, nil)
	s.provisionHook = nil
	now = sharedMCPClock
	if !errors.Is(err, ErrEditorialCredentials) || result.Release.Committed() {
		t.Fatal("expired menu write committed")
	}
	menu, err := s.NavigationMenu(ctx, contractSite, "en", "primary")
	if err != nil || menu.Version != 0 {
		t.Fatal("expired menu mutation was not rolled back")
	}
}
