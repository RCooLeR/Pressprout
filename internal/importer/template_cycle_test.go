package importer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const templateCycleACF = `[
	{"key":"group_single","location":[[{"param":"post_template","operator":"==","value":"default"}]],"fields":[
		{"key":"field_related","name":"related","type":"post_object","post_status":["publish"]}
	]},
	{"key":"group_multi","location":[[{"param":"post_template","operator":"==","value":"multi.php"}]],"fields":[
		{"key":"field_related","name":"related","type":"relationship","post_status":["draft","publish"]}
	]},
	{"key":"group_text","location":[[{"param":"post_template","operator":"==","value":"text.php"}]],"fields":[
		{"key":"field_related","name":"related","type":"text"}
	]}
]`

func templateCycleMapping(t *testing.T, site uuid.UUID) (Mapping, map[uuid.UUID]storage.TypeDefinition) {
	t.Helper()
	types := make(map[string]TypeMapping)
	definitions := make(map[uuid.UUID]storage.TypeDefinition)
	for _, template := range []struct{ name, key string }{
		{"default", "single"}, {"multi.php", "multi"}, {"text.php", "text"},
	} {
		screen := &ACFLocationContext{PostType: "post", PostTemplate: template.name}
		dest := storage.TypeDefinition{SiteID: site, TypeID: uuid.New(), Namespace: "template-cycle", Key: template.key, Label: template.key}
		compiled, err := CompileACFWithOptions(strings.NewReader(templateCycleACF), dest, ACFCompileOptions{MapPostObjects: true, Screen: screen})
		if err != nil {
			t.Fatal(err)
		}
		types[template.name] = TypeMapping{TypeID: dest.TypeID, Locale: "en", Fields: compiled.Fields, ACFScreen: screen}
		definitions[dest.TypeID] = compiled.Definition
	}
	return Mapping{SourceKey: "template-cycle", TemplateTypes: map[string]map[string]TypeMapping{"post": types}}, definitions
}

func templateCycleWXR(firstStatus, secondStatus, firstMeta string) string {
	wxr := postObjectFixtureWXR(
		postObjectFixtureItem{1, firstStatus, "2"},
		postObjectFixtureItem{2, secondStatus, "a:1:{i:0;i:1;}"},
		postObjectFixtureItem{3, "draft", "999"},
		postObjectFixtureItem{4, "draft", ""},
	)
	for id, meta := range map[int]string{
		1: firstMeta,
		2: menuMeta("_wp_page_template", "multi.php"),
		3: menuMeta("_wp_page_template", "text.php"),
		4: menuMeta("_wp_page_template", "outside.php"),
	} {
		title := fmt.Sprintf("Object fixture %d</title>", id)
		wxr = strings.Replace(wxr, title, title+meta, 1)
	}
	return wxr
}

type templateCycleTarget struct {
	screenFixtureTarget
	definitions map[uuid.UUID]storage.TypeDefinition
	groups      int
}

func (f *templateCycleTarget) TypeSchemaStatus(_ context.Context, _ uuid.UUID, id uuid.UUID) (storage.TypeSchemaStatus, error) {
	return storage.TypeSchemaStatus{Definition: f.definitions[id]}, nil
}

func (f *templateCycleTarget) ImportWordPressGroupFrom(ctx context.Context, headers []storage.WordPressImportInput, load func(int) (storage.WordPressImportInput, error)) ([]storage.WordPressImportResult, error) {
	f.groups++
	results := make([]storage.WordPressImportResult, len(headers))
	for i, header := range headers {
		if len(header.Draft.Values) != 0 || len(header.Draft.Body) != 0 {
			return nil, errors.New("group header included draft payload")
		}
		if _, err := load(i); err != nil {
			return nil, err
		}
		in, err := load(i)
		if err != nil {
			return nil, err
		}
		if in.Fingerprint != header.Fingerprint || in.Draft.TypeID != header.Draft.TypeID ||
			!reflect.DeepEqual(in.SEOFocus, header.SEOFocus) {
			return nil, errors.New("group replay switched mapping routes")
		}
		results[i], err = f.ImportWordPressItem(ctx, in)
		if err != nil {
			return nil, err
		}
	}
	return results, nil
}

func TestApplyPostObjectsAcrossTemplates(t *testing.T) {
	opts := Options{SiteID: uuid.New(), ActorID: uuid.New()}
	mapping, definitions := templateCycleMapping(t, opts.SiteID)
	target := &templateCycleTarget{definitions: definitions, screenFixtureTarget: screenFixtureTarget{
		nestedFixtureTarget: nestedFixtureTarget{fakeTarget: *newFakeTarget(mapping)},
	}}
	routes := mapping.TemplateTypes["post"]
	apply := func(wxr string) (Report, error) {
		t.Helper()
		return Apply(t.Context(), target, strings.NewReader(wxr), strings.NewReader(templateCycleACF), mapping, opts)
	}
	report, err := apply(templateCycleWXR("draft", "publish", ""))
	if err != nil || !report.Complete || target.groups != 1 || report.Outcomes["created"] != 3 || report.Outcomes["skipped"] != 1 {
		t.Fatalf("cross-template cycle did not import: %+v, %v", report.Outcomes, err)
	}
	screen := report.Inventory.ACFScreens["post"]
	if screen.Matched != 3 || screen.Excluded != 1 || len(screen.MatchedByType) != 3 {
		t.Fatalf("unexpected aggregate screen counts: %+v", screen)
	}
	for id, template := range map[int64]string{1: "default", 2: "multi.php", 3: "text.php"} {
		in, route := target.items[id], routes[template]
		values := in.Draft.Values
		if in.Draft.TypeID != route.TypeID || len(values) != 1 || values[0].FieldID != route.Fields["field_related"].FieldID ||
			screen.MatchedByType[in.Draft.TypeID] != 1 {
			t.Fatalf("item %d used the wrong ACF scope: %+v", id, in)
		}
		if id == 3 {
			if values[0].Text == nil || *values[0].Text != "999" || len(in.PostTargets) != 0 {
				t.Fatalf("text scope incorrectly tried to resolve a post: %+v", in)
			}
			continue
		}
		other := target.items[3-id]
		related := storage.WordPressContentID(opts.SiteID, mapping.SourceKey, other.ExternalID)
		if len(in.PostTargets) != 1 || in.PostTargets[0].TypeID != other.Draft.TypeID ||
			values[0].Reference == nil || *values[0].Reference != related {
			t.Fatalf("item %d referenced the wrong destination: %+v", id, in)
		}
	}
	for _, wxr := range []string{
		templateCycleWXR("draft", "draft", ""),
		templateCycleWXR("draft", "publish", "<wp:post_password>protected</wp:post_password>"),
		templateCycleWXR("draft", "trash", ""),
	} {
		report, err := apply(wxr)
		if !errors.Is(err, ErrUnreconciled) || !report.Complete || target.groups != 1 ||
			report.Outcomes["unchanged"] != 1 || report.Outcomes["conflict"] == 0 {
			t.Fatalf("cycle accepted a filtered, protected, or trashed target: %+v, %v", report.Outcomes, err)
		}
	}

	target.checkpoints = map[int64]uuid.UUID{4: routes["multi.php"].TypeID}
	report, err = apply(templateCycleWXR("draft", "publish", ""))
	if !errors.Is(err, ErrUnreconciled) || report.Outcomes["conflict"] != 1 ||
		report.Outcomes["unchanged"] != 3 || !strings.Contains(report.Details[len(report.Details)-1].Reason, "prior import") {
		t.Fatalf("excluded item hid an earlier import to a configured destination: %+v, %v", report.Outcomes, err)
	}
	target.checkpoints[4] = uuid.New()
	report, err = apply(templateCycleWXR("draft", "publish", ""))
	if err != nil || report.Outcomes["skipped"] != 1 || report.Outcomes["unchanged"] != 3 {
		t.Fatalf("previous import in another scope interfered with this run: %+v, %v", report.Outcomes, err)
	}
}

func TestCrossTemplatePostObjectCycleDatabaseContract(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || engine == "" || dsn == "" {
		t.Skip("cross-template post object import requires a configured disposable database")
	}
	ctx := t.Context()
	db, err := storage.Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	opts := Options{SiteID: uuid.New(), ActorID: uuid.New(), HostID: uuid.New(), Publish: true}
	hostGarden(t, db, opts)
	mapping, definitions := templateCycleMapping(t, opts.SiteID)
	for _, definition := range definitions {
		if err := db.ProvisionType(ctx, definition); err != nil {
			t.Fatal(err)
		}
	}
	const firstPath, occupied = "/en/cycle-first", "/en/occupied"
	routes := mapping.TemplateTypes["post"]
	draft, err := db.CreateDraft(ctx, storage.CreateDraftInput{SiteID: opts.SiteID, TypeID: routes["text.php"].TypeID,
		EditorID: opts.ActorID, OwnerID: opts.ActorID, Locale: "en", Title: "Occupied", Body: []byte(`[]`)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: opts.SiteID,
		ContentID: draft.ContentID, ActorID: opts.ActorID, ExpectedVersion: draft.Version},
		HostID: opts.HostID, Revision: draft.Revision, Visibility: "private", Path: occupied}); err != nil {
		t.Fatal(err)
	}
	mapping.Items = map[string]ItemMapping{"1": {PublishPath: firstPath}, "2": {PublishPath: occupied}}
	apply := func(wxr string, wantErr error) Report {
		t.Helper()
		report, err := Apply(ctx, db, strings.NewReader(wxr), strings.NewReader(templateCycleACF), mapping, opts)
		if !errors.Is(err, wantErr) || !report.Complete {
			t.Fatalf("unexpected cross-template import outcomes: %+v, %v", report.Outcomes, err)
		}
		return report
	}
	id := func(raw int64) uuid.UUID { return storage.WordPressContentID(opts.SiteID, mapping.SourceKey, raw) }
	wxr := templateCycleWXR("publish", "publish", "")
	if report := apply(wxr, ErrUnreconciled); report.Outcomes["conflict"] != 2 || report.Outcomes["created"] != 1 || report.Published != 0 {
		t.Fatalf("publication collision did not roll back the whole cycle: %+v", report.Outcomes)
	}
	for i := int64(1); i <= 2; i++ {
		if _, err := db.ContentStatus(ctx, opts.SiteID, id(i)); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("failed cycle retained a draft for WXR item %d: %v", i, err)
		}
	}
	if _, _, err := db.ResolvePublic(ctx, opts.SiteID, opts.HostID, firstPath); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("failed cycle exposed its first route: %v", err)
	}
	mapping.Items["2"] = ItemMapping{PublishPath: "/en/cycle-second"}
	if report := apply(wxr, nil); report.Outcomes["created"] != 2 || report.Outcomes["unchanged"] != 1 || report.Published != 2 {
		t.Fatalf("repaired cycle failed to publish together: %+v", report.Outcomes)
	}
	if report := apply(wxr, nil); report.Outcomes["unchanged"] != 3 || report.Published != 0 {
		t.Fatalf("cycle replay changed imported drafts: %+v", report.Outcomes)
	}
	for i, template := range map[int64]string{1: "default", 2: "multi.php"} {
		revision, err := db.GetRevision(ctx, id(i), routes[template].TypeID, 1)
		if err != nil || len(revision.Values) != 1 || revision.Values[0].Reference == nil || *revision.Values[0].Reference != id(3-i) {
			t.Fatalf("stored cycle edge for WXR item %d is incorrect: %v", i, err)
		}
	}
	changed := templateCycleWXR("publish", "publish", menuMeta("_wp_page_template", "text.php"))
	if report := apply(changed, ErrUnreconciled); report.Outcomes["conflict"] != 2 || report.Published != 0 {
		t.Fatalf("a template change overwrote the previous import or left a stale dependent: %+v", report.Outcomes)
	}
}
