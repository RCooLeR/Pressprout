package httpapi

import (
	"encoding/json"
	"maps"
	"reflect"
	"testing"
)

// Agents get lists in a shorter form. These helpers undo it, so that a contract
// can still compare every member with what a session or a personal key gets.

// completeList writes the members of "every_item" back into each row.
func completeList(t *testing.T, raw []byte) []byte {
	t.Helper()
	var page map[string]json.RawMessage
	if json.Unmarshal(raw, &page) != nil || page["every_item"] == nil {
		return raw
	}
	var common map[string]json.RawMessage
	var items []map[string]json.RawMessage
	if err := json.Unmarshal(page["every_item"], &common); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(page["items"], &items); err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		maps.Copy(item, common)
	}
	delete(page, "every_item")
	var err error
	if page["items"], err = json.Marshal(items); err != nil {
		t.Fatal(err)
	}
	complete, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	return complete
}

// completeView asks for every member where an agent gets a compact view.
func completeView(operation string, arguments map[string]any) map[string]any {
	if operation != "listArticles" && operation != "typeSchema" {
		return arguments
	}
	complete := maps.Clone(arguments)
	complete["view"] = "full"
	return complete
}

func sameJSON(t *testing.T, a, b []byte) bool {
	t.Helper()
	var first, second any
	if err := json.Unmarshal(a, &first); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &second); err != nil {
		t.Fatal(err)
	}
	return reflect.DeepEqual(first, second)
}
