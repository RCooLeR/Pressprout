package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestACFSchemaScreenArtifacts(t *testing.T) {
	const source = `[
		{"key":"group_first","location":[[{"param":"post_type","operator":"==","value":"page"},{"param":"post_template","operator":"==","value":"default"}]],
		 "fields":[{"key":"field_intro","name":"intro","label":"Introduction","type":"text"}]},
		{"key":"group_second","location":[[{"param":"post_type","operator":"==","value":"page"},{"param":"post_template","operator":"==","value":"templates/landing.php"}]],
		 "fields":[{"key":"field_banner","name":"banner","label":"Banner","type":"text"}]}
	]`
	path := filepath.Join(t.TempDir(), "groups.json")
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	site, typ := uuid.NewString(), uuid.NewString()
	emit := func(mode string, flags ...string) ([]byte, error) {
		t.Helper()
		args := []string{"pressprout", "import", "wordpress", "acf-schema", "--acf", path, "--site-id", site, "--type-id", typ,
			"--post-type", "page", "--emit", mode}
		var output bytes.Buffer
		err := Run(t.Context(), append(args, flags...), &output)
		return output.Bytes(), err
	}
	mapping := func(flags ...string) importer.TypeMapping {
		t.Helper()
		raw, err := emit("mapping", flags...)
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := importer.ReadMapping(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		return parsed.Types["page"]
	}
	full := mapping()
	if full.ACFScreen != nil || len(full.Fields) != 2 {
		t.Fatalf("legacy mapping changed: %+v", full)
	}
	for _, tc := range []struct {
		key, template string
		flags         []string
	}{
		{"field_intro", "default", []string{"--match-location", "--post-template", "default"}},
		{"field_banner", "templates/landing.php", []string{"--post-template", "templates/landing.php"}},
	} {
		selected := mapping(tc.flags...)
		if selected.ACFScreen == nil || selected.ACFScreen.PostType != "page" || selected.ACFScreen.PostTemplate != tc.template ||
			len(selected.Fields) != 1 || selected.Fields[tc.key].FieldID != full.Fields[tc.key].FieldID {
			t.Fatalf("unexpected scoped mapping: %+v", selected)
		}
		var def storage.TypeDefinition
		raw, err := emit("definition", tc.flags...)
		if err != nil || json.Unmarshal(raw, &def) != nil || len(def.Fields) != 1 || def.Fields[0].ID != selected.Fields[tc.key].FieldID {
			t.Fatalf("definition and WXR mapping disagree: %s, %v", raw, err)
		}
	}
	// A shell redirect may open the destination before the CLI starts.
	// Emit no partial JSON on ambiguous screens or when no group applies.
	for _, flags := range [][]string{{"--match-location"}, {"--post-template", "templates/other.php"}} {
		for _, mode := range []string{"definition", "mapping"} {
			if raw, err := emit(mode, flags...); err == nil || len(raw) != 0 {
				t.Fatalf("expected no %s for %v, got %q, %v", mode, flags, raw, err)
			}
		}
	}
}
