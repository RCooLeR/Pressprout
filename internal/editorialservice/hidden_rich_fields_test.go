package editorialservice

import (
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestHiddenRichTextFields(t *testing.T) {
	pubRich := uuid.New()
	privRich := uuid.New()
	pubPlain := uuid.New()
	privContainer := uuid.New()
	nestedRich := uuid.New()

	defs := []storage.FieldDefinition{
		{ID: pubRich, Key: "intro", Label: "Introduction", Kind: "text", TextEditor: "html_source", Public: true},
		{ID: privRich, Key: "notes", Label: "Internal notes", Kind: "text", TextEditor: "html_source", Public: false},
		{ID: pubPlain, Key: "plain", Label: "Plain", Kind: "text", Public: true},
		{ID: privContainer, Key: "internal_box", Kind: "container", Layout: "group", Public: false},
		{ID: nestedRich, ParentID: privContainer, Key: "box_rich", Label: "Box rich", Kind: "text", TextEditor: "html_source", Public: true},
	}

	strPtr := func(s string) *string { return &s }
	boxID, rowID := uuid.New(), uuid.New()
	groupLayout := "group"
	pubValID := uuid.New()

	values := []storage.FieldValue{
		{ID: pubValID, FieldID: pubRich, Ordinal: 0, State: "scalar", Kind: "text", Text: strPtr(`<p class="bad">Hidden</p>`)},
		{ID: uuid.New(), FieldID: privRich, Ordinal: 1, State: "scalar", Kind: "text", Text: strPtr(`<p class="bad">Private</p>`)},
		{ID: uuid.New(), FieldID: pubPlain, Ordinal: 2, State: "scalar", Kind: "text", Text: strPtr(`<p class="bad">Plain</p>`)},
		{ID: boxID, FieldID: privContainer, RowID: &rowID, Ordinal: 3, State: "container", Kind: "container", Layout: &groupLayout},
		{ID: uuid.New(), FieldID: nestedRich, ParentID: &boxID, Ordinal: 0, State: "scalar", Kind: "text", Text: strPtr(`<p class="bad">Inside private container</p>`)},
	}

	hidden := HiddenRichTextFields(defs, defs, values)
	if len(hidden) != 1 || hidden[0].ValueID != pubValID || hidden[0].FieldKey != "intro" || hidden[0].Label != "Introduction" {
		t.Fatalf("unexpected hidden fields: %+v", hidden)
	}

	// Heading with valid id renders publicly -> not hidden.
	values[0].Text = strPtr(`<h3 id="details">Details</h3><p>Visible</p>`)
	if got := HiddenRichTextFields(defs, defs, values); len(got) != 0 {
		t.Fatalf("valid heading id reported as hidden: %+v", got)
	}

	// Empty or whitespace-only field -> not hidden.
	values[0].Text = strPtr("   \n\t ")
	if got := HiddenRichTextFields(defs, defs, values); len(got) != 0 {
		t.Fatalf("empty field reported as hidden: %+v", got)
	}

	// Public in only one of retained/active schema -> not hidden (not public on live pages).
	values[0].Text = strPtr(`<p class="bad">Hidden</p>`)
	retainedPrivate := append([]storage.FieldDefinition(nil), defs...)
	retainedPrivate[0].Public = false
	if got := HiddenRichTextFields(retainedPrivate, defs, values); len(got) != 0 {
		t.Fatalf("field private in retained schema reported as hidden: %+v", got)
	}
	if got := HiddenRichTextFields(defs, retainedPrivate, values); len(got) != 0 {
		t.Fatalf("field private in active schema reported as hidden: %+v", got)
	}
}
