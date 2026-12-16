package storage

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

func TestNetworkProvisionContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	expect := func(err, want error) {
		t.Helper()
		if !errors.Is(err, want) {
			t.Fatalf("got %v, want %v", err, want)
		}
	}
	installed, err := store.InstallSite(ctx, "network-owner", "fixture-verifier", builtinmodules.Everything())
	must(err)
	site := installed.SiteID
	owner, err := store.SiteUserCredential(ctx, site, "network-owner")
	must(err)
	operator, err := store.CreateSiteUser(ctx, site, "network-operator", "fixture-verifier", UserGrant{Role: "editor"}, false)
	must(err)
	must(store.EnableNetworkDirectory(ctx, site, operator))
	ownerToken, token := [32]byte{1}, [32]byte{2}
	must(store.CreateUserSession(ctx, site, owner.UserID, 1, ownerToken, store.now().Add(time.Hour)))
	must(store.CreateUserSession(ctx, site, operator, 1, token, store.now().Add(time.Hour)))
	const key, name, public, desk = "first-site", "First publication", "https://first.example", "https://desk.first.example"
	_, err = store.PrepareNetworkSite(ctx, site, ownerToken, key, name, public, desk)
	expect(err, ErrForbidden)
	_, err = store.PrepareNetworkSite(ctx, site, token, "First", name, public, desk)
	expect(err, ErrInvalid)

	type result struct {
		entry NetworkSite
		err   error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	for range 2 {
		go func() {
			<-start
			entry, err := store.PrepareNetworkSite(ctx, site, token, key, name, "https://FIRST.EXAMPLE:443", desk)
			results <- result{entry, err}
		}()
	}
	close(start)
	a, b := <-results, <-results
	must(a.err)
	must(b.err)
	pending := a.entry
	if pending != b.entry || pending.SiteID == uuid.Nil || pending.HostID == uuid.Nil || pending.SiteID == pending.HostID ||
		pending.SiteID.Version() != 7 || pending.HostID.Version() != 7 ||
		pending.ProvisionKey != key || !pending.CanCancel || pending.ProvisionState != provisionPending || pending.Version != 1 || pending.PublicOrigin != public {
		t.Fatalf("concurrent retries did not share one canonical receipt: %+v %+v", a.entry, b.entry)
	}
	_, err = store.PrepareNetworkSite(ctx, site, token, key, name+" changed", public, desk)
	expect(err, ErrConflict)
	_, err = store.AddNetworkSite(ctx, site, token, pending)
	expect(err, ErrConflict)
	_, err = store.UpdateNetworkSite(ctx, site, token, pending.Version, pending)
	expect(err, ErrConflict)
	manual := NetworkSite{SiteID: uuid.New(), HostID: uuid.New(), DisplayName: "Manual",
		PublicOrigin: "https://manual.example", DeskOrigin: "https://desk.manual.example"}
	_, err = store.AddNetworkSite(ctx, site, token, manual)
	must(err)
	_, err = store.PrepareNetworkSite(ctx, site, token, "manual-cross", name, manual.DeskOrigin, "https://unused.example")
	expect(err, ErrConflict)
	other, err := store.PrepareNetworkSite(ctx, site, token, "second-site", "Second publication", "https://second.example", "https://SECOND.example:443")
	must(err)
	shared, err := store.NetworkProvision(ctx, site, "second-site")
	must(err)
	if shared != other || shared.PublicOrigin != shared.DeskOrigin {
		t.Fatalf("shared origin provision did not round trip: %+v", shared)
	}
	if other.SiteID == pending.SiteID || other.HostID == pending.HostID {
		t.Fatal("independent plans shared an identity")
	}
	current, err := store.NetworkProvision(ctx, site, key)
	must(err)
	if current != pending {
		t.Fatalf("local lookup changed the plan: %+v", current)
	}
	must(store.RemoveNetworkSite(ctx, site, token, pending.SiteID, pending.HostID, pending.Version))
	cancelled := pending
	pending, err = store.PrepareNetworkSite(ctx, site, token, key, cancelled.DisplayName, cancelled.PublicOrigin, cancelled.DeskOrigin)
	must(err)
	_, err = store.BindNetworkProvision(ctx, site, key, cancelled.SiteID, [32]byte{7})
	expect(err, ErrConflict)
	destination, wrong := [32]byte{5}, [32]byte{6}
	_, err = store.CompleteNetworkProvision(ctx, site, key, pending.SiteID, pending.HostID, destination)
	expect(err, ErrConflict)
	_, err = store.BindNetworkProvision(ctx, site, key, pending.SiteID, [32]byte{})
	expect(err, ErrInvalid)
	_, err = store.BindNetworkProvision(ctx, site, key, pending.SiteID, destination)
	must(err)
	_, err = store.BindNetworkProvision(ctx, site, key, pending.SiteID, destination)
	must(err)
	expect(store.RemoveNetworkSite(ctx, site, token, pending.SiteID, pending.HostID, pending.Version), ErrConflict)
	_, err = store.BindNetworkProvision(ctx, site, key, pending.SiteID, wrong)
	expect(err, ErrConflict)
	_, err = store.BindNetworkProvision(ctx, site, other.ProvisionKey, other.SiteID, destination)
	expect(err, ErrConflict)
	_, err = store.CompleteNetworkProvision(ctx, site, key, pending.SiteID, uuid.New(), destination)
	expect(err, ErrConflict)
	_, err = store.CompleteNetworkProvision(ctx, site, key, pending.SiteID, pending.HostID, wrong)
	expect(err, ErrConflict)

	must(store.DisableNetworkDirectory(ctx, site))
	_, err = store.NetworkProvision(ctx, site, key)
	expect(err, ErrForbidden)
	_, err = store.CompleteNetworkProvision(ctx, site, key, pending.SiteID, pending.HostID, destination)
	expect(err, ErrForbidden)
	must(store.EnableNetworkDirectory(ctx, site, operator))
	ready, err := store.CompleteNetworkProvision(ctx, site, key, pending.SiteID, pending.HostID, destination)
	must(err)
	if ready.ProvisionState != provisionInstalled || ready.CanCancel || ready.Version != 2 {
		t.Fatalf("provision completion returned %+v", ready)
	}
	replayed, err := store.CompleteNetworkProvision(ctx, site, key, pending.SiteID, pending.HostID, destination)
	must(err)
	if ready != replayed {
		t.Fatal("identical completion advanced the version")
	}
	_, err = store.BindNetworkProvision(ctx, site, key, pending.SiteID, wrong)
	expect(err, ErrConflict)
	ready, err = store.ActivateNetworkSite(ctx, site, token, ready.SiteID, ready.HostID, ready.Version)
	must(err)
	if ready.ProvisionState != provisionReady || ready.Version != 3 {
		t.Fatalf("activation: %+v", ready)
	}
	ready.DisplayName = "Completed publication"
	updated, err := store.UpdateNetworkSite(ctx, site, token, ready.Version, ready)
	must(err)
	if updated.ProvisionKey != key || updated.ProvisionState != provisionReady || updated.Version != 4 {
		t.Fatalf("directory edit lost a completed plan: %+v", updated)
	}
	items, err := store.NetworkSites(ctx, site, token, uuid.Nil, 10)
	must(err)
	if len(items) != 3 {
		t.Fatalf("partial plans or directory records survived a conflict: %+v", items)
	}
	must(store.VerifyNetworkDirectory(ctx))
	_, err = store.db.ExecContext(ctx, store.bind("UPDATE network_provisions SET destination_fingerprint=? WHERE provision_key=?"),
		make([]byte, 32), key)
	must(err)
	if err := store.VerifyNetworkDirectory(ctx); err == nil {
		t.Fatal("restored completed plan admitted an invalid fingerprint")
	}
}
