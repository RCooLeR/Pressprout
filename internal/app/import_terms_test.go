package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Exercise the exact files an operator moves from term-map to apply. A child
// category requires explicit approval before even an unrelated tag is created.
func TestWordPressTaxonomyCLIContract(t *testing.T) {
	ctx, store, _ := restoreDB(t, true)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	work := t.TempDir()
	write := func(name string, data []byte) string {
		t.Helper()
		p := filepath.Join(work, name)
		check(os.WriteFile(p, data, 0600))
		return p
	}
	site, kind, actor, host := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	host = plainSite(t, store, site)
	check(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "trial", Key: "article", Label: "Article"}))
	const source = "taxonomy-cli"
	base, err := json.Marshal(importer.Mapping{SourceKey: source, Types: map[string]importer.TypeMapping{"post": {TypeID: kind, Locale: "en"}},
		Items: map[string]importer.ItemMapping{"17": {PublishPath: "/en/field-guide"}}})
	check(err)
	const tag = `<category domain="post_tag" nicename="blue">Blue</category>`
	const wxr = `<rss version="2.0" xmlns:wp="http://wordpress.org/export/1.2/"><channel><wp:wxr_version>1.2</wp:wxr_version>
		<wp:category><wp:term_id>71</wp:term_id><wp:category_nicename>animals</wp:category_nicename><wp:cat_name>Animals</wp:cat_name></wp:category>
		<wp:category><wp:term_id>72</wp:term_id><wp:category_nicename>birds</wp:category_nicename><wp:category_parent>animals</wp:category_parent><wp:cat_name>Birds</wp:cat_name></wp:category>
		<wp:tag><wp:term_id>73</wp:term_id><wp:tag_slug>blue</wp:tag_slug><wp:tag_name>Blue</wp:tag_name></wp:tag>
		<item><title>Field guide</title><wp:post_id>17</wp:post_id><wp:post_type>post</wp:post_type><wp:status>publish</wp:status><wp:post_name>field-guide</wp:post_name>
		<category domain="category" nicename="birds">Birds</category>` + tag + `</item></channel></rss>`
	sourcePath := write("source.xml", []byte(wxr))
	basePath := write("base.json", base)
	prefix := []string{"pressprout", "--engine", os.Getenv("PRESSPROUT_TEST_ENGINE"), "--dsn-file", write("dsn", []byte(os.Getenv("PRESSPROUT_TEST_DSN"))), "import", "wordpress"}
	run := func(args ...string) ([]byte, error) {
		t.Helper()
		var out bytes.Buffer
		err := Run(ctx, slices.Concat(prefix, args), &out)
		return out.Bytes(), err
	}
	bind := []string{"term-map", "--wxr", sourcePath, "--mapping", basePath, "--site-id", site.String(), "--locale", "en"}
	report := func(args []string, wantErr error) importer.TermBindingReport {
		t.Helper()
		data, err := run(args...)
		if !errors.Is(err, wantErr) {
			t.Fatalf("term-map returned %v, want %v", err, wantErr)
		}
		var r importer.TermBindingReport
		check(json.Unmarshal(data, &r))
		return r
	}
	if r := report(append(bind, "--create-missing"), importer.ErrUnreconciled); r.Ready || r.Counts["review"] != 1 || r.Counts["missing"] != 1 {
		t.Fatalf("unapproved hierarchy: %+v", r)
	}
	withFlatten := slices.Concat(bind, []string{"--flatten-categories"})
	if r := report(withFlatten, nil); r.Ready || r.Counts["missing"] != 2 {
		t.Fatalf("review wrote terms or missed a direct assignment: %+v", r)
	}
	if out, err := run(append(withFlatten, "--emit", "mapping")...); err == nil || len(out) != 0 {
		t.Fatalf("term-map emitted an incomplete mapping: %s, %v", out, err)
	}
	full, err := run(append(withFlatten, "--create-missing", "--emit", "mapping")...)
	check(err)
	bound, err := importer.ReadMapping(bytes.NewReader(full))
	check(err)
	birds := bound.Taxonomies["category"].Locales["en"]["birds"]
	blue := bound.Taxonomies["post_tag"].Locales["en"]["blue"]
	if birds == uuid.Nil || blue == uuid.Nil || birds == blue || bound.Items["17"].PublishPath != "/en/field-guide" {
		t.Fatal("term-map lost localized identities or the approved route")
	}
	if again, err := run(append(withFlatten, "--emit", "mapping")...); err != nil || !bytes.Equal(full, again) {
		t.Fatalf("repeat term-map returned a different mapping: %v", err)
	}
	apply := func(mappingPath, want string, terms int) {
		t.Helper()
		data, err := run("apply", "--wxr", sourcePath, "--mapping", mappingPath, "--site-id", site.String(), "--actor-id", actor.String(), "--host-id", host.String(), "--publish")
		check(err)
		var r importer.Report
		check(json.Unmarshal(data, &r))
		if !r.Complete || r.Outcomes[want] != 1 || r.MappedTermAssignments != terms {
			t.Fatalf("unexpected apply report: %s", data)
		}
	}
	fullPath := write("terms.json", full)
	article := storage.WordPressContentID(site, source, 17)
	archive := func(termKind, slug string, count int) {
		t.Helper()
		_, entries, err := store.PublicTaxonomy(ctx, storage.ArchiveQuery{SiteID: site, HostID: host, Locale: "en", Limit: 10}, termKind, slug)
		check(err)
		if len(entries) != count || (count == 1 && (entries[0].ContentID != article || entries[0].Path != "/en/field-guide")) {
			t.Fatalf("%s/%s published articles: %+v", termKind, slug, entries)
		}
	}
	// Existing source checkpoints can adopt terms, then replay in either mode.
	apply(basePath, "created", 0)
	apply(fullPath, "updated", 2)
	apply(fullPath, "unchanged", 2)
	apply(basePath, "unchanged", 0)
	archive("category", "birds", 1)
	archive("tag", "blue", 1)
	write("source.xml", []byte(strings.Replace(wxr, tag, "", 1)))
	apply(fullPath, "updated", 1)
	archive("category", "birds", 1)
	archive("tag", "blue", 0)
	previous, err := store.GetRevision(ctx, article, kind, 2)
	check(err)
	if len(previous.TermIDs) != 2 || !slices.Contains(previous.TermIDs, birds) || !slices.Contains(previous.TermIDs, blue) {
		t.Fatal("updating published terms changed a prior revision")
	}
	_, err = store.RegisterTaxonomyTerm(ctx, storage.TaxonomyTermInput{
		SiteID: site, TermID: birds, Locale: "en", Kind: "category", Label: "Birds", Slug: "renamed-birds",
	})
	check(err)
	write("source.xml", []byte(strings.Replace(wxr, tag, `<category domain="post_tag" nicename="new-tag">New tag</category>`, 1)))
	for _, args := range [][]string{withFlatten, slices.Concat(withFlatten, []string{"--create-missing"})} {
		r := report(args, importer.ErrUnreconciled)
		if r.Ready || r.Counts["review"] != 1 || r.Counts["missing"] != 1 ||
			!slices.ContainsFunc(r.Details, func(item importer.TermBindingDetail) bool {
				return item.Slug == "birds" && item.Outcome == "review" && strings.Contains(item.Reason, "reserved as a historical alias")
			}) {
			t.Fatalf("term-map did not report the reserved historical slug: %+v", r)
		}
	}
	tags, err := store.ListTaxonomyTerms(ctx, site, "en", "tag", uuid.Nil, 10)
	check(err)
	if len(tags) != 1 || tags[0].ID != blue {
		t.Fatal("term-map registered an unrelated term despite the alias conflict")
	}
	write("source.xml", []byte(wxr))
	withExplicit := slices.Clone(withFlatten)
	withExplicit[slices.Index(withExplicit, "--mapping")+1] = fullPath
	if again, err := run(append(withExplicit, "--emit", "mapping")...); err != nil || !bytes.Equal(full, again) {
		t.Fatalf("an explicit term mapping changed after a rename: %v", err)
	}
}
