package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestACFLocationsCommand(t *testing.T) {
	// A type can have the default template selected, have no registered
	// templates, or have an unknown template. These inputs are distinct in ACF.
	path := filepath.Join(t.TempDir(), "groups.json")
	source := `{"key":"group_internal","fields":[],"location":[[
		{"param":"post_type","operator":"==","value":"resource"},
		{"param":"post_template","operator":"!=","value":"private-template.php"}
	]]}`
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	base := []string{"pressprout", "import", "wordpress", "acf-locations", "--acf", path}
	for _, tc := range []struct {
		name, postType, status string
		flags                  []string
	}{
		{"unknown template", "resource", "needs_review", nil},
		{"known default", "resource", "matched", []string{"--post-template", "default"}},
		{"no registered templates", "resource", "excluded", []string{"--no-post-templates"}},
		{"excluded template", "resource", "excluded", []string{"--post-template", "private-template.php"}},
		{"page always has a registry entry", "page", "", []string{"--no-post-templates"}},
		{"conflicting input", "resource", "", []string{"--post-template", "default", "--no-post-templates"}},
		{"empty template", "resource", "", []string{"--post-template="}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			args := append(base, "--post-type", tc.postType)
			err := Run(t.Context(), append(args, tc.flags...), &out)
			if tc.status == "" {
				if err == nil || out.Len() != 0 {
					t.Fatalf("expected invalid input to produce no report, got %v %q", err, &out)
				}
				return
			}
			var report struct {
				Groups []struct{ Path, Status string }
			}
			if err != nil || json.Unmarshal(out.Bytes(), &report) != nil || len(report.Groups) != 1 {
				t.Fatalf("invalid location report %q (%v)", &out, err)
			}
			if group := report.Groups[0]; group.Path != "groups[0]" || group.Status != tc.status {
				t.Fatalf("unexpected group %+v", group)
			}
			if strings.Contains(out.String(), "private-template.php") || strings.Contains(out.String(), "group_internal") {
				t.Fatal("report exposed source identifiers")
			}
		})
	}
}

func TestACFSchemaIssueExport(t *testing.T) {
	site, typ := uuid.NewString(), uuid.NewString()
	for _, tc := range []struct {
		name, kind string
		count      int
	}{
		{"complete", "text", 0},
		{"unmapped", "private_widget", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "schema.json")
			source := `{"key":"group_site","fields":[{"key":"field_internal","type":"` + tc.kind + `","name":"private_label"}]}`
			if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
				t.Fatal(err)
			}
			var output bytes.Buffer
			args := []string{"pressprout", "import", "wordpress", "acf-schema", "--acf", path, "--site-id", site, "--type-id", typ, "--emit", "issues"}
			if err := Run(t.Context(), args, &output); err != nil {
				t.Fatal(err)
			}
			// A clean schema still yields an iterable array. An issue can locate
			// the source field without copying its site-specific names into logs.
			var rows []map[string]string
			if err := json.Unmarshal(output.Bytes(), &rows); err != nil || rows == nil || len(rows) != tc.count {
				t.Fatalf("unexpected issue list %s (%v)", &output, err)
			}
			if tc.count == 1 {
				row := rows[0]
				if len(row) != 3 || row["path"] != "groups[0].fields[0]" || row["reason"] != "custom_or_unknown" || row["category"] != "unmapped_value" {
					t.Fatalf("unexpected issue %+v", row)
				}
			}
		})
	}
}
