package host_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/RCooLeR/Pressprout/pkg/extension"
	"github.com/RCooLeR/Pressprout/pkg/host"
)

const customModuleID = "example.custom"

func registerCustomModule(builder *extension.Builder) error {
	return builder.Module(fstest.MapFS{
		"module.json": &fstest.MapFile{Data: []byte(`{
			"id": "` + customModuleID + `",
			"version": "1.0.0",
			"extension_api": "^1.0.0",
			"kind": "trusted-go",
			"dependencies": {"library.resource-tools": "^1.0.0"}
		}`)},
	}, nil)
}

func TestRunWithCustomModules(t *testing.T) {
	list := func(register ...func(*extension.Builder) error) []string {
		t.Helper()
		var output bytes.Buffer
		if err := host.Run(t.Context(), []string{"pressprout", "module", "list"}, &output, register...); err != nil {
			t.Fatal(err)
		}
		var manifests []extension.Manifest
		if err := json.Unmarshal(output.Bytes(), &manifests); err != nil {
			t.Fatalf("decode module list: %v", err)
		}
		ids := make([]string, 0, len(manifests))
		for _, manifest := range manifests {
			ids = append(ids, manifest.ID)
		}
		return ids
	}

	builtins := []string{"core.content", "library.resource-tools"}
	want := append(slices.Clone(builtins), customModuleID)
	if got := list(registerCustomModule); !slices.Equal(got, want) {
		t.Fatalf("custom host listed %v, want %v", got, want)
	}

	var output bytes.Buffer
	if err := host.Run(t.Context(), []string{"pressprout", "module", "check"}, &output, registerCustomModule); err != nil {
		t.Fatal(err)
	}
	var check struct {
		Valid   bool `json:"valid"`
		Modules int  `json:"modules"`
	}
	if err := json.Unmarshal(output.Bytes(), &check); err != nil {
		t.Fatalf("decode module check: %v", err)
	}
	if !check.Valid || check.Modules != len(want) {
		t.Fatalf("custom host module check returned %s", &output)
	}

	if got := list(); !slices.Equal(got, builtins) {
		t.Fatalf("host without custom registration listed %v, want %v", got, builtins)
	}
}

func TestRunRejectsInvalidRegistration(t *testing.T) {
	registrationErr := errors.New("fixture registration failed")
	for _, test := range []struct {
		name     string
		register []func(*extension.Builder) error
		wantErr  error
		wantText string
	}{
		{name: "nil callback", register: []func(*extension.Builder) error{nil}},
		{
			name: "callback error",
			register: []func(*extension.Builder) error{
				func(*extension.Builder) error { return registrationErr },
			},
			wantErr: registrationErr,
		},
		{
			name:     "duplicate module",
			register: []func(*extension.Builder) error{registerCustomModule, registerCustomModule},
			wantText: "duplicate module",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := host.Run(t.Context(), []string{"pressprout", "module", "check"}, io.Discard, test.register...)
			if err == nil {
				t.Fatal("invalid registration succeeded")
			}
			if test.wantErr != nil && !errors.Is(err, test.wantErr) {
				t.Errorf("got error %v, want wrapped registration error %v", err, test.wantErr)
			}
			if test.wantText != "" && !strings.Contains(err.Error(), test.wantText) {
				t.Errorf("got error %v, want it to contain %q", err, test.wantText)
			}
		})
	}
}
