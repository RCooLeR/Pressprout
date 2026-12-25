package storage

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

func TestThemeFieldProjection(t *testing.T) {
	rows, visibleChild, hiddenChild, absent, nullable, price, ref, privateParent, childOfPrivate :=
		uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	layout := "features"
	definitions := []FieldDefinition{
		{ID: rows, Key: "features", Kind: "container", Layout: layout, Public: true},
		{ID: visibleChild, ParentID: rows, Key: "visible", Kind: "text", Public: true},
		{ID: hiddenChild, ParentID: rows, Key: "hidden", Kind: "text", Filterable: true},
		{ID: absent, Key: "absent", Kind: "integer", Public: true},
		{ID: nullable, Key: "explicit_null", Kind: "integer", Public: true},
		{ID: price, Key: "price", Kind: "price", Public: true},
		{ID: ref, Key: "reference", Kind: "reference", Public: true},
		{ID: privateParent, Key: "hidden_rows", Kind: "container", Layout: layout},
		{ID: childOfPrivate, ParentID: privateParent, Key: "unsafe_child", Kind: "integer", Public: true},
	}
	first, second, firstRow, secondRow := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	a, b, secret := "<first>", "second", "private value"
	amount, currency := "1234567890.000000000001", "UAH"
	reference := uuid.New()
	values := []FieldValue{
		{ID: second, FieldID: rows, RowID: &secondRow, Ordinal: 12, State: "container", Kind: "container", Layout: &layout},
		{ID: uuid.New(), ParentID: &second, FieldID: visibleChild, State: "scalar", Kind: "text", Text: &b},
		{ID: first, FieldID: rows, RowID: &firstRow, Ordinal: 2, State: "container", Kind: "container", Layout: &layout},
		{ID: uuid.New(), ParentID: &first, FieldID: visibleChild, State: "scalar", Kind: "text", Text: &a},
		{ID: uuid.New(), ParentID: &first, FieldID: hiddenChild, Ordinal: 1, State: "scalar", Kind: "text", Text: &secret},
		{ID: uuid.New(), FieldID: nullable, Ordinal: 3, State: "null", Kind: "integer"},
		{ID: uuid.New(), FieldID: price, Ordinal: 4, State: "scalar", Kind: "price", Decimal: &amount, Currency: &currency},
		{ID: uuid.New(), FieldID: ref, Ordinal: 5, State: "scalar", Kind: "reference", Reference: &reference},
	}
	valid, err := validateValues(definitions, values)
	if err != nil {
		t.Fatal(err)
	}
	visible := visibleThemeFields(definitions, definitions)
	if _, found := visible[childOfPrivate]; found {
		t.Fatal("public child escaped a private container")
	}
	fields := projectThemeFields(visible, valid, themeReferences{})
	featureRows := fields["features"].Value.([]content.ThemeRow)
	if len(fields) != 3 || fields["absent"] != nil || fields["reference"] != nil ||
		fields["explicit_null"].State != "null" || fields["explicit_null"].Value != nil ||
		fields["price"].Value != (content.ThemePrice{Amount: amount, Currency: currency}) || len(featureRows) != 2 ||
		featureRows[0].Fields["visible"].Value != a || featureRows[0].Fields["hidden"] != nil ||
		featureRows[1].Fields["visible"].Value != b {
		t.Fatalf("unexpected projected field shape: %+v", fields)
	}
}

func TestThemeFieldRichTextRequiresBothEditors(t *testing.T) {
	id := uuid.New()
	for _, tc := range []struct{ retained, current string }{
		{"html_source", "html_source"}, {"html_source", "textarea"}, {"", "html_source"},
	} {
		old := FieldDefinition{ID: id, Key: "story", Kind: "text", TextEditor: tc.retained, Public: true}
		current := old
		current.TextEditor = tc.current
		visible := visibleThemeFields([]FieldDefinition{old}, []FieldDefinition{current})
		got, ok := visible[id]
		if !ok || (got.TextEditor == "html_source") != (tc.retained == "html_source" && tc.current == "html_source") {
			t.Fatalf("retained %q, current %q: %+v", tc.retained, tc.current, got)
		}
	}
}

func TestThemeFieldContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	publicID, priorPrivateID := uuid.New(), uuid.New()
	def := TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "themefield",
		Label: "Theme field", Fields: []FieldDefinition{
			{ID: publicID, Key: "subtitle", Kind: "text", Public: true, TextEditor: "html_source"},
			{ID: priorPrivateID, Key: "detail", Kind: "integer", Filterable: true},
		}}
	if err := store.ProvisionType(ctx, def); err != nil {
		t.Fatal(err)
	}
	old, later := "<p>Pinned value</p>", "<p>Later draft value</p>"
	number := int64(9007199254740993)
	values := func(label string) []FieldValue {
		return []FieldValue{
			{ID: uuid.New(), FieldID: publicID, State: "scalar", Kind: "text", Text: &label},
			{ID: uuid.New(), FieldID: priorPrivateID, Ordinal: 1, State: "scalar", Kind: "integer", Integer: &number},
		}
	}
	first, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, ContentID: contractContent,
		OwnerID: contractActor, EditorID: contractActor, Locale: "en", Title: "Theme fixture", Slug: "theme-field",
		Body: json.RawMessage(`[]`), Values: values(old)})
	if err != nil {
		t.Fatal(err)
	}
	change := PublicationChange{SiteID: contractSite, ContentID: contractContent, ActorID: contractActor, ExpectedVersion: first.Version}
	const path = "/en/theme-field"
	publication := PublishInput{PublicationChange: change, HostID: contractHost, Revision: first.Revision, Path: path, Visibility: "public"}
	if _, err = store.Publish(ctx, publication); err != nil {
		t.Fatal(err)
	}
	draft, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: contractContent, TypeID: contractType, EditorID: contractActor,
		ExpectedVersion: first.Version + 1, Title: "Later draft", Slug: "theme-field", Body: json.RawMessage(`[]`), Values: values(later)})
	if err != nil {
		t.Fatal(err)
	}
	before, page, err := store.ReadPublicRender(ctx, contractSite, contractHost, path)
	if err != nil || len(page.Fields) != 1 || page.Fields["subtitle"] == nil || page.Fields["subtitle"].Value != old || !page.Fields["subtitle"].RichText {
		t.Fatalf("published render did not pin explicit public value: %v", err)
	}
	def.Fields[0].TextEditor = "textarea"
	if version, err := store.UpdateTypeSchema(ctx, def, 1); err != nil || version != 2 {
		t.Fatalf("update text editor returned version %d, %v", version, err)
	}
	changed, page, err := store.ReadPublicRender(ctx, contractSite, contractHost, path)
	if err != nil || changed.FieldPolicyVersion == before.FieldPolicyVersion || page.Fields["subtitle"] == nil ||
		page.Fields["subtitle"].RichText || page.Fields["subtitle"].Value != old {
		t.Fatalf("editor change failed to downgrade the existing publication to text: %v", err)
	}
	def.Fields[0].Public, def.Fields[1].Public = false, true
	if version, err := store.UpdateTypeSchema(ctx, def, 2); err != nil || version != 3 {
		t.Fatalf("update visibility policy returned version %d, %v", version, err)
	}
	gate, err := store.PublicGate(ctx, contractSite, contractHost, path)
	if err != nil || gate.Item != before.Item || gate.SchemaVersion != before.SchemaVersion || gate.FieldPolicyVersion == before.FieldPolicyVersion {
		t.Fatalf("warm gate did not change with visibility policy: %+v, %v", gate, err)
	}
	after, page, err := store.ReadPublicRender(ctx, contractSite, contractHost, path)
	if err != nil || after != gate || len(page.Fields) != 0 {
		t.Fatalf("current policy leaked an old private value: %v", err)
	}
	newDraft, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: contractContent, TypeID: contractType,
		EditorID: contractActor, ExpectedVersion: draft.Version, Title: "Public typed detail", Slug: "theme-field",
		Body: json.RawMessage(`[]`), Values: values(later)})
	if err != nil {
		t.Fatal(err)
	}
	publication.ExpectedVersion, publication.Revision = newDraft.Version, newDraft.Revision
	if _, err = store.Publish(ctx, publication); err != nil {
		t.Fatal(err)
	}
	page, err = store.LookupPublicPage(ctx, contractSite, contractHost, path)
	if err != nil || len(page.Fields) != 1 || page.Fields["detail"] == nil || page.Fields["detail"].Value != number {
		t.Fatalf("public field did not retain exact typed integer: %v", err)
	}
	t.Run("VisibilityModes", func(t *testing.T) {
		testFieldVisibilityPublicAPIContract(t, store)
	})
	t.Run("ThemeQueries", func(t *testing.T) {
		testThemeQueriesContract(t, store)
	})
}

func TestFieldVisibilityModes(t *testing.T) {
	// Validate EffectiveVisibility, VisibleInTheme, VisibleInPublicAPI and validation rules.
	cases := []struct {
		def       FieldDefinition
		effective string
		theme     bool
		api       bool
		valid     bool
	}{
		{FieldDefinition{ID: uuid.New(), Key: "a", Kind: "text"}, FieldVisibilityPrivate, false, false, true},
		{FieldDefinition{ID: uuid.New(), Key: "b", Kind: "text", Public: true}, FieldVisibilityPublicAPI, true, true, true},
		{FieldDefinition{ID: uuid.New(), Key: "c", Kind: "text", Visibility: FieldVisibilityPrivate}, FieldVisibilityPrivate, false, false, true},
		{FieldDefinition{ID: uuid.New(), Key: "d", Kind: "text", Visibility: FieldVisibilityThemeOnly}, FieldVisibilityThemeOnly, true, false, true},
		{FieldDefinition{ID: uuid.New(), Key: "e", Kind: "text", Public: true, Visibility: FieldVisibilityThemeOnly}, FieldVisibilityThemeOnly, true, false, true},
		{FieldDefinition{ID: uuid.New(), Key: "f", Kind: "text", Visibility: FieldVisibilityPublicAPI}, FieldVisibilityPublicAPI, true, true, true},
		{FieldDefinition{ID: uuid.New(), Key: "g", Kind: "text", Public: true, Visibility: FieldVisibilityPublicAPI}, FieldVisibilityPublicAPI, true, true, true},
		{FieldDefinition{ID: uuid.New(), Key: "h", Kind: "text", Public: true, Visibility: FieldVisibilityPrivate}, FieldVisibilityPrivate, false, false, false},
		{FieldDefinition{ID: uuid.New(), Key: "i", Kind: "text", Visibility: "unknown"}, FieldVisibilityPrivate, false, false, false},
	}
	for _, tc := range cases {
		err := validateFields([]FieldDefinition{tc.def})
		if (err == nil) != tc.valid {
			t.Fatalf("%s: validateFields err=%v want valid=%v", tc.def.Key, err, tc.valid)
		}
		if tc.valid {
			if tc.def.EffectiveVisibility() != tc.effective || tc.def.VisibleInTheme() != tc.theme || tc.def.VisibleInPublicAPI() != tc.api {
				t.Fatalf("%s: got (%q, %v, %v), want (%q, %v, %v)", tc.def.Key, tc.def.EffectiveVisibility(), tc.def.VisibleInTheme(), tc.def.VisibleInPublicAPI(), tc.effective, tc.theme, tc.api)
			}
		}
	}

	// Visibility transitions do not change the stored value contract.
	fID := uuid.New()
	base := []FieldDefinition{{ID: fID, Key: "note", Kind: "text", Public: true, Visibility: FieldVisibilityPublicAPI}}
	next := []FieldDefinition{{ID: fID, Key: "note", Kind: "text", Public: true, Visibility: FieldVisibilityThemeOnly}}
	if conflicts := fieldConflicts(base, next); len(conflicts) != 0 {
		t.Fatalf("visibility change caused schema conflicts: %+v", conflicts)
	}

	// Event feed mapping refuses theme_only fields.
	if eventFieldKind("start_date", FieldDefinition{Kind: "date", Public: true, Visibility: FieldVisibilityThemeOnly}) {
		t.Fatal("event feed accepted theme_only field")
	}
	if !eventFieldKind("start_date", FieldDefinition{Kind: "date", Public: true, Visibility: FieldVisibilityPublicAPI}) {
		t.Fatal("event feed rejected public_api field")
	}

	// Projection marks theme_only fields, children of theme_only containers,
	// downgraded public_api->theme_only fields, and upgraded theme_only->public_api
	// fields as ThemeOnly while keeping them available to Go templates.
	pubID, themeID, contThemeID, childPubID, upgradedID, downgradedID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	layout := "group"
	retained := []FieldDefinition{
		{ID: pubID, Key: "pub", Kind: "text", Visibility: FieldVisibilityPublicAPI},
		{ID: themeID, Key: "theme_note", Kind: "text", Visibility: FieldVisibilityThemeOnly},
		{ID: contThemeID, Key: "theme_box", Kind: "container", Layout: layout, Visibility: FieldVisibilityThemeOnly},
		{ID: childPubID, ParentID: contThemeID, Key: "nested", Kind: "text", Visibility: FieldVisibilityPublicAPI},
		{ID: upgradedID, Key: "upgraded", Kind: "text", Visibility: FieldVisibilityThemeOnly},
		{ID: downgradedID, Key: "downgraded", Kind: "text", Visibility: FieldVisibilityPublicAPI},
	}
	active := []FieldDefinition{
		{ID: pubID, Key: "pub", Kind: "text", Visibility: FieldVisibilityPublicAPI},
		{ID: themeID, Key: "theme_note", Kind: "text", Visibility: FieldVisibilityThemeOnly},
		{ID: contThemeID, Key: "theme_box", Kind: "container", Layout: layout, Visibility: FieldVisibilityThemeOnly},
		{ID: childPubID, ParentID: contThemeID, Key: "nested", Kind: "text", Visibility: FieldVisibilityPublicAPI},
		{ID: upgradedID, Key: "upgraded", Kind: "text", Visibility: FieldVisibilityPublicAPI},
		{ID: downgradedID, Key: "downgraded", Kind: "text", Visibility: FieldVisibilityThemeOnly},
	}
	boxVal, boxRow := uuid.New(), uuid.New()
	val := "hello"
	values := []FieldValue{
		{ID: uuid.New(), FieldID: pubID, Ordinal: 0, State: "scalar", Kind: "text", Text: &val},
		{ID: uuid.New(), FieldID: themeID, Ordinal: 1, State: "scalar", Kind: "text", Text: &val},
		{ID: boxVal, FieldID: contThemeID, RowID: &boxRow, Ordinal: 2, State: "container", Kind: "container", Layout: &layout},
		{ID: uuid.New(), ParentID: &boxVal, FieldID: childPubID, Ordinal: 0, State: "scalar", Kind: "text", Text: &val},
		{ID: uuid.New(), FieldID: upgradedID, Ordinal: 3, State: "scalar", Kind: "text", Text: &val},
		{ID: uuid.New(), FieldID: downgradedID, Ordinal: 4, State: "scalar", Kind: "text", Text: &val},
	}
	visible := visibleThemeFields(retained, active)
	publicAPI := visiblePublicAPIFields(visible, active)
	projected := projectThemeFields(visible, values, themeReferences{publicAPI: publicAPI})
	if projected["pub"] == nil || projected["pub"].ThemeOnly {
		t.Fatalf("public_api field wrong: %+v", projected["pub"])
	}
	if projected["theme_note"] == nil || !projected["theme_note"].ThemeOnly {
		t.Fatalf("theme_only field wrong: %+v", projected["theme_note"])
	}
	if projected["theme_box"] == nil || !projected["theme_box"].ThemeOnly {
		t.Fatalf("theme_only container wrong: %+v", projected["theme_box"])
	}
	boxRows := projected["theme_box"].Value.([]content.ThemeRow)
	if len(boxRows) != 1 || boxRows[0].Fields["nested"] == nil || !boxRows[0].Fields["nested"].ThemeOnly {
		t.Fatalf("child of theme_only container escaped to public API: %+v", boxRows)
	}
	if projected["upgraded"] == nil || !projected["upgraded"].ThemeOnly {
		t.Fatalf("upgraded theme_only->public_api field retroactively leaked to public API: %+v", projected["upgraded"])
	}
	if projected["downgraded"] == nil || !projected["downgraded"].ThemeOnly {
		t.Fatalf("downgraded public_api->theme_only field was not immediately suppressed from public API: %+v", projected["downgraded"])
	}
}

func testFieldVisibilityPublicAPIContract(t *testing.T, store *Store) {
	ctx := t.Context()
	visTypeID, visContentID := uuid.New(), uuid.New()
	apiFieldID, themeFieldID := uuid.New(), uuid.New()
	choices := FieldChoices(`[{"value":"alpha","label":"Alpha"},{"value":"beta","label":"Beta"}]`)
	def := TypeDefinition{
		SiteID: contractSite, TypeID: visTypeID, Namespace: "contract", Key: "visapi", Label: "VisAPI",
		Fields: []FieldDefinition{
			{ID: apiFieldID, Key: "api_tag", Kind: "text", Filterable: true, Public: true, Visibility: FieldVisibilityPublicAPI, Choices: choices},
			{ID: themeFieldID, Key: "theme_tag", Kind: "text", Filterable: true, Public: true, Visibility: FieldVisibilityThemeOnly, Choices: choices},
		},
	}
	if err := store.ProvisionType(ctx, def); err != nil {
		t.Fatal(err)
	}
	alpha, beta := "alpha", "beta"
	draft, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: contractSite, TypeID: visTypeID, ContentID: visContentID,
		OwnerID: contractActor, EditorID: contractActor, Locale: "en",
		Title: "Vis Article", Slug: "vis-article", Body: json.RawMessage(`[]`),
		Values: []FieldValue{
			{ID: uuid.New(), FieldID: apiFieldID, Ordinal: 0, State: "scalar", Kind: "text", Text: &alpha},
			{ID: uuid.New(), FieldID: themeFieldID, Ordinal: 1, State: "scalar", Kind: "text", Text: &beta},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: contractSite, ContentID: visContentID, ActorID: contractActor, ExpectedVersion: draft.Version},
		HostID:            contractHost, Revision: draft.Revision, Path: "/en/vis-article", Visibility: "public",
	}); err != nil {
		t.Fatal(err)
	}

	// Render returns both fields, marking theme_tag as ThemeOnly.
	_, page, err := store.ReadPublicRender(ctx, contractSite, contractHost, "/en/vis-article")
	if err != nil {
		t.Fatal(err)
	}
	if page.Fields["api_tag"] == nil || page.Fields["api_tag"].ThemeOnly {
		t.Fatalf("api_tag wrong: %+v", page.Fields["api_tag"])
	}
	if page.Fields["theme_tag"] == nil || !page.Fields["theme_tag"].ThemeOnly {
		t.Fatalf("theme_tag wrong: %+v", page.Fields["theme_tag"])
	}

	// Public API field filter accepts api_tag and refuses theme_tag.
	baseQuery := PublicContentQuery{SiteID: contractSite, HostID: contractHost, Locale: "en", Namespace: "contract", TypeKey: "visapi", Limit: 10}
	okPage, err := store.ListPublicFieldContent(ctx, PublicFieldQuery{Base: baseQuery, Filters: []PublicFieldFilter{{Key: "api_tag", Value: "alpha"}}})
	if err != nil || len(okPage.Items) != 1 {
		t.Fatalf("public_api filter failed: err=%v items=%d", err, len(okPage.Items))
	}
	if _, err := store.ListPublicFieldContent(ctx, PublicFieldQuery{Base: baseQuery, Filters: []PublicFieldFilter{{Key: "theme_tag", Value: "beta"}}}); err == nil {
		t.Fatal("ListPublicFieldContent allowed filtering on a theme_only field")
	}

	// Theme collection exposes both choices and allows filtering by theme_tag;
	// PublicAPIOnly collection omits theme_tag choices and refuses filtering by it.
	themeCol, err := store.ReadPublishedTypeCollection(ctx, ArchiveQuery{
		SiteID: contractSite, HostID: contractHost, Locale: "en", Limit: 10,
		ChoiceFilters: map[string]string{"theme_tag": "beta"},
	}, "contract", "visapi")
	if err != nil || len(themeCol.Items) != 1 || len(themeCol.Choices) != 2 {
		t.Fatalf("theme collection failed: err=%v items=%d choices=%d", err, len(themeCol.Items), len(themeCol.Choices))
	}
	apiCol, err := store.ReadPublishedTypeCollection(ctx, ArchiveQuery{
		SiteID: contractSite, HostID: contractHost, Locale: "en", Limit: 10, PublicAPIOnly: true,
	}, "contract", "visapi")
	if err != nil || len(apiCol.Choices) != 1 || apiCol.Choices[0].Key != "api_tag" {
		t.Fatalf("PublicAPIOnly collection leaked theme_only choice: err=%v choices=%+v", err, apiCol.Choices)
	}
	if _, err := store.ReadPublishedTypeCollection(ctx, ArchiveQuery{
		SiteID: contractSite, HostID: contractHost, Locale: "en", Limit: 10, PublicAPIOnly: true,
		ChoiceFilters: map[string]string{"theme_tag": "beta"},
	}, "contract", "visapi"); err == nil {
		t.Fatal("PublicAPIOnly collection allowed filtering by theme_only choice")
	}
}

func testThemeQueriesContract(t *testing.T, store *Store) {
	ctx := t.Context()
	typeID := uuid.New()
	catID, seatsID, flagID, secretID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	def := TypeDefinition{
		SiteID: contractSite, TypeID: typeID, Namespace: "contract", Key: "workshop", Label: "Workshop",
		Fields: []FieldDefinition{
			{ID: catID, Key: "track", Kind: "text", Filterable: true, Public: true, Visibility: FieldVisibilityThemeOnly},
			{ID: seatsID, Key: "seats", Kind: "integer", Filterable: true, Public: true, Visibility: FieldVisibilityPublicAPI},
			{ID: flagID, Key: "featured", Kind: "boolean", Filterable: true, Public: true, Visibility: FieldVisibilityThemeOnly},
			{ID: secretID, Key: "internal_code", Kind: "text", Filterable: true},
		},
	}
	if err := store.ProvisionType(ctx, def); err != nil {
		t.Fatal(err)
	}
	makeItem := func(slug, title, track, secret string, seats int64, featured bool, visibility string) uuid.UUID {
		t.Helper()
		id := uuid.New()
		draft, err := store.CreateDraft(ctx, CreateDraftInput{
			SiteID: contractSite, TypeID: typeID, ContentID: id,
			OwnerID: contractActor, EditorID: contractActor, Locale: "en",
			Title: title, Slug: slug, Body: json.RawMessage(`[]`),
			Values: []FieldValue{
				{ID: uuid.New(), FieldID: catID, Ordinal: 0, State: "scalar", Kind: "text", Text: &track},
				{ID: uuid.New(), FieldID: seatsID, Ordinal: 1, State: "scalar", Kind: "integer", Integer: &seats},
				{ID: uuid.New(), FieldID: flagID, Ordinal: 2, State: "scalar", Kind: "boolean", Boolean: &featured},
				{ID: uuid.New(), FieldID: secretID, Ordinal: 3, State: "scalar", Kind: "text", Text: &secret},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if visibility != "" {
			if _, err := store.Publish(ctx, PublishInput{
				PublicationChange: PublicationChange{SiteID: contractSite, ContentID: id, ActorID: contractActor, ExpectedVersion: draft.Version},
				HostID:            contractHost, Revision: draft.Revision, Path: "/en/" + slug, Visibility: visibility,
			}); err != nil {
				t.Fatal(err)
			}
		}
		return id
	}

	pubA := makeItem("ws-go", "Go Workshop", "backend", "sec-a", 20, true, "public")
	_ = makeItem("ws-ui", "UI Workshop", "frontend", "sec-b", 12, false, "public")
	privID := makeItem("ws-priv", "Private Workshop", "backend", "sec-c", 20, true, "private")
	draftID := makeItem("ws-draft", "Draft Workshop", "backend", "sec-d", 20, true, "")

	// Total count includes only the two public workshops.
	total, err := store.CountThemePublishedType(ctx, ThemeTypeQuery{
		SiteID: contractSite, HostID: contractHost, Namespace: "contract", TypeKey: "workshop", Locale: "en",
	})
	if err != nil || total != 2 {
		t.Fatalf("CountThemePublishedType total=%d err=%v, want 2", total, err)
	}

	// Filtered list and count over theme_only + integer + boolean fields.
	filteredCount, err := store.CountThemePublishedType(ctx, ThemeTypeQuery{
		SiteID: contractSite, HostID: contractHost, Namespace: "contract", TypeKey: "workshop", Locale: "en",
		Filters: map[string]string{"track": "backend", "seats": "20", "featured": "true"},
	})
	if err != nil || filteredCount != 1 {
		t.Fatalf("filtered count=%d err=%v, want 1", filteredCount, err)
	}
	listed, err := store.ListThemePublishedType(ctx, ThemeTypeQuery{
		SiteID: contractSite, HostID: contractHost, Namespace: "contract", TypeKey: "workshop", Locale: "en",
		Filters: map[string]string{"track": "backend"},
	})
	if err != nil || len(listed) != 1 || listed[0].ContentID != pubA || listed[0].PublishedCard == nil {
		t.Fatalf("ListThemePublishedType unexpected: len=%d err=%v", len(listed), err)
	}
	if listed[0].Fields["track"] == nil || listed[0].Fields["track"].Value != "backend" || !listed[0].Fields["track"].ThemeOnly {
		t.Fatalf("theme_only field missing or mis-flagged on card: %+v", listed[0].Fields)
	}
	if listed[0].Fields["internal_code"] != nil {
		t.Fatal("private field leaked into theme query card")
	}

	// Filtering by a private field is refused.
	if _, err := store.CountThemePublishedType(ctx, ThemeTypeQuery{
		SiteID: contractSite, HostID: contractHost, Namespace: "contract", TypeKey: "workshop", Locale: "en",
		Filters: map[string]string{"internal_code": "sec-a"},
	}); err == nil {
		t.Fatal("CountThemePublishedType allowed filtering by a private field")
	}

	// LookupPublishedCardByPath & LookupPublishedCardByID resolve public items and hide private/draft ones.
	byPath, err := store.LookupPublishedCardByPath(ctx, contractSite, contractHost, "/en/ws-go")
	if err != nil || byPath.ContentID != pubA || byPath.Fields["track"].Value != "backend" {
		t.Fatalf("LookupPublishedCardByPath failed: %+v err=%v", byPath, err)
	}
	byID, err := store.LookupPublishedCardByID(ctx, contractSite, contractHost, pubA)
	if err != nil || byID.Path != "/en/ws-go" || byID.Fields["seats"].Value != int64(20) {
		t.Fatalf("LookupPublishedCardByID failed: %+v err=%v", byID, err)
	}
	for _, hidden := range []uuid.UUID{privID, draftID} {
		if _, err := store.LookupPublishedCardByID(ctx, contractSite, contractHost, hidden); err == nil {
			t.Fatalf("LookupPublishedCardByID exposed non-public item %s", hidden)
		}
	}
	if _, err := store.LookupPublishedCardByPath(ctx, contractSite, contractHost, "/en/ws-priv"); err == nil {
		t.Fatal("LookupPublishedCardByPath exposed private item")
	}
}
