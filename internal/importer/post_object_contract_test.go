package importer

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

type postObjectFixtureItem struct {
	id     int64
	status string
	target string
}

func postObjectFixtureWXR(items ...postObjectFixtureItem) string {
	var out strings.Builder
	out.WriteString(`<rss version="2.0" xmlns:wp="http://wordpress.org/export/1.2/"><channel>
		<language>en-US</language><wp:wxr_version>1.2</wp:wxr_version>`)
	for _, item := range items {
		fmt.Fprintf(&out, `<item><title>Object fixture %d</title><wp:post_id>%d</wp:post_id>
			<wp:post_name>object-%d</wp:post_name><wp:post_type>post</wp:post_type><wp:status>%s</wp:status>`,
			item.id, item.id, item.id, item.status)
		if item.target != "" {
			fmt.Fprintf(&out, `<wp:postmeta><wp:meta_key>related</wp:meta_key><wp:meta_value>%s</wp:meta_value></wp:postmeta>
				<wp:postmeta><wp:meta_key>_related</wp:meta_key><wp:meta_value>field_related</wp:meta_value></wp:postmeta>`, item.target)
		}
		out.WriteString("</item>")
	}
	out.WriteString("</channel></rss>")
	return out.String()
}

func TestACFPostTaxonomyDatabaseContract(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || engine == "" || dsn == "" {
		t.Skip("ACF taxonomy reference import requires a configured disposable database")
	}
	ctx := t.Context()
	db, err := storage.Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, tc := range []struct {
		name, field, selection string
		targets                []int64
	}{
		{"single", `"type":"post_object"`, "2", []int64{2}},
		{"multiple", `"type":"post_object","multiple":1`, "a:1:{i:0;i:2;}", []int64{2}},
		{"relationship", `"type":"relationship"`, "a:2:{i:0;i:3;i:1;i:2;}", []int64{3, 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := Options{SiteID: uuid.New(), ActorID: uuid.New(), HostID: uuid.New()}
			hostGarden(t, db, opts)
			acf := `{"key":"group_related","fields":[{"key":"field_related","name":"related",` + tc.field +
				`,"taxonomy":["category:gardens","topic:roses"]}]}`
			dest := storage.TypeDefinition{SiteID: opts.SiteID, TypeID: uuid.New(), Namespace: "taxonomy-reference", Key: "post", Label: "Post"}
			compiled, err := CompileACFWithOptions(strings.NewReader(acf), dest, ACFCompileOptions{MapPostObjects: true})
			if err != nil {
				t.Fatal(err)
			}
			if err := db.ProvisionType(ctx, compiled.Definition); err != nil {
				t.Fatal(err)
			}
			mapping := Mapping{SourceKey: "taxonomy-reference", Types: map[string]TypeMapping{"post": {
				TypeID: dest.TypeID, Locale: "en", Fields: compiled.Fields,
			}}}
			wxr := postObjectFixtureWXR(postObjectFixtureItem{1, "draft", tc.selection}, postObjectFixtureItem{2, "draft", ""},
				postObjectFixtureItem{3, "draft", ""})
			wxr = strings.Replace(wxr, "</item><item><title>Object fixture 3", `<category domain="category" nicename="flowers"/><category domain="topic" nicename="roses"/></item><item><title>Object fixture 3`, 1)
			wxr = strings.Replace(wxr, "</item></channel>", `<category domain="category" nicename="gardens"/>
				</item><wp:category><wp:term_id>201</wp:term_id><wp:category_nicename>gardens</wp:category_nicename></wp:category>
				<wp:category><wp:term_id>202</wp:term_id><wp:category_nicename>flowers</wp:category_nicename><wp:category_parent>gardens</wp:category_parent></wp:category></channel>`, 1)
			report, err := Apply(ctx, db, strings.NewReader(wxr), strings.NewReader(acf), mapping, opts)
			if err != nil || !report.Complete || report.Outcomes["created"] != 3 {
				t.Fatalf("filtered import stopped: %+v, %v", report.Outcomes, err)
			}
			id := func(raw int64) uuid.UUID { return storage.WordPressContentID(opts.SiteID, mapping.SourceKey, raw) }
			revision, err := db.GetRevision(ctx, id(1), dest.TypeID, 1)
			if err != nil || len(revision.Values) != len(tc.targets) {
				t.Fatalf("read filtered references: %v", err)
			}
			for i, value := range revision.Values {
				if value.Reference == nil || *value.Reference != id(tc.targets[i]) || value.Ordinal != int64(i) {
					t.Fatalf("wrong target or order for filtered selection %d", i)
				}
			}
			wxr = strings.Replace(wxr, `nicename="flowers"/><category domain="topic" nicename="roses"/>`, `nicename="unrelated"/>`, 1)
			report, err = Apply(ctx, db, strings.NewReader(wxr), strings.NewReader(acf), mapping, opts)
			if !errors.Is(err, ErrUnreconciled) || !report.Complete || report.Outcomes["conflict"] != 1 {
				t.Fatalf("removed source term allowed a stale reference: %+v, %v", report.Outcomes, err)
			}
		})
	}
}

func TestACFPostObjectDatabaseContract(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || engine == "" || dsn == "" {
		t.Skip("post object round-trip requires a configured disposable database")
	}
	ctx := t.Context()
	db, err := storage.Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	opts := Options{SiteID: uuid.New(), ActorID: uuid.New(), HostID: uuid.New()}
	hostGarden(t, db, opts)
	const acf = `{"key":"group_post_objects","fields":[{"key":"field_related","name":"related","type":"post_object",
		"post_type":["post"],"post_status":["publish","draft"]}]}`
	kind := uuid.New()
	compiled, err := CompileACFWithOptions(strings.NewReader(acf),
		storage.TypeDefinition{SiteID: opts.SiteID, TypeID: kind, Namespace: "object-test", Key: "post", Label: "Post"},
		ACFCompileOptions{MapPostObjects: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ProvisionType(ctx, compiled.Definition); err != nil {
		t.Fatal(err)
	}
	private, err := db.CreateDraft(ctx, storage.CreateDraftInput{SiteID: opts.SiteID, TypeID: kind,
		EditorID: opts.ActorID, OwnerID: opts.ActorID, Locale: "en", Title: "Private mapped target", Body: []byte(`[]`)})
	if err != nil {
		t.Fatal(err)
	}
	const occupied = "/en/existing-private"
	if _, err := db.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: opts.SiteID,
		ContentID: private.ContentID, ActorID: opts.ActorID, ExpectedVersion: private.Version},
		HostID: opts.HostID, Revision: private.Revision, Visibility: "private", Path: occupied}); err != nil {
		t.Fatal(err)
	}
	mapping := Mapping{SourceKey: "post-object-contract", Types: map[string]TypeMapping{
		"post": {TypeID: kind, Locale: "en", Fields: compiled.Fields}},
		PostObjects: map[string]map[string]PostObjectMapping{"field_related": {
			"outside": {ContentID: private.ContentID, TypeID: kind, PostType: "post", PostStatus: "publish"},
		}},
	}
	apply := func(wxr string, mapping Mapping, opts Options, wantErr error) Report {
		t.Helper()
		report, err := Apply(ctx, db, strings.NewReader(wxr), strings.NewReader(acf), mapping, opts)
		if !errors.Is(err, wantErr) || !report.Complete {
			t.Fatalf("post object import stopped: %+v, %v", report.Outcomes, err)
		}
		return report
	}
	id := func(mapping Mapping, raw int64) uuid.UUID {
		return storage.WordPressContentID(opts.SiteID, mapping.SourceKey, raw)
	}
	wxr := postObjectFixtureWXR(postObjectFixtureItem{1, "draft", "2"}, postObjectFixtureItem{2, "draft", ""},
		postObjectFixtureItem{3, "draft", "4"}, postObjectFixtureItem{4, "draft", "3"},
		postObjectFixtureItem{5, "draft", "5"}, postObjectFixtureItem{6, "draft", "outside"})
	report := apply(wxr, mapping, opts, nil)
	if report.Outcomes["created"] != 6 || report.Published != 0 {
		t.Fatalf("forward, cycle, self and external links did not import: %+v", report.Outcomes)
	}
	for sourceID, target := range map[int64]uuid.UUID{
		1: id(mapping, 2), 3: id(mapping, 4), 4: id(mapping, 3), 5: id(mapping, 5), 6: private.ContentID,
	} {
		revision, err := db.GetRevision(ctx, id(mapping, sourceID), kind, 1)
		if err != nil || len(revision.Values) != 1 || revision.Values[0].Reference == nil || *revision.Values[0].Reference != target ||
			revision.Values[0].FieldID != compiled.Fields["field_related"].FieldID {
			t.Fatalf("wrong stored reference for fixture item %d: %v", sourceID, err)
		}
	}
	if repeat := apply(wxr, mapping, opts, nil); repeat.Outcomes["unchanged"] != 6 || repeat.Published != 0 {
		t.Fatalf("retry changed imported checkpoints: %+v", repeat.Outcomes)
	}
	// A flat post object field also opts in to the full article fingerprint.
	// An upstream title edit must survive even when its target stays identical.
	wxr = strings.Replace(wxr, "<title>Object fixture 1</title>", "<title>Revised source title</title>", 1)
	if updated := apply(wxr, mapping, opts, nil); updated.Outcomes["updated"] != 1 || updated.Outcomes["unchanged"] != 5 {
		t.Fatalf("title-only source edit lost on reimport: %+v", updated.Outcomes)
	}
	privateStatus, err := db.ContentStatus(ctx, opts.SiteID, private.ContentID)
	if err != nil || privateStatus.Visibility == nil || *privateStatus.Visibility != "private" {
		t.Fatalf("explicit mapping changed private visibility: %+v, %v", privateStatus, err)
	}
	old, err := db.GetRevision(ctx, id(mapping, 4), kind, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SaveDraft(ctx, storage.SaveDraftInput{ContentID: id(mapping, 4), TypeID: kind,
		EditorID: opts.ActorID, ExpectedVersion: 1, Title: "Local edit", Body: old.Body, Values: old.Values}); err != nil {
		t.Fatal(err)
	}
	if stale := apply(wxr, mapping, opts, ErrUnreconciled); stale.Outcomes["conflict"] != 2 || stale.Outcomes["unchanged"] != 4 {
		t.Fatalf("stale cycle not rejected independently: %+v", stale.Outcomes)
	}
	edited, err := db.GetRevision(ctx, id(mapping, 4), kind, 2)
	if err != nil || edited.Title != "Local edit" {
		t.Fatalf("retry replaced the local edit: %v", err)
	}

	broken := mapping
	broken.SourceKey = "post-object-failed"
	broken.Items = map[string]ItemMapping{
		"11": {PublishPath: "/en/cycle-first"},
		"12": {PublishPath: occupied},
	}
	publish := opts
	publish.Publish = true
	cycle := postObjectFixtureWXR(postObjectFixtureItem{11, "publish", "12"}, postObjectFixtureItem{12, "publish", "11"})
	if failed := apply(cycle, broken, publish, ErrUnreconciled); failed.Outcomes["conflict"] != 2 || failed.Published != 0 {
		t.Fatalf("conflicting cycle reported a partial publish: %+v", failed.Outcomes)
	}
	for _, external := range []int64{11, 12} {
		if _, err := db.ContentStatus(ctx, opts.SiteID, id(broken, external)); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("failed cycle retained content: %v", err)
		}
	}
	if _, _, err := db.ResolvePublic(ctx, opts.SiteID, opts.HostID, "/en/cycle-first"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("failed cycle exposed a route: %v", err)
	}
	broken.Items["12"] = ItemMapping{PublishPath: "/en/cycle-second"}
	if repaired := apply(cycle, broken, publish, nil); repaired.Outcomes["created"] != 2 || repaired.Published != 2 {
		t.Fatalf("failed cycle retained checkpoints: %+v", repaired.Outcomes)
	}

	missing := postObjectFixtureWXR(postObjectFixtureItem{21, "draft", "999"})
	if absent := apply(missing, mapping, opts, ErrUnreconciled); absent.Outcomes["conflict"] != 1 {
		t.Fatalf("missing object was accepted: %+v", absent.Outcomes)
	}
	unacceptable := mapping
	unacceptable.PostObjects = map[string]map[string]PostObjectMapping{"field_related": {
		"outside": {ContentID: private.ContentID, TypeID: kind, PostType: "post", PostStatus: "private"},
	}}
	filtered := postObjectFixtureWXR(postObjectFixtureItem{22, "draft", "outside"})
	if _, err := Apply(ctx, db, strings.NewReader(filtered), strings.NewReader(acf), unacceptable, opts); err == nil {
		t.Fatal("external source status outside the ACF filter was accepted")
	}
}

func TestACFReferenceListDatabaseContract(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || engine == "" || dsn == "" {
		t.Skip("reference list round-trip requires a configured disposable database")
	}
	ctx := t.Context()
	db, err := storage.Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	opts := Options{SiteID: uuid.New(), ActorID: uuid.New(), HostID: uuid.New()}
	hostGarden(t, db, opts)
	const acf = `{"key":"group_related","fields":[
		{"key":"field_related","name":"related","type":"relationship","max":"2"},
		{"key":"field_show","name":"show","type":"true_false"},
		{"key":"field_limited","name":"limited","type":"relationship","min":1,"required":1,
		 "conditional_logic":[[{"field":"field_show","operator":"==","value":"1"}]]}
	]}`
	dest := storage.TypeDefinition{SiteID: opts.SiteID, TypeID: uuid.New(), Namespace: "object-test", Key: "post", Label: "Post"}
	compiled, err := CompileACFWithOptions(strings.NewReader(acf), dest, ACFCompileOptions{MapPostObjects: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ProvisionType(ctx, compiled.Definition); err != nil {
		t.Fatal(err)
	}
	mapping := Mapping{SourceKey: "relationship-contract", Types: map[string]TypeMapping{
		"post": {TypeID: dest.TypeID, Locale: "en", Fields: compiled.Fields},
	}}
	apply := func(selection, outcome string, want int) {
		t.Helper()
		wxr := postObjectFixtureWXR(
			postObjectFixtureItem{1, "draft", selection},
			postObjectFixtureItem{2, "draft", "a:1:{i:0;i:1;}"},
			postObjectFixtureItem{3, "draft", "a:0:{}"},
		)
		report, err := Apply(ctx, db, strings.NewReader(wxr), strings.NewReader(acf), mapping, opts)
		if err != nil || !report.Complete || report.Outcomes[outcome] != want {
			t.Fatalf("reference list cycle did not %s: %+v, %v", outcome, report.Outcomes, err)
		}
	}
	contentID := func(raw int64) uuid.UUID {
		return storage.WordPressContentID(opts.SiteID, mapping.SourceKey, raw)
	}
	apply(`a:2:{i:0;s:1:"2";i:1;i:3;}`, "created", 3)
	original, err := db.GetRevision(ctx, contentID(1), dest.TypeID, 1)
	if err != nil || len(original.Values) != 2 {
		t.Fatalf("read original selections: %v", err)
	}
	apply(`a:2:{i:0;i:3;i:1;s:1:"2";}`, "updated", 1)
	reordered, err := db.GetRevision(ctx, contentID(1), dest.TypeID, 2)
	if err != nil || len(reordered.Values) != 2 {
		t.Fatalf("read reordered selections: %v", err)
	}
	for i, value := range reordered.Values {
		if value.ID != original.Values[1-i].ID || value.Reference == nil || *value.Reference != contentID(int64(3-i)) || value.Ordinal != int64(i) {
			t.Fatalf("wrong selection identity, reference or order at ordinal %d", i)
		}
	}
	apply(`a:2:{i:0;i:3;i:1;s:1:"2";}`, "unchanged", 3)
	empty, err := db.GetRevision(ctx, contentID(3), dest.TypeID, 1)
	if err != nil || len(empty.Values) != 1 || empty.Values[0].State != "null" || empty.Values[0].Reference != nil {
		t.Fatalf("explicit empty list lost its null state: %v", err)
	}
	conditional := func(id int64, show string) (Report, error) {
		t.Helper()
		wxr := offlineWXR(offlineItem(id, "post", offlineMeta("show", show)+offlineMeta("limited", "a:0:{}")))
		return Apply(ctx, db, strings.NewReader(wxr), strings.NewReader(acf), mapping, opts)
	}
	if hidden, err := conditional(4, "0"); err != nil || hidden.Outcomes["created"] != 1 {
		t.Fatalf("hidden list rejected its waived minimum: %+v, %v", hidden.Outcomes, err)
	}
	if visible, err := conditional(5, "1"); !errors.Is(err, ErrUnreconciled) || visible.Outcomes["created"] != 0 {
		t.Fatalf("visible list accepted a selection count below its minimum: %+v, %v", visible.Outcomes, err)
	}
}

// hostGarden makes the host of opts the main garden of its site, as an
// installation does. Imported items belong to that garden.
func hostGarden(t *testing.T, db *storage.Store, opts Options) {
	t.Helper()
	settings, err := db.ReadingSettings(t.Context(), opts.SiteID, opts.HostID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetReadingSettings(t.Context(), opts.SiteID, opts.HostID, 0, settings); err != nil {
		t.Fatal(err)
	}
}
