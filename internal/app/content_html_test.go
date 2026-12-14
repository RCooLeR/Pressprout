package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/importer"
)

func TestContentConvertHTMLCommand(t *testing.T) {
	version := uuid.New()
	request, err := json.Marshal(importer.HTMLFragmentRequest{
		HTML:   `<h2>Notes</h2><p>See <a href="https://example.org">this</a>.</p><img src="a.png" alt="A"><table></table>`,
		Images: []importer.HTMLImage{{Src: "a.png", VersionID: version}},
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "request.json")
	if err := os.WriteFile(path, request, 0o600); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := contentCommand(&output).Run(t.Context(), []string{"content", "convert-html", "--input", path}); err != nil {
		t.Fatal(err)
	}
	var conversion importer.HTMLConversion
	if err := json.Unmarshal(output.Bytes(), &conversion); err != nil {
		t.Fatal(err)
	}
	blocks, _, err := content.ParseBlocks(conversion.Body)
	if err != nil || len(blocks) != 3 || blocks[2].ImageVersionID != version ||
		len(conversion.Dropped) != 1 || conversion.Dropped[0].Tag != "table" {
		t.Fatalf("conversion: %s", output.Bytes())
	}

	for name, body := range map[string]string{"unknown member": `{"html":"<p>x</p>","extra":1}`, "duplicate image": `{"html":"x","images":[{"src":"a","version_id":"` +
		version.String() + `"},{"src":"a","version_id":"` + version.String() + `"}]}`} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := contentCommand(&bytes.Buffer{}).Run(t.Context(), []string{"content", "convert-html", "--input", path}); err == nil {
			t.Errorf("%s: the command accepted an invalid request", name)
		}
	}
}
