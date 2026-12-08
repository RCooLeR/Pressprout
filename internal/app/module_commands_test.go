package app

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/RCooLeR/Pressprout/pkg/extension"
)

func TestModuleCLIUsesCompiledRegistry(t *testing.T) {
	var output bytes.Buffer
	if err := Run(t.Context(), []string{"pressprout", "module", "list"}, &output); err != nil {
		t.Fatal(err)
	}
	var manifests []extension.Manifest
	if err := json.Unmarshal(output.Bytes(), &manifests); err != nil || len(manifests) != 2 ||
		manifests[0].ID != "core.content" || manifests[1].ID != "library.resource-tools" {
		t.Fatalf("module list returned %s: %v", &output, err)
	}
	output.Reset()
	if err := Run(t.Context(), []string{"pressprout", "module", "check"}, &output); err != nil {
		t.Fatal(err)
	}
	var check struct {
		Valid   bool `json:"valid"`
		Modules int  `json:"modules"`
	}
	if err := json.Unmarshal(output.Bytes(), &check); err != nil || !check.Valid || check.Modules != len(manifests) {
		t.Fatalf("module check returned %s: %v", &output, err)
	}
}
