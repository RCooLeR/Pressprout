package schemaservice

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestSummarizeCompactsSchemaAndPreservesValidationRules(t *testing.T) {
	siteID, typeID := uuid.New(), uuid.New()
	flexID, heroID, titleID, choiceID, ratingID, linkID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	conds, err := storage.NewFieldConditions([][]storage.FieldPredicate{{
		{Controller: titleID, Operator: storage.FieldNotEmpty},
	}})
	if err != nil {
		t.Fatal(err)
	}
	status := storage.TypeSchemaStatus{
		Version: 7,
		Definition: storage.TypeDefinition{
			SiteID:    siteID,
			TypeID:    typeID,
			Namespace: "editorial",
			Key:       "landing_page",
			Label:     "Landing Page",
			Groups: []storage.FieldGroup{
				{Key: "main", Title: "Main content", Description: "Primary landing page blocks", Position: "normal"},
			},
			Fields: []storage.FieldDefinition{
				{
					ID: flexID, Key: "sections", Label: "Sections", Kind: "container", Layout: "flexible",
					OneLayout: true, MinRows: 1, MaxRows: 20, Public: true, Group: "main",
					Instructions: "Add and reorder modular sections for this landing page.",
					Presentation: storage.FieldPresentation{ButtonLabel: "Add section", Width: 100},
				},
				{
					ID: heroID, ParentID: flexID, Key: "hero", Label: "Hero", Kind: "container", Layout: "hero",
					LayoutMinRows: 1, LayoutMaxRows: 2, Public: true,
					Presentation: storage.FieldPresentation{Thumbnail: "hero", Description: "Large top banner with headline and CTA.", RowLayout: "block", RowTitle: titleID},
				},
				{
					ID: titleID, ParentID: heroID, Key: "headline", Label: "Headline", Kind: "text",
					Required: true, MaxLength: 140, Public: true, TextEditor: "textarea",
					Instructions: "Short punchy headline shown above the fold.",
					Presentation: storage.FieldPresentation{Placeholder: "Enter headline...", Width: 80},
				},
				{
					ID: choiceID, ParentID: heroID, Key: "theme", Kind: "text", Public: true,
					Choices:    storage.FieldChoices(`[{"value":"light","label":"Light background"},{"value":"dark","label":"Dark background"}]`),
					Conditions: conds,
					Presentation: storage.FieldPresentation{
						Control: "button_group", Width: 50,
					},
				},
				{
					ID: ratingID, Key: "priority", Kind: "integer", Public: true,
					Presentation: storage.FieldPresentation{Control: "range", RangeMin: "1", RangeMax: "10", RangeStep: "1", Prepend: "#", Append: "pts"},
				},
				{
					ID: linkID, Key: "cta", Kind: "json", Public: true,
					Presentation: storage.FieldPresentation{Format: "link", Hidden: true},
				},
			},
		},
		Update: &storage.TypeSchemaUpdate{
			BaseVersion:   7,
			TargetVersion: 8,
			Phase:         "backfill",
			Definition: storage.TypeDefinition{
				SiteID: siteID, TypeID: typeID, Namespace: "editorial", Key: "landing_page", Label: "Landing Page",
				Fields: []storage.FieldDefinition{{ID: titleID, Key: "headline", Kind: "text"}},
			},
		},
	}

	summary := Summarize(status)
	if summary.Version != 7 || summary.Definition.TypeID != typeID || len(summary.Definition.Fields) != 6 {
		t.Fatalf("unexpected summary header: %+v", summary)
	}
	if len(summary.Definition.Groups) != 1 || summary.Definition.Groups[0].Key != "main" {
		t.Fatalf("unexpected groups: %+v", summary.Definition.Groups)
	}
	if summary.Update == nil || summary.Update.TargetVersion != 8 || summary.Update.Phase != "backfill" {
		t.Fatalf("unexpected update brief: %+v", summary.Update)
	}
	choiceField := summary.Definition.Fields[3]
	if !choiceField.HasConditions || len(choiceField.Choices) != 2 || choiceField.Choices[0] != "light" || choiceField.Choices[1] != "dark" || choiceField.Control != "" {
		t.Fatalf("unexpected choice summary: %+v", choiceField)
	}
	ratingField := summary.Definition.Fields[4]
	if ratingField.Control != "range" || ratingField.RangeMin != "1" || ratingField.RangeMax != "10" {
		t.Fatalf("unexpected range summary: %+v", ratingField)
	}
	linkField := summary.Definition.Fields[5]
	if linkField.Format != "link" || !linkField.Hidden {
		t.Fatalf("unexpected link summary: %+v", linkField)
	}

	fullBytes, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	summaryBytes, err := json.Marshal(summary)
	if err != nil {
		t.Fatal(err)
	}
	if len(summaryBytes) >= len(fullBytes) {
		t.Fatalf("summary (%d bytes) was not smaller than full schema (%d bytes)", len(summaryBytes), len(fullBytes))
	}
}
