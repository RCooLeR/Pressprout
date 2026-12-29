package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestCloneFieldValuesAndBodyRemapsIDs(t *testing.T) {
	parentOld := uuid.New()
	childOld := uuid.New()
	rowOld := uuid.New()
	fieldParent := uuid.New()
	fieldChild := uuid.New()
	text := "Hello"
	src := []storage.FieldValue{
		{ID: parentOld, FieldID: fieldParent, RowID: &rowOld, State: "container", Kind: "container"},
		{ID: childOld, FieldID: fieldChild, ParentID: &parentOld, State: "value", Kind: "text", Text: &text},
	}
	cloned, rowMap := cloneFieldValues(src)
	if len(cloned) != 2 {
		t.Fatalf("len = %d, want 2", len(cloned))
	}
	if cloned[0].ID == parentOld || cloned[1].ID == childOld {
		t.Fatal("value IDs must be regenerated")
	}
	if cloned[1].ParentID == nil || *cloned[1].ParentID != cloned[0].ID {
		t.Fatalf("child ParentID = %v, want %v", cloned[1].ParentID, cloned[0].ID)
	}
	if cloned[0].RowID == nil || *cloned[0].RowID == rowOld {
		t.Fatal("row ID must be regenerated")
	}

	blockOld := uuid.NewString()
	rawBody := json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[{"id":"` + blockOld + `","type":"paragraph","text":"hi"},{"id":"` + uuid.NewString() + `","type":"field-row","row_id":"` + rowOld.String() + `"}],"design":{"` + blockOld + `":{"align":"wide"},"` + rowOld.String() + `":{"tone":"muted"}}}`)
	outBody := cloneArticleBody(rawBody, rowMap)
	var doc map[string]any
	if err := json.Unmarshal(outBody, &doc); err != nil {
		t.Fatal(err)
	}
	blocks := doc["blocks"].([]any)
	b0 := blocks[0].(map[string]any)
	b1 := blocks[1].(map[string]any)
	if b0["id"].(string) == blockOld {
		t.Fatal("block ID must be regenerated")
	}
	if b1["row_id"].(string) != cloned[0].RowID.String() {
		t.Fatalf("field-row row_id = %v, want %s", b1["row_id"], cloned[0].RowID.String())
	}
	design := doc["design"].(map[string]any)
	if _, ok := design[b0["id"].(string)]; !ok {
		t.Fatalf("design map missing remapped block ID %s: %v", b0["id"], design)
	}
	if _, ok := design[cloned[0].RowID.String()]; !ok {
		t.Fatalf("design map missing remapped row ID %s: %v", cloned[0].RowID.String(), design)
	}
}

func TestAppendBoundedUTF8(t *testing.T) {
	got := appendBoundedUTF8("Привіт", " (Copy)", 12)
	if len(got) > 12 {
		t.Fatalf("len(%q) = %d > 12", got, len(got))
	}
	if got := appendBoundedUTF8("Short", " (Copy)", 1024); got != "Short (Copy)" {
		t.Fatalf("got %q", got)
	}
}

func TestDuplicateArticleRejectsUnscopedPrincipal(t *testing.T) {
	a := &API{siteID: uuid.New()}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/content/"+uuid.NewString()+"/duplicate", nil)
	r.SetPathValue("id", uuid.Nil.String())
	a.duplicateArticle(w, r, access.Principal{})
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
}
