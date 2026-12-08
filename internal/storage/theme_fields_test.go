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
}
