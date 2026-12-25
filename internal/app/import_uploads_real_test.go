package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Only neutral filenames and synthetic WXR metadata enter the disposable
// import. The original bytes come from an opt-in local fixture, outside git.
func TestWordPressRealMediaRecoveryContract(t *testing.T) {
	root, dsn := os.Getenv("PRESSPROUT_TEST_REAL_WP_MEDIA"), os.Getenv("PRESSPROUT_TEST_DSN")
	engine := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE"))
	if root == "" || dsn == "" || engine == "" || os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" {
		t.Skip("requires disposable SQL and neutral local media fixtures")
	}
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	t.Cleanup(func() { _ = store.Close() })
	for _, source := range []string{"network", "standalone"} {
		t.Run(source, func(t *testing.T) {
			site, host, kind := uuid.New(), uuid.New(), uuid.New()
			identity := access.New(store)
			password := uuid.NewString()
			actor, err := identity.CreateUser(ctx, site, "media-operator", password, access.Admin, "", true)
			must(err)
			must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Key: "article", Namespace: "media", Label: "Article"}))
			private := t.TempDir()
			const wxr = `<rss version="2.0" xmlns:wp="http://wordpress.org/export/1.2/" xmlns:content="http://purl.org/rss/1.0/modules/content/"><channel><wp:wxr_version>1.2</wp:wxr_version>
<item><title>Offline image example</title><wp:post_id>1</wp:post_id><wp:post_type>post</wp:post_type><wp:status>draft</wp:status><wp:post_name>offline-image</wp:post_name>
<content:encoded><![CDATA[<!-- wp:image {"id":42} --><figure><img src="https://unreachable.invalid/placeholder" alt="Synthetic alt" /></figure><!-- /wp:image -->]]></content:encoded>
<wp:postmeta><wp:meta_key>_thumbnail_id</wp:meta_key><wp:meta_value>42</wp:meta_value></wp:postmeta></item>
<item><title>Referenced attachment</title><wp:post_id>42</wp:post_id><wp:post_type>attachment</wp:post_type><wp:status>inherit</wp:status>
<wp:postmeta><wp:meta_key>_wp_attached_file</wp:meta_key><wp:meta_value>image-1</wp:meta_value></wp:postmeta></item>
<item><title>Library attachment</title><wp:post_id>43</wp:post_id><wp:post_type>attachment</wp:post_type><wp:status>inherit</wp:status>
<wp:postmeta><wp:meta_key>_wp_attached_file</wp:meta_key><wp:meta_value>image-2</wp:meta_value></wp:postmeta></item></channel></rss>`
			work := t.TempDir()
			write := func(name string, data []byte) string {
				t.Helper()
				path := filepath.Join(work, name)
				must(os.WriteFile(path, data, 0600))
				return path
			}
			mapping, err := json.Marshal(importer.Mapping{SourceKey: "readable-media-" + source, Types: map[string]importer.TypeMapping{"post": {TypeID: kind, Locale: "en"}}})
			must(err)
			uploads := filepath.Join(root, source)
			args := []string{"pressprout", "--engine", string(engine), "--dsn-file", write("dsn", []byte(dsn)),
				"import", "wordpress", "apply", "--wxr", write("source.xml", []byte(wxr)), "--mapping", write("mapping.json", mapping),
				"--site-id", site.String(), "--actor-id", actor.String(), "--uploads-dir", uploads, "--private-files-dir", private,
				"--featured-images", "--inline-images"}
			apply := func() importer.Report {
				t.Helper()
				var output bytes.Buffer
				must(Run(ctx, args, &output))
				var report importer.Report
				must(json.Unmarshal(output.Bytes(), &report))
				return report
			}
			report := apply()
			if report.Outcomes["created"] != 1 || report.Attachments == nil || report.Attachments.Outcomes["imported"] != 2 {
				t.Fatal("real bytes did not reconcile as two private originals and one article")
			}
			retry := apply()
			if retry.Outcomes["unchanged"] != 1 || retry.Attachments == nil || retry.Attachments.Outcomes["unchanged"] != 2 {
				t.Fatal("replaying the same originals did not preserve all three identities")
			}
			versions, err := store.MediaVersions(ctx, site, uuid.Nil, uuid.Nil, 10)
			must(err)
			if len(versions) != 2 {
				t.Fatal("wrong private library length")
			}
			byName := make(map[string]storage.MediaVersion)
			for _, version := range versions {
				original, err := os.ReadFile(filepath.Join(uploads, version.Name))
				must(err)
				hash := sha256.Sum256(original)
				cfg, _, err := image.DecodeConfig(bytes.NewReader(original))
				must(err)
				if version.Checksum != hex.EncodeToString(hash[:]) || version.Size != int64(len(original)) ||
					version.ContentType != http.DetectContentType(original) || version.Editorial || version.FeaturedRendition || version.InlineRendition {
					t.Fatal("the immutable original or default-private state did not match the local file")
				}
				must(downloads.VerifyBlob(ctx, private, version.PrivateFileVersion))
				byName[version.Name] = version
				t.Logf("%s %s original MIME %s, %dx%d, %d bytes, SHA-256 %x", source, version.Name, version.ContentType, cfg.Width, cfg.Height, len(original), hash)
			}
			referenced, library := byName["image-1"], byName["image-2"]
			article := storage.WordPressContentID(site, "readable-media-"+source, 1)
			status, err := store.ContentStatus(ctx, site, article)
			must(err)
			draft, err := store.GetRevision(ctx, article, kind, status.DraftRevision)
			must(err)
			blocks, _, err := content.ParseBlocks(draft.Body)
			must(err)
			if draft.FeaturedImageVersionID == nil || *draft.FeaturedImageVersionID != referenced.ID ||
				len(blocks) != 1 || blocks[0].ImageVersionID != referenced.ID || blocks[0].Alt != "Synthetic alt" {
				t.Fatal("the article did not use the same immutable original in both occurrences")
			}

			const admin, public, preview = "https://admin.example", "https://public.example", "https://preview.example"
			handler, err := siteHandler(ctx, site, host, store, siteConfig{admin: admin, public: public, preview: preview, privateFiles: private, themesDir: t.TempDir()})
			must(err)
			session, err := identity.SignIn(ctx, site, "media-operator", password)
			must(err)
			call := func(method, origin, path string, data any, bearer string, expected int) []byte {
				t.Helper()
				raw, err := json.Marshal(data)
				must(err)
				request := httptest.NewRequest(method, origin+path, bytes.NewReader(raw))
				if origin == admin {
					request.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: session.Token})
					request.Header.Set("Origin", admin)
					request.Header.Set("Content-Type", "application/json")
					request.Header.Set("If-Match", strconv.Quote(strconv.FormatInt(status.Version, 10)))
				}
				if bearer != "" {
					request.Header.Set("Authorization", "Bearer "+bearer)
				}
				response := httptest.NewRecorder()
				handler.ServeHTTP(response, request)
				if response.Code != expected {
					t.Fatalf("%s %s got HTTP %d, want %d", method, origin, response.Code, expected)
				}
				if expected == 200 && (origin == preview || bearer != "") && !strings.Contains(response.Header().Get("Cache-Control"), "no-store") {
					t.Fatal("protected response did not set a cache policy")
				}
				if expected == 200 && strings.HasSuffix(path, ".jpg") && response.Header().Get("Content-Type") != "image/jpeg" {
					t.Fatal("rendition response did not declare its detected JPEG media type")
				}
				if expected == 200 && bearer != "" && (response.Header().Get("Content-Type") != library.ContentType ||
					!strings.HasPrefix(response.Header().Get("Content-Disposition"), "attachment;")) {
					t.Fatal("protected original response did not declare the original media type and attachment disposition")
				}
				return response.Body.Bytes()
			}
			const articlePath = "/en/offline-image"
			itemAPI := "/api/v1/content/" + article.String()
			mediaAPI := "/api/v1/media/versions/" + referenced.ID.String()
			call("GET", public, content.InlineImagePath(article, referenced.ID, content.JPEGRendition), nil, "", 404)
			var link struct{ URL string }
			must(json.Unmarshal(call("POST", admin, itemAPI+"/previews", map[string]int64{"revision": draft.Revision}, "", 201), &link))
			previewURL, err := url.Parse(link.URL)
			must(err)
			before := call("GET", preview, previewURL.Path, nil, "", 200)
			if bytes.Contains(before, []byte(referenced.ID.String()+".jpg")) {
				t.Fatal("unapproved image was exposed in preview")
			}
			call("PUT", admin, mediaAPI+"/inline-rendition", map[string]bool{"enabled": true}, "", 200)
			inlineOnly := call("GET", preview, previewURL.Path, nil, "", 200)
			if bytes.Contains(inlineOnly, []byte("/featured/"+referenced.ID.String()+".jpg")) ||
				!bytes.Contains(inlineOnly, []byte("/inline/"+referenced.ID.String()+".jpg")) {
				t.Fatal("inline approval enabled a different occurrence's featured rendition")
			}
			call("PUT", admin, mediaAPI+"/featured-rendition", map[string]bool{"enabled": true}, "", 200)
			html := call("GET", preview, previewURL.Path, nil, "", 200)
			assets := make(map[string][]byte)
			for _, mode := range []string{"featured", "inline"} {
				pattern := regexp.MustCompile(`src="([^"]*/` + mode + `/` + referenced.ID.String() + `\.jpg)"`)
				match := pattern.FindSubmatch(html)
				if len(match) != 2 {
					t.Fatalf("approved %s image missing from populated preview", mode)
				}
				assets[mode] = call("GET", preview, string(match[1]), nil, "", 200)
			}
			call("POST", admin, itemAPI+"/publication", map[string]any{"revision": draft.Revision, "path": articlePath, "visibility": "public"}, "", 200)
			call("GET", public, articlePath, nil, "", 200)
			for mode, path := range map[string]string{"featured": content.FeaturedImagePath(article, referenced.ID, content.JPEGRendition), "inline": content.InlineImagePath(article, referenced.ID, content.JPEGRendition)} {
				raw := call("GET", public, path, nil, "", 200)
				cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
				must(err)
				if format != "jpeg" || cfg.Width < 1 || cfg.Height < 1 || !bytes.Equal(raw, assets[mode]) {
					t.Fatalf("incorrect %s public rendition", mode)
				}
				t.Logf("%s %s preview/public JPEG, %dx%d, %d bytes, SHA-256 %x", source, mode, cfg.Width, cfg.Height, len(raw), sha256.Sum256(raw))
			}
			for _, check := range []struct {
				version uuid.UUID
				count   int
			}{{referenced.ID, 2}, {library.ID, 0}} {
				uses, err := store.ReferenceUsage(ctx, storage.ReferenceUsageQuery{Scope: storage.EditorialScope{SiteID: site, Reach: storage.EverythingReach()}, Kind: "media", Stage: "public", TargetID: check.version, Limit: 10})
				must(err)
				if len(uses) != check.count || (check.count == 2 && uses[0].Location == uses[1].Location) {
					t.Fatal("library and distinct occurrence references were conflated")
				}
			}
			var pack struct {
				ID uuid.UUID `json:"package_id"`
			}
			must(json.Unmarshal(call("POST", admin, "/api/v1/media/packages", map[string]any{"version_id": library.ID, "label": "Original", "quota": 1}, "", 201), &pack))
			bearer, requestDigest, tokenDigest, err := downloads.GrantCredentials(bytes.Repeat([]byte{17}, 32), site, pack.ID, "one-off recovery")
			must(err)
			grant, err := store.IssueDownloadGrant(ctx, site, pack.ID, library.ID, requestDigest, tokenDigest, time.Minute)
			must(err)
			protectedPath := downloads.PathPrefix + grant.ID.String()
			call("GET", public, protectedPath, nil, "", 404)
			original := call("GET", public, protectedPath, nil, bearer, 200)
			if fmt.Sprintf("%x", sha256.Sum256(original)) != library.Checksum {
				t.Fatal("protected download did not return the exact original")
			}
			t.Logf("%s two private library versions, two public occurrences, one protected original with exact matching SHA-256", source)
		})
	}
}
