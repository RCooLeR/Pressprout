package storage

import (
	"errors"
	"github.com/google/uuid"
	"testing"
	"time"
)

func TestLayoutTypeOnlyScopeContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	site, typ, foreignSite, foreignType := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	owner := analyticsOperationSession(t, s, site, "layout-type-owner", UserGrant{Role: "admin"}, true)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typ, Namespace: "layout", Key: "article", Label: "Article"}))
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: foreignSite, TypeID: foreignType, Namespace: "layout", Key: "foreign", Label: "Foreign"}))
	issued, err := s.CreatePersonalKey(ctx, owner, "type scoped layouts", PersonalKeyPolicy{Operations: []string{"listLayouts"}, Scope: PersonalKeyScope{TypeID: &typ}, ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	_, digest, err := ParsePersonalKeyCredential(issued.Credential)
	must(err)
	a := OperationAuthority{Kind: EditorialPersonalKey, SiteID: site, ActorID: owner.ActorID, ExpectedEpoch: owner.ExpectedEpoch, KeyID: issued.Key.ID, KeyVersion: issued.Key.Version, KeyDigest: digest, Operation: "listLayouts"}
	valid, err := s.PrepareSchemaRead(ctx, a, "listLayouts", uuid.Nil)
	must(err)
	if valid.Empty {
		t.Fatal("active type scope was empty")
	}
	must(s.FenceSchemaRead(ctx, valid))
	for _, id := range []uuid.UUID{uuid.New(), foreignType} {
		_, err = s.db.ExecContext(ctx, s.bind("UPDATE site_api_keys SET scope_type_id=? WHERE site_id=? AND key_id=?"), s.id(id), s.id(site), s.id(issued.Key.ID))
		must(err)
		scope, err := s.PrepareSchemaRead(ctx, a, "listLayouts", uuid.Nil)
		must(err)
		if !scope.Empty {
			t.Fatal("missing or foreign type scope exposed layouts")
		}
		must(s.FenceSchemaRead(ctx, scope))
	}
	_, err = s.db.ExecContext(ctx, s.bind("UPDATE site_api_keys SET scope_type_id=? WHERE site_id=? AND key_id=?"), s.id(typ), s.id(site), s.id(issued.Key.ID))
	must(err)
	active, err := s.PrepareSchemaRead(ctx, a, "listLayouts", uuid.Nil)
	must(err)
	if active.Empty {
		t.Fatal("active scope became empty")
	}
	_, err = s.db.ExecContext(ctx, s.bind("UPDATE content_types SET provisioning_state='failed' WHERE site_id=? AND type_id=?"), s.id(site), s.id(typ))
	must(err)
	if err = s.FenceSchemaRead(ctx, active); !errors.Is(err, ErrEditorialCredentials) {
		t.Fatalf("type transition released stale layouts: %v", err)
	}
	inactive, err := s.PrepareSchemaRead(ctx, a, "listLayouts", uuid.Nil)
	must(err)
	if !inactive.Empty {
		t.Fatal("inactive type scope exposed layouts")
	}
	must(s.FenceSchemaRead(ctx, inactive))
}
