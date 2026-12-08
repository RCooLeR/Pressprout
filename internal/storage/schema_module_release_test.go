package storage

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

func TestSchemaModuleFieldReleaseFencesActivation(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	admin := analyticsOperationSession(t, s, contractSite, "schema-module-fence", UserGrant{Role: "admin"}, true)
	typ := uuid.New()
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: typ, Namespace: "schema", Key: "resource", Label: "Resource"}))
	pkg := ModulePackage{ID: "fixture.fields", Version: "1.0.0", Digest: strings.Repeat("a", 64)}
	_, err := s.db.ExecContext(ctx, s.bind("INSERT INTO module_states(module_id,enabled,generation,package_version,package_digest) VALUES (?,TRUE,1,?,?)"), pkg.ID, pkg.Version, pkg.Digest)
	must(err)
	plan := &projectionType{fields: []extension.ProjectionFieldBinding{{Package: pkg, Field: extension.ProjectionFieldSpec{ID: "fixture.metric", Label: "Metric"}}}, stateSQL: "SELECT module_id,generation FROM module_states WHERE enabled=TRUE AND (module_id=? AND package_version=? AND package_digest=?)", args: []any{pkg.ID, pkg.Version, pkg.Digest}}
	catalog := projectionCatalog{"resource": plan}
	s.projectionFields.Store(&catalog)
	prepare := func() SchemaReadAccess {
		t.Helper()
		p, err := s.PrepareSchemaRead(ctx, OperationAuthority(admin), "listEditorialModuleFields", typ)
		must(err)
		return p
	}
	original := prepare()
	fields, err := s.EditorialModuleFields(ctx, contractSite, typ)
	must(err)
	if len(fields) != 1 {
		t.Fatal("enabled fixture field missing")
	}
	must(s.SetModuleEnabled(ctx, pkg.ID, false, nil, nil))
	if err = s.FenceSchemaRead(ctx, original); err == nil {
		t.Fatal("disabled field released")
	}
	disabled := prepare()
	fields, err = s.EditorialModuleFields(ctx, contractSite, typ)
	must(err)
	if len(fields) != 0 {
		t.Fatal("disabled field exposed")
	}
	must(s.SetModuleEnabled(ctx, pkg.ID, true, nil, nil))
	if err = s.FenceSchemaRead(ctx, original); err == nil {
		t.Fatal("disable-enable ABA retained old generation")
	}
	if err = s.FenceSchemaRead(ctx, disabled); err == nil {
		t.Fatal("disabled-state result survived enable")
	}
	fresh := prepare()
	must(s.FenceSchemaRead(ctx, fresh))
	replacement := *plan
	changed := projectionCatalog{"resource": &replacement}
	s.projectionFields.Store(&changed)
	if err = s.FenceSchemaRead(ctx, fresh); err == nil {
		t.Fatal("changed compiled plan released old result")
	}
	empty := projectionCatalog{}
	s.projectionFields.Store(&empty)
	noPlan := prepare()
	must(s.FenceSchemaRead(ctx, noPlan))
	s.projectionFields.Store(&catalog)
	if err = s.FenceSchemaRead(ctx, noPlan); err == nil {
		t.Fatal("empty plan survived new compiled plan")
	}
	// A plan with an absent owner is fenced if that owner is subsequently installed.
	missingPlan := &projectionType{fields: []extension.ProjectionFieldBinding{{Package: ModulePackage{ID: "missing.owner"}}}}
	missingCatalog := projectionCatalog{"resource": missingPlan}
	s.projectionFields.Store(&missingCatalog)
	missing := prepare()
	must(s.SetModuleEnabled(ctx, "missing.owner", true, nil, nil))
	if err = s.FenceSchemaRead(ctx, missing); err == nil {
		t.Fatal("missing owner survived installation")
	}
}
