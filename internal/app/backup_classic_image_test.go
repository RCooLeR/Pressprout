package app

import (
	"bytes"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type classicImageBackupChecks struct {
	checkRestored func(*storage.Store, string)
	checkPublic   func(func(string) (http.Header, string))
}

const classicBackupImageDescription = "A magenta hillside beyond a stream crossing."
const classicBackupLinkHref = "/en/field-guide?chapter=2&mode=read"

func requireClassicSource(t *testing.T, body json.RawMessage, want string) {
	t.Helper()
	var document struct {
		Blocks []struct {
			Type  string
			Attrs struct {
				Source string `json:"source_html"`
			}
		}
	}
	if err := json.Unmarshal(body, &document); err != nil {
		t.Fatal(err)
	}
	for _, block := range document.Blocks {
		if block.Type == "wordpress.source" && block.Attrs.Source == want {
			return
		}
	}
	t.Fatal("the exact Classic source was not retained")
}

// Inspect the authored mark in the saved block document. The retained
// WordPress source can contain the same wording even when conversion failed.
func requireNativeMark(t *testing.T, body json.RawMessage, text, markType string, attrs map[string]string) {
	t.Helper()
	type node struct {
		Text    string
		Content []node
		Marks   []struct {
			Type  string
			Attrs map[string]string
		}
	}
	var document struct {
		Blocks []struct {
			Type  string
			Attrs struct{ Document node }
		}
	}
	if err := json.Unmarshal(body, &document); err != nil {
		t.Fatal(err)
	}
	var hasMark func(node) bool
	hasMark = func(n node) bool {
		for _, mark := range n.Marks {
			if n.Text == text && mark.Type == markType && maps.Equal(mark.Attrs, attrs) {
				return true
			}
		}
		for _, child := range n.Content {
			if hasMark(child) {
				return true
			}
		}
		return false
	}
	for _, block := range document.Blocks {
		if block.Type == "core.rich-text" && hasMark(block.Attrs.Document) {
			return
		}
	}
	t.Fatalf("native revision omitted the %s mark or its attributes on %q", markType, text)
}

func prepareClassicImageBackup(t *testing.T, store *storage.Store, site, host, actor, image uuid.UUID, privateDir string) classicImageBackupChecks {
	t.Helper()
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	original, err := store.SetImageDescription(ctx, site, image, 0, "A vermilion hillside.")
	check(err)
	description, err := store.SetImageDescription(ctx, site, image, original.Revision, classicBackupImageDescription)
	check(err)
	if original.Revision != 1 || description.Revision != 2 {
		t.Fatal("backup fixture did not create two image description revisions")
	}
	const path = "/en/restored-classic"
	const publicTitle, draftTitle = "Restored Classic edition", "Private Classic revision"
	kind := uuid.New()
	check(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "restore", Key: "classic", Label: "Classic"}))
	const markup = `<p>Published Classic text.</p><blockquote><p>Quoted <em>field note</em>. <a href="/en/field-guide?chapter=2&amp;mode=read" target="_BLANK" rel="NOFOLLOW attachment XFN.Friend nofollow ATTACHMENT">Read the field guide</a>.</p><p>Second quoted paragraph. CO<sub>2</sub> per m<sup>3</sup>. <a href="/en/legacy-guide">Read the legacy guide</a>.</p></blockquote><figure class="wp-block-image"><img src="https://example.invalid/field.png" alt="Restored Classic photo"><figcaption>Classic caption</figcaption></figure>`
	const wxr = `<rss version="2.0" xmlns:wp="http://wordpress.org/export/1.2/" xmlns:content="http://purl.org/rss/1.0/modules/content/"><channel><wp:wxr_version>1.2</wp:wxr_version><item><title>` + publicTitle + `</title><wp:post_id>77</wp:post_id><wp:post_name>restored-classic</wp:post_name><wp:post_type>post</wp:post_type><wp:status>publish</wp:status><content:encoded><![CDATA[` + markup + `]]></content:encoded></item></channel></rss>`
	report, err := importer.Apply(ctx, store, strings.NewReader(wxr), nil, importer.Mapping{
		SourceKey: "backup-classic-images",
		Types:     map[string]importer.TypeMapping{"post": {TypeID: kind, Locale: "en"}},
	}, importer.Options{SiteID: site, HostID: host, ActorID: actor})
	check(err)
	if len(report.Details) != 1 || report.Details[0].Result == nil {
		t.Fatal("Classic backup fixture did not import its WXR record")
	}
	imported := report.Details[0].Result
	source, err := store.GetRevision(ctx, imported.ContentID, kind, imported.Revision)
	check(err)
	requireClassicSource(t, source.Body, markup)
	review := importer.PreviewClassicBody(source.Body)
	if review.Held != "image_mapping_required" || len(review.Images) != 1 {
		t.Fatal("Classic backup fixture did not require its image mapping")
	}
	converted := importer.PreviewClassicBodyWithImages(source.Body, map[uuid.UUID]uuid.UUID{review.Images[0].ID: image})
	if converted.Held != "" || converted.Blocks != 3 {
		t.Fatal("Classic backup fixture did not convert")
	}
	published, err := store.SaveDraft(ctx, storage.SaveDraftInput{
		ContentID: source.ContentID, TypeID: kind, EditorID: actor, ExpectedVersion: imported.Version, Title: publicTitle,
		Slug: source.Slug, Body: converted.Body, CanSelectPrivateMedia: true,
	})
	check(err)
	_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{
		SiteID: site, ContentID: source.ContentID, ActorID: actor, ExpectedVersion: published.Version,
	}, Revision: published.Revision, HostID: host, Path: path, Visibility: "public"})
	check(err)
	status, err := store.ContentStatus(ctx, site, source.ContentID)
	check(err)
	newerBody := bytes.Replace(converted.Body, []byte(`"text":"Published Classic text."`), []byte(`"text":"Unpublished Classic edit."`), 1)
	if bytes.Equal(newerBody, converted.Body) {
		t.Fatal("Classic backup fixture did not modify the native paragraph")
	}
	newer, err := store.SaveDraft(ctx, storage.SaveDraftInput{
		ContentID: source.ContentID, TypeID: kind, EditorID: actor, ExpectedVersion: status.Version, Title: draftTitle,
		Slug: source.Slug, Body: newerBody, CanSelectPrivateMedia: true,
	})
	check(err)
	rendition, err := store.PublishedInlineRendition(ctx, site, host, source.ContentID, image)
	check(err)
	imageBytes, err := os.ReadFile(filepath.Join(privateDir, rendition.Checksum))
	check(err)
	checks := classicImageBackupChecks{
		checkRestored: func(restored *storage.Store, restoredPrivate string) {
			t.Helper()
			got, err := restored.GetImageDescription(ctx, site, image)
			check(err)
			if got != description {
				t.Fatal("restore changed the image description or its revision")
			}
			candidates, err := restored.SearchAssistantMediaCandidates(ctx, site, "", "magenta crossing", "inline", true, 1)
			check(err)
			if len(candidates) != 1 || candidates[0].VersionID != image {
				t.Fatal("restore lost the approved image's description index")
			}
			obsolete, err := restored.SearchAssistantMediaCandidates(ctx, site, "", "vermilion", "inline", true, 1)
			check(err)
			if len(obsolete) != 0 {
				t.Fatal("restore reintroduced obsolete image description terms")
			}
			state, err := restored.ContentStatus(ctx, site, source.ContentID)
			check(err)
			if state.DraftRevision != newer.Revision || state.PublishedRevision == nil || *state.PublishedRevision != published.Revision ||
				state.Version != newer.Version {
				t.Fatal("restore changed the Classic draft or publication pointer")
			}
			for _, expected := range []storage.Snapshot{source, published, newer} {
				got, err := restored.GetRevision(ctx, source.ContentID, kind, expected.Revision)
				check(err)
				if got.Title != expected.Title || !bytes.Equal(got.Body, expected.Body) {
					t.Fatal("restore changed a retained Classic revision")
				}
				requireClassicSource(t, got.Body, markup)
				if expected.Revision == published.Revision || expected.Revision == newer.Revision {
					requireNativeMark(t, got.Body, "Read the field guide", "link", map[string]string{"href": classicBackupLinkHref, "target": "_blank", "rel": "nofollow attachment xfn.friend"})
					requireNativeMark(t, got.Body, "Read the legacy guide", "link", map[string]string{"href": "/en/legacy-guide"})
					requireNativeMark(t, got.Body, "2", "subscript", nil)
					requireNativeMark(t, got.Body, "3", "superscript", nil)
				}
			}
			asset, err := restored.PublishedInlineRendition(ctx, site, host, source.ContentID, image)
			check(err)
			recoveredBytes, err := os.ReadFile(filepath.Join(restoredPrivate, asset.Checksum))
			check(err)
			if asset.Checksum != rendition.Checksum || asset.Width != rendition.Width || asset.Height != rendition.Height ||
				!bytes.Equal(recoveredBytes, imageBytes) {
				t.Fatal("restore changed the approved Classic inline rendition")
			}
		},
		checkPublic: func(fetch func(string) (http.Header, string)) {
			t.Helper()
			_, page := fetch(path)
			imagePath := content.InlineImagePath(source.ContentID, image, content.JPEGRendition)
			for _, marker := range []string{publicTitle, "Published Classic text.", "<blockquote ", "<em>field note</em>", "Second quoted paragraph.",
				"CO<sub>2</sub> per m<sup>3</sup>.",
				`<a href="/en/field-guide?chapter=2&amp;mode=read" target="_blank" rel="nofollow attachment xfn.friend noopener">Read the field guide</a>`,
				`<a href="/en/legacy-guide">Read the legacy guide</a>`,
				imagePath, `alt="Restored Classic photo"`, "Classic caption"} {
				if !strings.Contains(page, marker) {
					t.Fatalf("restored Classic publication omitted %q", marker)
				}
			}
			for _, marker := range []string{draftTitle, "Unpublished Classic edit.", "https://example.invalid/field.png", classicBackupImageDescription} {
				if strings.Contains(page, marker) {
					t.Fatal("restored Classic publication exposed private text or source markup")
				}
			}
			headers, body := fetch(imagePath)
			if headers.Get("Content-Type") != "image/jpeg" || !bytes.Equal([]byte(body), imageBytes) {
				t.Fatal("restored Classic publication served the wrong rendition bytes")
			}
		},
	}
	checks.checkRestored(store, privateDir)
	const origin = "https://classic-backup.example"
	public, err := siteHandler(ctx, site, host, store, siteConfig{public: origin, privateFiles: privateDir, themesDir: t.TempDir()})
	check(err)
	checks.checkPublic(func(path string) (http.Header, string) {
		recorder := httptest.NewRecorder()
		public.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, origin+path, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("source Classic publication at %s returned HTTP %d", path, recorder.Code)
		}
		return recorder.Header(), recorder.Body.String()
	})
	return checks
}
