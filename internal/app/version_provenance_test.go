package app

import (
	"encoding/json"
	"runtime/debug"
	"strings"
	"testing"
)

func TestVersionModuleProvenance(t *testing.T) {
	const sum = "h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	info := &debug.BuildInfo{
		Main: debug.Module{Path: "example.org/site", Version: "v1.0.0"},
		Deps: []*debug.Module{
			{Path: "github.com/RCooLeR/Pressprout", Version: "v0.0.0", Replace: &debug.Module{Path: `C:\private\core`}},
			{Path: "github.com/RCooLeR/kit", Version: "v1.2.0", Sum: sum,
				Replace: &debug.Module{Path: "example.org/fork/kit", Version: "v1.3.0", Sum: sum}},
		},
		Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: "site-revision"}, {Key: "vcs.modified", Value: "true"}},
	}
	report := versionFromBuildInfo(info)
	if report.Revision != "site-revision" || report.Modified == nil || !*report.Modified {
		t.Fatalf("main VCS identity lost: %#v", report)
	}
	if report.CoreModule == nil || report.CoreModule.Version != "v0.0.0" || report.CoreModule.Replacement == nil ||
		report.CoreModule.Replacement.Status != "local-unverifiable" || report.CoreModule.Replacement.Path != "" {
		t.Fatalf("local core: %#v", report.CoreModule)
	}
	if report.KitModule == nil || report.KitModule.ModuleSum != sum || report.KitModule.Replacement == nil ||
		report.KitModule.Replacement.Path != "example.org/fork/kit" || report.KitModule.Replacement.Version != "v1.3.0" ||
		report.KitModule.Replacement.ModuleSum != sum {
		t.Fatalf("versioned replacement: %#v", report.KitModule)
	}
	raw, err := json.Marshal(report)
	if err != nil || strings.Contains(string(raw), "private") {
		t.Fatalf("local path in receipt: %s (%v)", raw, err)
	}
}

func TestVersionModuleProvenanceUnavailable(t *testing.T) {
	tests := []struct {
		name     string
		info     *debug.BuildInfo
		wantCore bool
	}{
		{name: "no metadata"},
		{name: "core is main", info: &debug.BuildInfo{Main: debug.Module{Path: "github.com/RCooLeR/Pressprout", Version: "(devel)"}}, wantCore: true},
		{name: "core dependency", info: &debug.BuildInfo{Deps: []*debug.Module{{Path: "github.com/RCooLeR/Pressprout", Version: "v0.1.0"}}}, wantCore: true},
		{name: "missing dependency", info: &debug.BuildInfo{Main: debug.Module{Path: "example.org/site"}}},
		{name: "ambiguous", info: &debug.BuildInfo{Main: debug.Module{Path: "github.com/RCooLeR/Pressprout"}, Deps: []*debug.Module{{Path: "github.com/RCooLeR/Pressprout"}}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			report := versionFromBuildInfo(test.info)
			if (report.CoreModule != nil) != test.wantCore || report.KitModule != nil {
				t.Fatalf("unexpected modules: %#v %#v", report.CoreModule, report.KitModule)
			}
			raw, err := json.Marshal(report)
			if err != nil || strings.Contains(string(raw), `"kit_module"`) || (!test.wantCore && strings.Contains(string(raw), `"core_module"`)) {
				t.Fatalf("unexpected unavailable metadata: %s (%v)", raw, err)
			}
		})
	}
}

func TestVersionModuleProvenanceRejectsPaths(t *testing.T) {
	info := &debug.BuildInfo{Deps: []*debug.Module{{Path: "github.com/RCooLeR/Pressprout", Version: "/private/version", Sum: "/private/sum",
		Replace: &debug.Module{Path: "/private/replacement", Version: "v1.0.0", Sum: "/private/sum"}}}}
	raw, err := json.Marshal(versionFromBuildInfo(info))
	if err != nil || strings.Contains(string(raw), "private") || !strings.Contains(string(raw), `"status":"unverifiable"`) {
		t.Fatalf("untrusted metadata in receipt: %s (%v)", raw, err)
	}
}

func TestVersionModuleProvenanceRejectsWrongDigestWidth(t *testing.T) {
	// This is valid base64 of 33 bytes, but an h1 module sum must encode 32.
	info := &debug.BuildInfo{Deps: []*debug.Module{{Path: "github.com/RCooLeR/Pressprout", Version: "v0.1.0",
		Sum: "h1:" + strings.Repeat("A", 44)}}}
	if got := versionFromBuildInfo(info).CoreModule; got == nil || got.ModuleSum != "" {
		t.Fatalf("invalid module checksum was presented as provenance: %+v", got)
	}
}
