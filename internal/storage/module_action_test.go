package storage

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestModuleActionContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	now := time.Now().UTC()
	admin, err := store.CreateSiteUser(ctx, contractSite, "module-admin", "fixture", UserGrant{Role: "admin"}, true)
	if err != nil {
		t.Fatal(err)
	}
	translator, err := store.CreateSiteUser(ctx, contractSite, "translator", "fixture", UserGrant{Role: "translator", Locale: "en"}, false)
	if err != nil {
		t.Fatal(err)
	}
	scopedAdmin, err := store.CreateSiteUser(ctx, contractSite, "scoped-module-admin", "fixture", UserGrant{Role: "admin", Locale: "en"}, false)
	if err != nil {
		t.Fatal(err)
	}
	adminDigest, translatorDigest, scopedDigest := [32]byte{1}, [32]byte{2}, [32]byte{3}
	for _, session := range []struct {
		id     uuid.UUID
		digest [32]byte
	}{{admin, adminDigest}, {translator, translatorDigest}, {scopedAdmin, scopedDigest}} {
		if err := store.CreateUserSession(ctx, contractSite, session.id, 1, session.digest, now.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "library", Key: "resource", Label: "Resource"}); err != nil {
		t.Fatal(err)
	}
	item, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: contractSite, TypeID: contractType, ContentID: contractContent, EditorID: admin, OwnerID: admin,
		Locale: "en", Title: "Field guide", Slug: "guide", Body: []byte(`[]`),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: contractSite, ContentID: item.ContentID, ActorID: admin, ExpectedVersion: 1},
		HostID:            contractHost, Revision: 1, Path: "/en/guide", Visibility: "public",
	})
	if err != nil {
		t.Fatal(err)
	}
	const owner = "contract.actions"
	const action = owner + ".reading-time"
	pkg := ModulePackage{ID: owner, Version: "1.0.0", Digest: strings.Repeat("a", 64)}
	if err := store.RegisterModulePackages(ctx, []ModulePackage{pkg}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.OwnedModulePublishedTarget(ctx, owner, contractSite, adminDigest, item.ContentID, 1); !errors.Is(err, ErrModuleDisabled) {
		t.Fatalf("inactive owner read a target: %v", err)
	}
	if typeKey, packages, err := store.ModuleActionCatalog(ctx, contractSite, adminDigest, item.ContentID, 1); err != nil || typeKey != "resource" || slices.Contains(packages, pkg) {
		t.Fatalf("inactive package in catalog for %q: %+v, %v", typeKey, packages, err)
	}
	if err := store.SetModuleEnabled(ctx, owner, true, nil, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.SetModuleEnabled(ctx, owner, false, nil, nil); err != nil {
			t.Errorf("restore action fixture activation: %v", err)
		}
	})
	target, err := store.OwnedModulePublishedTarget(ctx, owner, contractSite, adminDigest, item.ContentID, 1)
	if err != nil || target.ActorID != admin || target.Revision != 1 || target.Generation != 1 || target.TypeKey != "resource" {
		t.Fatalf("unexpected module target: %+v %v", target, err)
	}
	if typeKey, packages, err := store.ModuleActionCatalog(ctx, contractSite, adminDigest, item.ContentID, 1); err != nil || typeKey != "resource" || !slices.Contains(packages, pkg) {
		t.Fatalf("active package missing from catalog for %q: %+v, %v", typeKey, packages, err)
	}
	for _, digest := range [][32]byte{translatorDigest, scopedDigest} {
		if _, err := store.OwnedModulePublishedTarget(ctx, owner, contractSite, digest, item.ContentID, 1); !errors.Is(err, ErrNotFound) {
			t.Fatalf("non-operator could use an operator action: %v", err)
		}
		if _, _, err := store.ModuleActionCatalog(ctx, contractSite, digest, item.ContentID, 1); !errors.Is(err, ErrNotFound) {
			t.Fatalf("non-operator could list operator actions: %v", err)
		}
	}
	if _, err := store.OwnedModulePublishedTarget(ctx, owner, contractSite, adminDigest, item.ContentID, 2); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unpublished revision eligible for module action: %v", err)
	}
	if _, _, err := store.ModuleActionCatalog(ctx, contractSite, adminDigest, item.ContentID, 2); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unpublished revision eligible for module catalog: %v", err)
	}
	for _, enabled := range []bool{false, true} {
		if err := store.SetModuleEnabled(ctx, owner, enabled, nil, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := store.RecordOwnedModuleAction(ctx, owner, contractSite, adminDigest, target, action); !errors.Is(err, ErrModuleDisabled) {
			t.Fatalf("audited a result from a previous phase with enabled=%v: %v", enabled, err)
		}
	}
	target, err = store.OwnedModulePublishedTarget(ctx, owner, contractSite, adminDigest, item.ContentID, 1)
	if err != nil {
		t.Fatal(err)
	}
	audit, err := store.RecordOwnedModuleAction(ctx, owner, contractSite, adminDigest, target, action)
	if err != nil || audit == uuid.Nil {
		t.Fatalf("audit not recorded: %v", err)
	}
	var recordedAction string
	if err := store.db.QueryRowContext(ctx, store.bind(`SELECT action FROM audit_entries WHERE audit_id=? AND site_id=? AND actor_id=? AND revision=1 AND publication_generation=1`),
		store.id(audit), store.id(contractSite), store.id(admin)).Scan(&recordedAction); err != nil || recordedAction != action {
		t.Fatalf("audit did not pin actor and revision: %q, %v", recordedAction, err)
	}
	if err := store.RevokeUserSession(ctx, contractSite, adminDigest); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RecordOwnedModuleAction(ctx, owner, contractSite, adminDigest, target, action); !errors.Is(err, ErrConflict) {
		t.Fatalf("recorded a late result after logout: %v", err)
	}
}
