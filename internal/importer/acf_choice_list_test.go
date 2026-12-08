package importer

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestACFChoiceListUsesWordPressStringTokens(t *testing.T) {
	options := map[string]bool{"0": true, "так": true}
	var value storage.FieldValue
	if err := acfChoiceList(&value, `a:2:{i:0;s:1:"0";i:1;s:6:"так";}`, options); err != nil {
		t.Fatal(err)
	}
	var tokens []string
	if err := json.Unmarshal(value.JSON, &tokens); err != nil || !slices.Equal(tokens, []string{"0", "так"}) {
		t.Fatal("lost choice order or raw token", err)
	}
	for _, raw := range []string{`a:1:{i:0;s:3:"так";}`, `a:2:{i:0;s:1:"0";i:1;s:1:"0";}`, `a:1:{i:0;i:0;}`, `a:1:{i:1;s:1:"0";}`, `a:1:{i:0;s:1:"1";}`} {
		if err := acfChoiceList(&value, raw, options); err == nil {
			t.Fatal("accepted invalid choice list")
		}
	}
	if err := acfChoiceList(&value, "", options); err != nil || string(value.JSON) != "[]" {
		t.Fatal("empty choice list was not retained")
	}
}
