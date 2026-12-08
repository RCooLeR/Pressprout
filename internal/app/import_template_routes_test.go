package app

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/importer"
)

func TestWordPressInventoryRepeatedMappingFiles(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	groups := write("groups.json", `{"key":"group_page","location":[[{"param":"post_type","operator":"==","value":"page"}]],"fields":[]}`)
	export := write("export.xml", `<rss xmlns:wp="http://wordpress.org/export/1.2/"><channel><wp:wxr_version>1.2</wp:wxr_version>
		<item><wp:post_id>1</wp:post_id><wp:post_type>page</wp:post_type></item>
		<item><wp:post_id>2</wp:post_id><wp:post_type>page</wp:post_type><wp:postmeta><wp:meta_key>_wp_page_template</wp:meta_key><wp:meta_value>landing.php</wp:meta_value></wp:postmeta></item>
		<item><wp:post_id>3</wp:post_id><wp:post_type>page</wp:post_type><wp:postmeta><wp:meta_key>_wp_page_template</wp:meta_key><wp:meta_value>excluded.php</wp:meta_value></wp:postmeta></item>
		</channel></rss>`)
	site := uuid.NewString()
	makeMapping := func(name, template string, id uuid.UUID) string {
		t.Helper()
		var out bytes.Buffer
		err := Run(t.Context(), []string{"pressprout", "import", "wordpress", "acf-schema", "--acf", groups,
			"--site-id", site, "--type-id", id.String(), "--post-type", "page", "--post-template", template, "--emit", "mapping"}, &out)
		if err != nil {
			t.Fatal(err)
		}
		return write(name, out.String())
	}
	standardID, landingID, unusedID := uuid.New(), uuid.New(), uuid.New()
	// A comma is a valid filename character on both Windows and Unix.
	standard := makeMapping("page,default.json", "default", standardID)
	landing := makeMapping("landing.json", "landing.php", landingID)
	unused := makeMapping("unused.json", "unused.php", unusedID)
	inventory := func(paths ...string) (string, error) {
		args := []string{"pressprout", "import", "wordpress", "inventory", "--wxr", export, "--acf", groups}
		for _, path := range paths {
			args = append(args, "--mapping", path)
		}
		var out bytes.Buffer
		err := Run(t.Context(), args, &out)
		return out.String(), err
	}
	forward, err := inventory(standard, landing, unused)
	if err != nil {
		t.Fatal(err)
	}
	var report importer.Inventory
	if err := json.Unmarshal([]byte(forward), &report); err != nil {
		t.Fatal(err)
	}
	s := report.ACFScreens["page"]
	if s == nil || s.Matched != 2 || s.Excluded != 1 || !maps.Equal(s.MatchedByType, map[uuid.UUID]int{standardID: 1, landingID: 1, unusedID: 0}) {
		t.Fatalf("wrong per-type coverage: %+v", s)
	}
	if reverse, err := inventory(unused, landing, standard); err != nil || forward != reverse {
		t.Fatalf("mapping order changed inventory: %v", err)
	}
	if raw, err := inventory(standard); err != nil || strings.Contains(raw, "matched_by_type") {
		t.Fatalf("single-file report changed: %s (%v)", raw, err)
	}
	if raw, err := inventory(standard, standard); err == nil || raw != "" {
		t.Fatalf("expected duplicate routes to fail before reporting, got %q (%v)", raw, err)
	}
	// A file exactly at the remaining limit is valid. Trailing whitespace on
	// a later file still consumes bytes from the shared input budget.
	b, err := os.ReadFile(standard)
	if err != nil {
		t.Fatal(err)
	}
	if _, consumed, err := readWordPressMapping(standard, int64(len(b))); err != nil || consumed != int64(len(b)) {
		t.Fatalf("exact byte budget: read %d, %v", consumed, err)
	}
	if _, _, err := readWordPressMapping(standard, int64(len(b))-1); err == nil || !strings.Contains(err.Error(), "size limit") {
		t.Fatalf("accepted a file beyond the remaining budget: %v", err)
	}
}
