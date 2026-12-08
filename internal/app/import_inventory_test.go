package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/importer"
)

func TestWordPressInventoryReportsDuplicateIDsBeforeFailing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "synthetic.xml")
	const document = `<rss xmlns:wp="https://wordpress.org/export/1.2/"><channel><wp:wxr_version>1.2</wp:wxr_version>
	<item><wp:post_id>9</wp:post_id><wp:post_type>post</wp:post_type><wp:status>draft</wp:status></item>
	<item><wp:post_id>9</wp:post_id><wp:post_type>post</wp:post_type><wp:status>publish</wp:status></item>
	<item><wp:post_id>10</wp:post_id><wp:post_type>page</wp:post_type><wp:status>publish</wp:status></item>
	</channel></rss>`
	if err := os.WriteFile(path, []byte(document), 0600); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	args := []string{"pressprout", "import", "wordpress", "inventory", "--wxr", path}
	if err := Run(t.Context(), args, &output); !errors.Is(err, importer.ErrDuplicatePostIDs) {
		t.Fatalf("expected duplicate ID error, got %v", err)
	}
	var inventory importer.Inventory
	if err := json.Unmarshal(output.Bytes(), &inventory); err != nil || inventory.Items != 3 ||
		inventory.Unsupported["duplicate_post_ids"] != 1 || len(inventory.DuplicatePostIDExamples) != 1 ||
		inventory.DuplicatePostIDExamples[0] != (importer.DuplicatePostID{PostID: 9, FirstRecord: 1, RepeatedRecord: 2}) {
		t.Fatalf("expected a full duplicate inventory receipt, got %s (%v)", &output, err)
	}
	if err := os.WriteFile(path, []byte(document+"<trailing"), 0600); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	if err := Run(t.Context(), args, &output); err == nil || errors.Is(err, importer.ErrDuplicatePostIDs) || output.Len() != 0 {
		t.Fatalf("malformed export must fail without a receipt: %v, %q", err, &output)
	}
}
