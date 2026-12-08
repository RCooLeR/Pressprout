package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/importer"
)

func TestWordPressFeedsCLIPreview(t *testing.T) {
	const (
		rssHead  = `<rss version="2.0"><channel>`
		rssEnd   = `</channel></rss>`
		wxrHead  = `<rss version="2.0" xmlns:wp="http://wordpress.org/export/1.2/"><channel><wp:wxr_version>1.2</wp:wxr_version>`
		atomHead = `<feed xmlns="http://www.w3.org/2005/Atom"><id>urn:source:feed</id>`
		atomEnd  = `</feed>`
	)
	dir := t.TempDir()
	write := func(name, contents string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	for _, test := range []struct {
		name, wxr, rss, atom string
		want                 importer.WordPressFeedReceipt
	}{
		{
			name: "protected only",
			wxr:  wxrHead + `<item><link>https://source.test/locked</link><wp:post_id>42</wp:post_id><wp:post_type>post</wp:post_type><wp:status>publish</wp:status><wp:post_password>private fixture</wp:post_password></item>` + rssEnd,
			rss:  rssHead + `<item><link>https://source.test/locked</link><guid isPermaLink="false">opaque</guid></item>` + rssEnd,
			atom: atomHead + `<entry><id>urn:source:entry</id><link href="https://source.test/locked"/></entry>` + atomEnd,
			want: importer.WordPressFeedReceipt{RSSEntries: 1, AtomEntries: 1, SkippedProtected: 1},
		},
		{name: "empty", wxr: wxrHead + rssEnd, rss: rssHead + rssEnd, atom: atomHead + atomEnd},
	} {
		t.Run(test.name, func(t *testing.T) {
			args := []string{"pressprout", "import", "wordpress", "feeds", "--wxr", write("wxr", test.wxr), "--rss", write("rss", test.rss), "--atom", write("atom", test.atom)}
			var output bytes.Buffer
			if err := Run(t.Context(), args, &output); err != nil {
				t.Fatal(err)
			}
			var receipt struct {
				importer.WordPressFeedReceipt
				Applied bool `json:"applied"`
			}
			if err := json.Unmarshal(output.Bytes(), &receipt); err != nil {
				t.Fatal(err)
			}
			if receipt.Applied || receipt.WordPressFeedReceipt != test.want || strings.Contains(output.String(), "fixture") {
				t.Fatalf("unexpected receipt %s", output.String())
			}
		})
	}
}
