package storage

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

func TestNetworkDirectoryContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want := func(err, expected error) {
		t.Helper()
		if !errors.Is(err, expected) {
			t.Fatalf("got %v, want %v", err, expected)
		}
	}
	installation, err := store.InstallSite(ctx, "network-owner", "fixture-verifier", builtinmodules.Everything())
	must(err)
	primary := installation.SiteID
	admin, err := store.SiteUserCredential(ctx, primary, "network-owner")
	must(err)
	operator, err := store.CreateSiteUser(ctx, primary, "network-operator", "fixture-verifier", UserGrant{Role: "editor"}, false)
	must(err)

	adminDigest, digest := [32]byte{1}, [32]byte{2}
	must(store.CreateUserSession(ctx, primary, admin.UserID, 1, adminDigest, store.now().Add(time.Hour)))
	must(store.CreateUserSession(ctx, primary, operator, 1, digest, store.now().Add(time.Hour)))
	assertOperator := func(scope uuid.UUID, token [32]byte, expected bool) {
		t.Helper()
		allowed, err := store.NetworkDirectoryOperator(ctx, scope, token)
		must(err)
		if allowed != expected {
			t.Fatalf("network operator = %v, want %v", allowed, expected)
		}
	}
	assertOperator(primary, digest, false)
	_, err = store.NetworkSites(ctx, primary, adminDigest, uuid.Nil, 10)
	want(err, ErrForbidden)
	want(store.EnableNetworkDirectory(ctx, uuid.New(), operator), ErrNotFound)
	must(store.EnableNetworkDirectory(ctx, primary, operator))
	assertOperator(primary, digest, true)
	assertOperator(primary, adminDigest, false)
	assertOperator(uuid.New(), digest, false)

	site := NetworkSite{SiteID: uuid.New(), HostID: uuid.New(), DisplayName: "Resource bibliothèque",
		PublicOrigin: "https://Public.Example.:443", DeskOrigin: "https://desk.example"}
	_, err = store.AddNetworkSite(ctx, primary, adminDigest, site)
	want(err, ErrForbidden)
	sharedHost := site
	sharedHost.DeskOrigin = "https://public.example:8443"
	_, err = store.AddNetworkSite(ctx, primary, digest, sharedHost)
	want(err, ErrInvalid)
	first, err := store.AddNetworkSite(ctx, primary, digest, site)
	must(err)
	if first.Version != 1 || first.PublicOrigin != "https://public.example" {
		t.Fatalf("noncanonical creation receipt %+v", first)
	}
	replayed, err := store.AddNetworkSite(ctx, primary, digest, site)
	must(err)
	if replayed != first {
		t.Fatal("identical create advanced the directory version")
	}
	other := NetworkSite{SiteID: uuid.New(), HostID: uuid.New(), DisplayName: "Other site",
		PublicOrigin: "https://desk.example:443", DeskOrigin: "https://desk.other.example"}
	_, err = store.AddNetworkSite(ctx, primary, digest, other)
	want(err, ErrConflict)
	other.PublicOrigin = "https://other.example"
	second, err := store.AddNetworkSite(ctx, primary, digest, other)
	must(err)
	self := NetworkSite{SiteID: primary, HostID: installation.HostID, DisplayName: "Network home",
		PublicOrigin: "https://network.example", DeskOrigin: "https://NETWORK.example:443"}
	_, err = store.AddNetworkSite(ctx, primary, digest, self)
	must(err)
	self.PublicOrigin, self.DeskOrigin = "https://network.example", "https://network.example"
	self.Version = 1
	replayed, err = store.AddNetworkSite(ctx, primary, digest, self)
	must(err)
	if replayed != self {
		t.Fatalf("shared origin did not round trip: %+v", replayed)
	}
	conflict := other
	conflict.SiteID, conflict.HostID = uuid.New(), uuid.New()
	conflict.PublicOrigin, conflict.DeskOrigin = self.PublicOrigin, self.PublicOrigin
	_, err = store.AddNetworkSite(ctx, primary, digest, conflict)
	want(err, ErrConflict)
	want(store.RemoveNetworkSite(ctx, primary, digest, primary, self.HostID, self.Version), ErrConflict)
	conflict.PublicOrigin, conflict.DeskOrigin = "https://network.example:8443", "https://newdesk.example"
	_, err = store.AddNetworkSite(ctx, primary, digest, conflict)
	want(err, ErrConflict)
	_, err = store.PrepareNetworkSite(ctx, primary, digest, "newdesk", "New", conflict.PublicOrigin, conflict.DeskOrigin)
	want(err, ErrConflict)
	collision := second
	collision.DeskOrigin = "https://public.example:8443"
	_, err = store.UpdateNetworkSite(ctx, primary, digest, second.Version, collision)
	want(err, ErrConflict)
	conflict.PublicOrigin = collision.DeskOrigin
	sharedPublic, err := store.AddNetworkSite(ctx, primary, digest, conflict)
	must(err)
	must(store.RemoveNetworkSite(ctx, primary, digest, sharedPublic.SiteID, sharedPublic.HostID, sharedPublic.Version))
	split := self
	split.DeskOrigin = "https://desk.network.example"
	split, err = store.UpdateNetworkSite(ctx, primary, digest, self.Version, split)
	must(err)
	self.Version = split.Version
	self, err = store.UpdateNetworkSite(ctx, primary, digest, split.Version, self)
	must(err)
	changed := first
	changed.HostID = uuid.New()
	_, err = store.UpdateNetworkSite(ctx, primary, digest, 1, changed)
	want(err, ErrConflict)
	changed = first
	changed.DeskOrigin = second.PublicOrigin
	_, err = store.UpdateNetworkSite(ctx, primary, digest, 1, changed)
	want(err, ErrConflict)
	changed.DeskOrigin = "https://desk.revised.example"
	changed.DisplayName = "Revised press"
	updated, err := store.UpdateNetworkSite(ctx, primary, digest, 1, changed)
	must(err)
	if updated.Version != 2 {
		t.Fatalf("unexpected version after rolled-back origin conflict: %+v", updated)
	}
	_, err = store.UpdateNetworkSite(ctx, primary, digest, 1, changed)
	want(err, ErrConflict)
	list, err := store.NetworkSites(ctx, primary, digest, uuid.Nil, 101)
	must(err)
	if len(list) != 3 {
		t.Fatalf("partial origin claim survived the conflict: %+v", list)
	}
	for _, entry := range list {
		if entry.SiteID == self.SiteID && entry != self {
			t.Fatalf("shared origin update did not round trip: %+v", entry)
		}
	}
	tail, err := store.NetworkSites(ctx, primary, digest, list[0].SiteID, 1)
	must(err)
	if len(tail) != 1 || tail[0] != list[1] {
		t.Fatalf("keyset did not advance by site ID: %+v", tail)
	}

	must(store.VerifyNetworkDirectory(ctx))
	_, err = store.db.ExecContext(ctx, "UPDATE network_site_origins SET origin='https://other.example:443' WHERE origin='https://other.example'")
	must(err)
	if err := store.VerifyNetworkDirectory(ctx); err == nil {
		t.Fatal("verification admitted a noncanonical origin")
	}
	_, err = store.db.ExecContext(ctx, "UPDATE network_site_origins SET origin='https://other.example' WHERE origin='https://other.example:443'")
	must(err)

	must(store.DisableNetworkDirectory(ctx, primary))
	must(store.DisableNetworkDirectory(ctx, primary))
	assertOperator(primary, digest, false)
	_, err = store.UpdateNetworkSite(ctx, primary, digest, 2, changed)
	want(err, ErrForbidden)
	must(store.VerifyNetworkDirectory(ctx))
	must(store.EnableNetworkDirectory(ctx, primary, admin.UserID))
	assertOperator(primary, digest, false)
	assertOperator(primary, adminDigest, true)
	list, err = store.NetworkSites(ctx, primary, adminDigest, uuid.Nil, 101)
	must(err)
	if len(list) != 3 {
		t.Fatal("re-enabling discarded the persisted directory")
	}
	must(store.RevokeUserSession(ctx, primary, adminDigest))
	_, err = store.NetworkSites(ctx, primary, adminDigest, uuid.Nil, 10)
	want(err, ErrForbidden)

	_, err = store.db.ExecContext(ctx, store.bind("INSERT INTO "+store.restoreTable()+
		" (singleton,site_id,cache_epoch,runtime_digest,phase) VALUES (1,?,?,?,'restoring')"), primary.String(), uuid.NewString(), "fixture")
	must(err)
	want(store.EnableNetworkDirectory(ctx, primary, operator), ErrRestoreMaintenance)
	want(store.DisableNetworkDirectory(ctx, primary), ErrRestoreMaintenance)
	_, err = store.AddNetworkSite(ctx, primary, digest, first)
	want(err, ErrRestoreMaintenance)
	must(store.VerifyNetworkDirectory(ctx))
}
