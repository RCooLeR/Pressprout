package content

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestFieldRowBlockSelection(t *testing.T) {
	block, field, row, neighbor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	marker := fmt.Sprintf(`,"field_row_blocks":[%q]`, block.String())
	envelope := fmt.Sprintf(`{"id":%q,"type":"core.field-row","version":1,"attrs":{"field_id":%q,"row_id":%q}}`, block.String(), field.String(), row.String())
	paragraph := fmt.Sprintf(`{"id":%q,"type":"core.paragraph","version":1,"attrs":{"text":"Retained neighbor"}}`, neighbor.String())
	body := func(selection, candidate string) []byte {
		return fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[%s,%s]%s}`, candidate, paragraph, selection)
	}
	native, _, err := ParseBlocks(body(marker, envelope))
	if err != nil || len(native) != 2 || native[0].FieldRow == nil || *native[0].FieldRow != (FieldRowBinding{FieldID: field, RowID: row}) {
		t.Fatalf("selected field-row binding = %+v, %v", native, err)
	}
	for _, modified := range []string{envelope, strings.Replace(envelope, `"version":1`, `"version":7`, 1),
		strings.Replace(envelope, `"row_id":`, `"raw_html":`, 1)} {
		retained, _, err := ParseBlocks(body("", modified))
		if err != nil || len(retained) != 1 || retained[0].Text != "Retained neighbor" {
			t.Fatalf("unselected opaque field-row hid its neighbor or was interpreted: %+v, %v", retained, err)
		}
	}
	for _, invalid := range [][]byte{
		body(marker, strings.Replace(envelope, `"version":1`, `"version":7`, 1)),
		body(marker, strings.Replace(envelope, `"row_id":`, `"raw_html":`, 1)),
		body(marker+marker, envelope),
		body(strings.Replace(marker, block.String(), uuid.NewString(), 1), envelope),
		body(strings.Replace(marker, "field_row_blocks", "FIELD_ROW_BLOCKS", 1), envelope),
	} {
		if _, _, err := ParseBlocks(invalid); err == nil {
			t.Fatalf("accepted invalid selected field row %s", invalid)
		}
		visible := PublicBlocks(invalid)
		if len(visible) != 1 || visible[0].Text != "Retained neighbor" {
			t.Fatalf("historic unreadable field-row should only omit itself: %+v", visible)
		}
	}
}

func TestFieldRowStaysBoundToOwningBodyWhenExpandingSections(t *testing.T) {
	id, field, occurrence, pinID, section := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.New()
	raw := fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"field_row_blocks":[%q],"blocks":[
		{"id":%q,"type":"core.field-row","version":1,"attrs":{"field_id":%q,"row_id":%q}},
		{"id":%q,"type":"core.section","version":1,"attrs":{"section_id":%q,"revision":1}}]}`, id, id, field, occurrence, pinID, section.String())
	fragment := fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[{"id":%q,"type":"core.paragraph","version":1,"attrs":{"text":"Shared fragment"}}]}`, uuid.NewString())
	resolve := func(SectionPin) (json.RawMessage, error) { return fragment, nil }
	expanded, err := ExpandSections(raw, uuid.New(), uuid.Nil, resolve)
	if err != nil {
		t.Fatal(err)
	}
	visible := PublicBlocks(expanded)
	if len(visible) != 2 || visible[0].ID != id || visible[0].FieldRow == nil ||
		visible[0].FieldRow.RowID.String() != occurrence || visible[1].Text != "Shared fragment" {
		t.Fatalf("section expansion broke the owning article binding: %+v", visible)
	}
	if err := ValidateSectionBody(raw); err == nil {
		t.Fatal("sections accepted a binding from their own source revision")
	}
}
