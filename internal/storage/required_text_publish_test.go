package storage

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestValidatePublicationValuesRequiredText(t *testing.T) {
	plainID := uuid.New()
	richID := uuid.New()
	choiceID := uuid.New()
	listID := uuid.New()
	listTextID := uuid.New()
	showGroupID := uuid.New()
	groupID := uuid.New()
	groupTextID := uuid.New()
	optGroupID := uuid.New()
	optGroupTextID := uuid.New()

	showCond, err := NewFieldConditions([][]FieldPredicate{{{showGroupID, FieldEqual, "1"}}})
	if err != nil {
		t.Fatal(err)
	}
	fields := []FieldDefinition{
		{ID: plainID, Key: "headline", Kind: "text", Required: true},
		{ID: richID, Key: "lead", Kind: "text", TextEditor: "html_source", Required: true},
		{ID: choiceID, Key: "badge", Kind: "text", Required: true, Choices: FieldChoices(`[{"value":"","label":"None"},{"value":"new","label":"New"}]`)},
		{ID: listID, Key: "items", Kind: "container", Layout: "repeater"},
		{ID: listTextID, ParentID: listID, Key: "label", Kind: "text", Required: true},
		{ID: showGroupID, Key: "show_extra", Kind: "boolean"},
		{
			ID: groupID, Key: "extra", Kind: "container", Layout: "group",
			Conditions: showCond,
		},
		{ID: groupTextID, ParentID: groupID, Key: "note", Kind: "text", Required: true},
		{ID: optGroupID, Key: "optional_group", Kind: "container", Layout: "group"},
		{ID: optGroupTextID, ParentID: optGroupID, Key: "address", Kind: "text", Required: true},
	}

	strPtr := func(s string) *string { return &s }
	boolPtr := func(b bool) *bool { return &b }
	base := func(plain, rich, choice string) []FieldValue {
		return []FieldValue{
			{ID: uuid.New(), FieldID: plainID, Kind: "text", State: "scalar", Ordinal: 0, Text: strPtr(plain)},
			{ID: uuid.New(), FieldID: richID, Kind: "text", State: "scalar", Ordinal: 1, Text: strPtr(rich)},
			{ID: uuid.New(), FieldID: choiceID, Kind: "text", State: "scalar", Ordinal: 2, Text: strPtr(choice)},
		}
	}

	// Valid baseline with empty explicit choice option and unused optional group.
	if err := validatePublicationValues(fields, base("Hello", "<p>Body</p>", "")); err != nil {
		t.Fatalf("valid baseline refused: %v", err)
	}
	// Rich text with only a picture counts as non-empty.
	if err := validatePublicationValues(fields, base("Hello", `<p><img src="/img.png" alt=""></p>`, "")); err != nil {
		t.Fatalf("rich text image refused: %v", err)
	}
	if err := validatePublicationValues(fields, base("Hello", `<figure><img data-version-id="1"></figure>`, "")); err != nil {
		t.Fatalf("rich text figure image refused: %v", err)
	}

	for _, tc := range []struct {
		name  string
		plain string
		rich  string
	}{
		{"empty_plain", "", "<p>Body</p>"},
		{"spaces_only_plain", "   \t\n ", "<p>Body</p>"},
		{"empty_rich", "Hello", ""},
		{"spaces_only_rich", "Hello", "   \t\n "},
		{"empty_paragraph", "Hello", "<p></p>"},
		{"spaces_in_paragraph", "Hello", "<p>   </p>"},
		{"nbsp_in_paragraph", "Hello", "<p>&nbsp; <br></p>"},
		{"comment_only_rich", "Hello", "<!-- empty -->"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vals := base(tc.plain, tc.rich, "")
			// Draft/read validation keeps accepting stored empty strings so existing items stay editable.
			if _, err := validateValues(fields, vals); err != nil {
				t.Fatalf("validateValues rejected %s: %v", tc.name, err)
			}
			if err := validatePublicationValues(fields, vals); !errors.Is(err, ErrInvalid) {
				t.Fatalf("validatePublicationValues(%s) = %v, want ErrInvalid", tc.name, err)
			}
		})
	}

	// Required text inside a repeater list row.
	rowID := uuid.New()
	rowRowID := uuid.New()
	repeaterLayout := "repeater"
	listVals := append(base("Hello", "<p>Body</p>", ""),
		FieldValue{ID: rowID, FieldID: listID, Kind: "container", State: "container", Ordinal: 3, RowID: &rowRowID, Layout: &repeaterLayout},
		FieldValue{ID: uuid.New(), FieldID: listTextID, ParentID: &rowID, Kind: "text", State: "scalar", Ordinal: 0, Text: strPtr("   ")},
	)
	if err := validatePublicationValues(fields, listVals); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty required text in list row = %v, want ErrInvalid", err)
	}
	listVals[len(listVals)-1].Text = strPtr("Item")
	if err := validatePublicationValues(fields, listVals); err != nil {
		t.Fatalf("populated list row refused: %v", err)
	}

	// Required empty text inside a conditional-off hidden group must pass; when shown it fails.
	groupValID := uuid.New()
	groupRowID := uuid.New()
	groupLayout := "group"
	hiddenGroupVals := append(base("Hello", "<p>Body</p>", ""),
		FieldValue{ID: uuid.New(), FieldID: showGroupID, Kind: "boolean", State: "scalar", Ordinal: 3, Boolean: boolPtr(false)},
		FieldValue{ID: groupValID, FieldID: groupID, Kind: "container", State: "container", Ordinal: 4, RowID: &groupRowID, Layout: &groupLayout},
		FieldValue{ID: uuid.New(), FieldID: groupTextID, ParentID: &groupValID, Kind: "text", State: "scalar", Ordinal: 0, Text: strPtr("")},
	)
	if err := validatePublicationValues(fields, hiddenGroupVals); err != nil {
		t.Fatalf("empty required text in hidden group refused: %v", err)
	}
	hiddenGroupVals[3].Boolean = boolPtr(true)
	if err := validatePublicationValues(fields, hiddenGroupVals); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty required text in visible group = %v, want ErrInvalid", err)
	}
}

func TestRequiredTextAndTitlePublishContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	site := uuid.New()
	host := uuid.New()
	typeID := uuid.New()
	actor, err := s.CreateSiteUser(ctx, site, "admin", "fixture-verifier", UserGrant{Role: "admin"}, true)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }

	plainID := uuid.New()
	richID := uuid.New()
	listID := uuid.New()
	listTextID := uuid.New()
	showGroupID := uuid.New()
	groupID := uuid.New()
	groupTextID := uuid.New()

	showCond, err := NewFieldConditions([][]FieldPredicate{{{showGroupID, FieldEqual, "1"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ProvisionType(ctx, TypeDefinition{
		SiteID: site, TypeID: typeID, Namespace: "contract", Key: "required-text", Label: "Required text",
		Fields: []FieldDefinition{
			{ID: plainID, Key: "headline", Kind: "text", Required: true},
			{ID: richID, Key: "lead", Kind: "text", TextEditor: "html_source", Required: true},
			{ID: listID, Key: "items", Kind: "container", Layout: "repeater"},
			{ID: listTextID, ParentID: listID, Key: "label", Kind: "text", Required: true},
			{ID: showGroupID, Key: "show_extra", Kind: "boolean"},
			{
				ID: groupID, Key: "extra", Kind: "container", Layout: "group",
				Conditions: showCond,
			},
			{ID: groupTextID, ParentID: groupID, Key: "note", Kind: "text", Required: true},
		},
	}); err != nil {
		t.Fatal(err)
	}

	strPtr := func(v string) *string { return &v }
	boolPtr := func(v bool) *bool { return &v }
	makeValues := func(plain, rich string, extra ...FieldValue) []FieldValue {
		vals := []FieldValue{
			{ID: uuid.New(), FieldID: plainID, Kind: "text", State: "scalar", Ordinal: 0, Text: strPtr(plain)},
			{ID: uuid.New(), FieldID: richID, Kind: "text", State: "scalar", Ordinal: 1, Text: strPtr(rich)},
		}
		return append(vals, extra...)
	}

	// Drafts with empty required text remain saveable so older items can still be edited elsewhere.
	snap, err := s.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, TypeID: typeID, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Initial", Slug: "initial", Body: json.RawMessage(`[]`),
		Values: makeValues("", "<p>Lead</p>"),
	})
	if err != nil {
		t.Fatalf("create draft with empty required text: %v", err)
	}
	// Editing an unrelated field (slug) on a draft holding an empty required text still works.
	snap, err = s.SaveDraft(ctx, SaveDraftInput{
		ContentID: snap.ContentID, TypeID: typeID, EditorID: actor, ExpectedVersion: snap.Version,
		Title: "Initial", Slug: "updated-slug", Body: json.RawMessage(`[]`), Values: snap.Values,
	})
	if err != nil {
		t.Fatalf("save unrelated edit on draft with empty required text: %v", err)
	}

	attemptPublishAndSchedule := func(name string, title string, vals []FieldValue, wantErr bool) {
		t.Helper()
		var err error
		snap, err = s.SaveDraft(ctx, SaveDraftInput{
			ContentID: snap.ContentID, TypeID: typeID, EditorID: actor, ExpectedVersion: snap.Version,
			Title: title, Slug: "initial", Body: json.RawMessage(`[]`), Values: vals,
		})
		if err != nil {
			t.Fatalf("%s save draft: %v", name, err)
		}
		pubIn := PublishInput{
			PublicationChange: PublicationChange{SiteID: site, ContentID: snap.ContentID, ActorID: actor, ExpectedVersion: snap.Version},
			HostID: host, Revision: snap.Revision, Path: "/en/initial", Visibility: "public",
		}
		_, err = s.Publish(ctx, pubIn)
		if wantErr {
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("%s direct publish = %v, want ErrInvalid", name, err)
			}
		} else if err != nil {
			t.Fatalf("%s direct publish failed: %v", name, err)
		} else {
			// Reload latest concurrency version after successful publish.
			st, err := s.ContentStatus(ctx, site, snap.ContentID)
			if err != nil {
				t.Fatalf("%s status: %v", name, err)
			}
			snap.Version = st.Version
		}
		if wantErr {
			schedGen, err := s.PublicationScheduleGeneration(ctx, site, snap.ContentID)
			if err != nil {
				t.Fatalf("%s schedule generation: %v", name, err)
			}
			_, err = s.SchedulePublication(ctx, ScheduleInput{
				PublishInput: PublishInput{
					PublicationChange: PublicationChange{SiteID: site, ContentID: snap.ContentID, ActorID: actor, ExpectedVersion: snap.Version},
					HostID: host, Revision: snap.Revision, Path: "/en/initial", Visibility: "public",
				},
				DueAt:              now.Add(time.Hour),
				Timezone:           "UTC",
				ExpectedGeneration: schedGen,
			})
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("%s schedule = %v, want ErrInvalid", name, err)
			}
		}
	}

	attemptPublishAndSchedule("empty_plain", "Title", makeValues("", "<p>Lead</p>"), true)
	attemptPublishAndSchedule("spaces_plain", "Title", makeValues("   ", "<p>Lead</p>"), true)
	attemptPublishAndSchedule("empty_paragraph_rich", "Title", makeValues("Headline", "<p></p>"), true)
	attemptPublishAndSchedule("empty_title", "", makeValues("Headline", "<p>Lead</p>"), true)
	attemptPublishAndSchedule("spaces_title", "   ", makeValues("Headline", "<p>Lead</p>"), true)

	// Empty required text inside a repeater row fails.
	rowID := uuid.New()
	rowRowID := uuid.New()
	repeaterLayout := "repeater"
	attemptPublishAndSchedule("empty_in_list", "Title", makeValues("Headline", "<p>Lead</p>",
		FieldValue{ID: rowID, FieldID: listID, Kind: "container", State: "container", Ordinal: 2, RowID: &rowRowID, Layout: &repeaterLayout},
		FieldValue{ID: uuid.New(), FieldID: listTextID, ParentID: &rowID, Kind: "text", State: "scalar", Ordinal: 0, Text: strPtr("")},
	), true)

	// Rich text with only an image + empty required text inside a hidden group must pass!
	groupValID := uuid.New()
	groupRowID := uuid.New()
	groupLayout := "group"
	validVals := makeValues("Headline", `<p><img src="/cover.png" alt=""></p>`,
		FieldValue{ID: uuid.New(), FieldID: showGroupID, Kind: "boolean", State: "scalar", Ordinal: 2, Boolean: boolPtr(false)},
		FieldValue{ID: groupValID, FieldID: groupID, Kind: "container", State: "container", Ordinal: 3, RowID: &groupRowID, Layout: &groupLayout},
		FieldValue{ID: uuid.New(), FieldID: groupTextID, ParentID: &groupValID, Kind: "text", State: "scalar", Ordinal: 0, Text: strPtr("")},
	)
	attemptPublishAndSchedule("image_rich_and_hidden_group", "Title", validVals, false)

	// Scheduled publication of a valid revision succeeds and runs cleanly when due.
	snap, err = s.SaveDraft(ctx, SaveDraftInput{
		ContentID: snap.ContentID, TypeID: typeID, EditorID: actor, ExpectedVersion: snap.Version,
		Title: "Scheduled title", Slug: "initial", Body: json.RawMessage(`[]`), Values: validVals,
	})
	if err != nil {
		t.Fatal(err)
	}
	st, err := s.ContentStatus(ctx, site, snap.ContentID)
	if err != nil {
		t.Fatal(err)
	}
	sched, err := s.SchedulePublication(ctx, ScheduleInput{
		PublishInput: PublishInput{
			PublicationChange: PublicationChange{SiteID: site, ContentID: snap.ContentID, ActorID: actor, ExpectedVersion: snap.Version},
			HostID: host, Revision: snap.Revision, Path: "/en/initial", Visibility: "public",
		},
		Action:                        "replace",
		ExpectedPublicRevision:        *st.PublishedRevision,
		ExpectedPublicationGeneration: st.Generation,
		DueAt:                         now.Add(time.Hour),
		Timezone:                      "UTC",
		ExpectedGeneration:            0,
	})
	if err != nil {
		t.Fatalf("schedule valid revision: %v", err)
	}
	now = now.Add(2 * time.Hour)
	ran, err := s.RunSchedule(ctx, site)
	if err != nil || ran.ID != sched.ID || ran.State != "completed" {
		t.Fatalf("run valid schedule: %+v, %v", ran, err)
	}
}
