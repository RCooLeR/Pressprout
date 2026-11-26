package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/google/uuid"

	"pressprout/internal/importer"
	"pressprout/internal/storage"
)

// The retained release never had this conversion command. Its ordinary WXR
// import must contain enough evidence to update the article without reimport.
func seedPreviousReleaseACFBody(t *testing.T, previous string, actor, host uuid.UUID, engine storage.Engine, credential, session string,
	run func(string, ...string) []byte, write func(string, any) string) func(string) {
	t.Helper()
	const source = "acf-body-rehearsal"
	const publicPath = "/en/editorial-body-rehearsal"
	const publishedTerm = "priorreleasebodyword"
	const privateTerm = "priorreleasesecretword"
	site := demoType.SiteID
	id := storage.WordPressContentID(site, source, 186)
	wxr := filepath.Join(t.TempDir(), "prior.xml")
	raw := `<rss version="2.0" xmlns:wp="http://wordpress.org/export/1.2/"><channel><wp:wxr_version>1.2</wp:wxr_version>
	<item><title>Public field rehearsal</title><wp:post_id>186</wp:post_id><wp:post_type>post</wp:post_type>
	<wp:post_name>editorial-body-rehearsal</wp:post_name><wp:status>publish</wp:status>
	<wp:postmeta><wp:meta_key>intro</wp:meta_key><wp:meta_value><![CDATA[<h4><strong>Prior release</strong></h4><p>` + publishedTerm + `</p>]]></wp:meta_value></wp:postmeta>
	<wp:postmeta><wp:meta_key>_intro</wp:meta_key><wp:meta_value>field_intro</wp:meta_value></wp:postmeta>
	<wp:postmeta><wp:meta_key>private</wp:meta_key><wp:meta_value>` + privateTerm + `</wp:meta_value></wp:postmeta></item></channel></rss>`
	if err := os.WriteFile(wxr, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	mapping := write("acf-body-map.json", importer.Mapping{SourceKey: source, Types: map[string]importer.TypeMapping{"post": {TypeID: demoType.TypeID, Locale: "en"}}, Items: map[string]importer.ItemMapping{"186": {PublishPath: publicPath}}})
	var imported importer.Report
	report := run(previous, "import", "wordpress", "apply", "--site-id", site.String(), "--actor-id", actor.String(), "--host-id", host.String(), "--publish", "--wxr", wxr, "--mapping", mapping)
	if err := json.Unmarshal(report, &imported); err != nil || imported.Published != 1 {
		t.Fatal("preceding release did not publish the WXR fixture")
	}
	var operator struct {
		ID string `json:"user_id"`
	}
	if err := json.Unmarshal(run(previous, "user", "lookup", "--site-id", site.String(), "--username", "upgrade-grant-operator"), &operator); err != nil {
		t.Fatal(err)
	}
	if !t.Run("prior_release_keeps_acf_metadata_out_of_article", func(t *testing.T) {
		req := releaseDesk(t, previous, engine, credential, host, session)
		_, page := req("GET", "public.example", publicPath, "", "", "", 200)
		if bytes.Contains(page, []byte(publishedTerm)) || bytes.Contains(page, []byte(privateTerm)) {
			t.Fatal("prior release published source metadata")
		}
	}) {
		t.FailNow()
	}
	return func(candidate string) {
		t.Run("candidate_promotes_selected_field_from_prior_import", func(t *testing.T) {
			req := releaseDesk(t, candidate, engine, credential, host, session)
			var status storage.ContentStatus
			if err := json.Unmarshal(run(candidate, "content", "status", "--site-id", site.String(), "--content-id", id.String()), &status); err != nil {
				t.Fatal(err)
			}
			fields := write("fields.json", importer.ACFBodyReviewInput{Fields: []importer.ACFBodySelection{{MetaKey: "intro", FieldKey: "field_intro"}}})
			result := run(candidate, "content", "acf-body", "--site-id", site.String(), "--content-id", id.String(), "--actor-id", operator.ID, "--fields-file", fields, "--expected-version", strconv.FormatInt(status.Version, 10), "--apply")
			var saved contentReceipt
			if err := json.Unmarshal(result, &saved); err != nil || saved.Revision != status.DraftRevision+1 || bytes.Contains(result, []byte(privateTerm)) {
				t.Fatal("candidate could not promote the existing source")
			}
			_, page := req("GET", "public.example", publicPath, "", "", "", 200)
			if bytes.Contains(page, []byte(publishedTerm)) {
				t.Fatal("draft review changed the older public edition")
			}
			run(candidate, "content", "publish", "--file", write("publish-acf-review.json", storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: id, ActorID: actor, ExpectedVersion: saved.Version}, HostID: host, Revision: saved.Revision, Path: publicPath, Visibility: "public"}))
			_, page = req("GET", "public.example", publicPath, "", "", "", 200)
			_, search := req("GET", "public.example", "/_pressprout/en/search?q="+publishedTerm, "", "", "", 200)
			if !bytes.Contains(page, []byte(publishedTerm)) || bytes.Contains(page, []byte(privateTerm)) || !bytes.Contains(search, []byte(publicPath)) {
				t.Fatal("published article or word index does not match the reviewed body")
			}
		})
	}
}
