package extension

import (
	"testing"
	"testing/fstest"
)

func TestManifestAdminCapabilityValidationAndDescribe(t *testing.T) {
	validFS := fstest.MapFS{
		"module.json": {Data: []byte(`{
			"id": "acme.editorial",
			"version": "1.0.0",
			"extension_api": "^1.1.0",
			"kind": "trusted-go",
			"admin_capability": "content"
		}`)},
	}
	b := NewBuilder()
	if err := b.ModuleWithHandlers(validFS, Handlers{}); err != nil {
		t.Fatalf("valid admin_capability rejected: %v", err)
	}
	reg, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if got := reg.ModuleAdminCapability("acme.editorial"); got != "content" {
		t.Fatalf("ModuleAdminCapability = %q, want content", got)
	}
	if got := reg.ModuleAdminCapability("unknown.mod"); got != "settings" {
		t.Fatalf("default ModuleAdminCapability = %q, want settings", got)
	}
	manifest := DescribeAdminModules(reg)
	if len(manifest.Modules) != 1 || manifest.Modules[0].RequiredCapability != "content" {
		t.Fatalf("DescribeAdminModules = %+v", manifest.Modules)
	}

	invalidFS := fstest.MapFS{
		"module.json": {Data: []byte(`{
			"id": "acme.badcap",
			"version": "1.0.0",
			"extension_api": "^1.1.0",
			"kind": "trusted-go",
			"admin_capability": "superroot"
		}`)},
	}
	if err := NewBuilder().ModuleWithHandlers(invalidFS, Handlers{}); err == nil {
		t.Fatal("expected invalid admin_capability to be rejected")
	}
}
