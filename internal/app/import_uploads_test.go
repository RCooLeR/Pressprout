package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestOpenWordPressUpload(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.WriteFile("empty", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := root.Mkdir("folder", 0700); err != nil {
		t.Fatal(err)
	}
	const valid = "folder/фото 1.png"
	if err := root.WriteFile(valid, []byte("sample"), 0600); err != nil {
		t.Fatal(err)
	}
	file, err := openWordPressUpload(root, valid)
	if err != nil {
		t.Fatal(err)
	}
	data, readErr := io.ReadAll(file)
	if err := file.Close(); err != nil || readErr != nil || string(data) != "sample" {
		t.Fatalf("rooted upload read yielded %q, read %v, close %v", data, readErr, err)
	}
	for _, name := range []string{".", "../outside", "/absolute", `C:\source`, "folder", "empty"} {
		if _, err := openWordPressUpload(root, name); !errors.Is(err, importer.ErrOfflineAttachmentRejected) {
			t.Errorf("%q yielded %v", name, err)
		}
	}
	if _, err := openWordPressUpload(root, "missing"); !errors.Is(err, importer.ErrOfflineAttachmentMissing) {
		t.Errorf("missing file yielded %v", err)
	}
	t.Run("escaping symlink", func(t *testing.T) {
		outside := filepath.Join(t.TempDir(), "outside")
		if err := os.WriteFile(outside, []byte("outside"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(dir, "outside-link")); err != nil {
			t.Skipf("cannot create a symlink on this host: %v", err)
		}
		if _, err := openWordPressUpload(root, "outside-link"); !errors.Is(err, importer.ErrOfflineAttachmentRejected) {
			t.Errorf("external symlink yielded %v", err)
		}
	})
}

// Exercise the operator command, the real private store and the first article
// revision together on each database. The article precedes its attachment.
func TestWordPressUploadsCLIContract(t *testing.T) {
	ctx, store, _ := restoreDB(t, true)
	const acf = `{"key":"group_sample","fields":[{"key":"field_cover","name":"cover","type":"image"}]}`
	const thumbnail = `<wp:postmeta><wp:meta_key>_thumbnail_id</wp:meta_key><wp:meta_value>42</wp:meta_value></wp:postmeta>`
	const wxr = `<rss version="2.0" xmlns:wp="http://wordpress.org/export/1.2/" xmlns:content="http://purl.org/rss/1.0/modules/content/"><channel><wp:wxr_version>1.2</wp:wxr_version>
		<item><title>Field guide</title><wp:post_id>1</wp:post_id><wp:post_type>post</wp:post_type><wp:status>draft</wp:status><wp:post_name>field-guide</wp:post_name>
		<content:encoded><![CDATA[<!-- wp:image {"id":42} --><figure><img src="https://unreachable.invalid/unused.png" alt="Field guide" /></figure><!-- /wp:image -->]]></content:encoded>
		<wp:postmeta><wp:meta_key>cover</wp:meta_key><wp:meta_value>42</wp:meta_value></wp:postmeta>` + thumbnail + `</item>
		<item><wp:post_id>42</wp:post_id><wp:post_type>attachment</wp:post_type><wp:status>inherit</wp:status>
		<wp:attachment_url>https://unreachable.invalid/unused.png</wp:attachment_url>
		<wp:postmeta><wp:meta_key>_wp_attached_file</wp:meta_key><wp:meta_value>2025/cover.png</wp:meta_value></wp:postmeta></item></channel></rss>`
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	work, uploads, private := t.TempDir(), t.TempDir(), t.TempDir()
	site, kind, actor := uuid.New(), uuid.New(), uuid.New()
	def := storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "offline", Key: "guide", Label: "Guide"}
	schema, err := importer.CompileACFWithOptions(strings.NewReader(acf), def, importer.ACFCompileOptions{MapAttachments: true})
	check(err)
	check(store.ProvisionType(ctx, schema.Definition))
	const source = "offline-media-test"
	mapping, err := json.Marshal(importer.Mapping{SourceKey: source, Types: map[string]importer.TypeMapping{
		"post": {TypeID: kind, Locale: "en", Fields: schema.Fields},
	}})
	check(err)
	write := func(name string, data []byte) string {
		t.Helper()
		p := filepath.Join(work, name)
		check(os.WriteFile(p, data, 0600))
		return p
	}
	args := []string{"pressprout", "--engine", os.Getenv("PRESSPROUT_TEST_ENGINE"), "--dsn-file", write("dsn", []byte(os.Getenv("PRESSPROUT_TEST_DSN"))),
		"import", "wordpress", "apply", "--wxr", write("source.xml", []byte(wxr)), "--acf", write("fields.json", []byte(acf)),
		"--mapping", write("mapping.json", mapping), "--site-id", site.String(), "--actor-id", actor.String(),
		"--uploads-dir", uploads, "--private-files-dir", private}
	inventory := func(want string, wantErr error) {
		t.Helper()
		var out bytes.Buffer
		err := Run(ctx, []string{"pressprout", "import", "wordpress", "inventory", "--uploads-dir", uploads,
			"--wxr", filepath.Join(work, "source.xml")}, &out)
		if !errors.Is(err, wantErr) {
			t.Fatalf("inventory: got %v, want %v", err, wantErr)
		}
		var inv importer.Inventory
		check(json.Unmarshal(out.Bytes(), &inv))
		if inv.Uploads == nil || inv.Uploads.Outcomes[want] != 1 || len(inv.Uploads.Details) != 1 || inv.Uploads.Details[0].VersionID != nil {
			t.Fatalf("unexpected read-only inventory: %s", out.String())
		}
	}
	apply := func(article, attachment string, wantErr error) importer.AttachmentResult {
		t.Helper()
		var out bytes.Buffer
		err := Run(ctx, args, &out)
		if !errors.Is(err, wantErr) {
			t.Fatalf("apply: got %v, want %v", err, wantErr)
		}
		var report importer.Report
		check(json.Unmarshal(out.Bytes(), &report))
		if !report.Complete || report.Outcomes[article] != 1 || report.Attachments == nil || report.Attachments.Outcomes[attachment] != 1 || len(report.Attachments.Details) != 1 {
			t.Fatalf("unexpected reconciliation: %s", out.String())
		}
		return report.Attachments.Details[0]
	}
	inventory("missing", importer.ErrUnreconciled)
	apply("conflict", "missing", importer.ErrUnreconciled)
	file := filepath.Join(uploads, "2025", "cover.png")
	check(os.Mkdir(filepath.Dir(file), 0700))
	var original bytes.Buffer
	check(png.Encode(&original, image.NewRGBA(image.Rect(0, 0, 2, 3))))
	check(os.WriteFile(file, original.Bytes(), 0600))
	inventory("available", nil)
	version := apply("created", "imported", nil).VersionID
	if version == nil || *version == uuid.Nil {
		t.Fatal("missing imported version")
	}
	contentID := storage.WordPressContentID(site, source, 1)
	get := func(revision int64) storage.Snapshot {
		t.Helper()
		snap, err := store.GetRevision(ctx, contentID, kind, revision)
		check(err)
		return snap
	}
	if get(1).FeaturedImageVersionID != nil {
		t.Fatal("legacy import selected native WordPress featured image")
	}
	args = append(args, "--featured-images", "--inline-images")
	apply("updated", "unchanged", nil)
	retry := apply("unchanged", "unchanged", nil).VersionID
	if retry == nil || *retry != *version {
		t.Fatal("retry returned a different media selection")
	}
	check(os.WriteFile(file, []byte("replacement"), 0600))
	apply("conflict", "conflict", importer.ErrUnreconciled)
	snap := get(2)
	if len(snap.Values) != 1 || snap.Values[0].Reference == nil || *snap.Values[0].Reference != *version ||
		snap.FeaturedImageVersionID == nil || *snap.FeaturedImageVersionID != *version {
		t.Fatal("the imported draft lost its immutable media selections")
	}
	blocks, native, err := content.ParseBlocks(snap.Body)
	check(err)
	if !native || len(blocks) != 1 || blocks[0].Type != "image" || blocks[0].ImageVersionID != *version || blocks[0].Alt != "Field guide" {
		t.Fatalf("the imported draft did not pin its inline image version: %+v", blocks)
	}
	versions, err := store.MediaVersions(ctx, site, uuid.Nil, uuid.Nil, 10)
	check(err)
	if len(versions) != 1 || versions[0].ID != *version || versions[0].Editorial || versions[0].ContentType != "image/png" || versions[0].Name != "cover.png" {
		t.Fatal("import did not retain one private PNG version")
	}
	check(downloads.VerifyBlob(ctx, private, versions[0].PrivateFileVersion))
	entries, err := os.ReadDir(private)
	check(err)
	if len(entries) != 1 {
		t.Fatalf("ordinary retries left %d private store entries, want one", len(entries))
	}
	check(os.WriteFile(file, original.Bytes(), 0600))
	write("source.xml", []byte(strings.Replace(wxr, thumbnail, "", 1)))
	apply("updated", "unchanged", nil)
	apply("unchanged", "unchanged", nil)
	if cleared := get(3); cleared.FeaturedImageVersionID != nil || len(cleared.Values) != 1 ||
		cleared.Values[0].Reference == nil || *cleared.Values[0].Reference != *version {
		t.Fatal("removing WordPress featured image metadata did not clear only the native selection")
	}
	write("source.xml", []byte(wxr))
	apply("updated", "unchanged", nil)
	snap = get(4)
	noImage := uuid.Nil
	edited, err := store.SaveDraft(ctx, storage.SaveDraftInput{ContentID: contentID, TypeID: kind, EditorID: actor,
		ExpectedVersion: 4, Title: snap.Title, Slug: snap.Slug, Body: snap.Body, Values: snap.Values, FeaturedImageVersionID: &noImage})
	check(err)
	apply("conflict", "unchanged", importer.ErrUnreconciled)
	if edited.FeaturedImageVersionID != nil || get(edited.Revision).FeaturedImageVersionID != nil {
		t.Fatal("retry overwrote the editor's local featured image change")
	}
}
