package remotemcp

import (
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/editorialservice"
	"github.com/RCooLeR/Pressprout/internal/machineops"
)

func TestTranslationCreationToolArguments(t *testing.T) {
	valid := `{"content_id":"10000000-0000-4000-8000-000000000001","expected_version":2,"source_revision":1,"locale":"uk","body":[]}`
	if _, err := parseTranslationCreation([]byte(valid)); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{`null`, `[]`, `{"locale":"en","locale":"uk"}`, strings.Replace(valid, `"expected_version":2`, `"expected_version":null`, 1), strings.Replace(valid, `"source_revision":1`, `"source_revision":0`, 1), strings.Replace(valid, `"body":[]`, `"layout_key":"feature"`, 1), strings.Replace(valid, `"body":[]`, `"owner_id":"x"`, 1), strings.Replace(valid, `"body":[]`, `"admin_email":null`, 1), strings.Repeat(" ", editorialservice.CreateBodyLimit) + valid} {
		if _, err := parseTranslationCreation([]byte(raw)); err == nil {
			t.Fatal("invalid translation arguments accepted", raw[:min(len(raw), 128)])
		}
	}
	fields, required := translationCreationFields()
	if len(required) != 4 || fields["layout_key"] != nil || fields["type_id"] != nil || !strings.Contains(fields["source_revision"].(map[string]any)["description"].(string), "current draft") || !strings.Contains(fields["locale"].(map[string]any)["description"].(string), "Locale/article-restricted") {
		t.Fatal("write-only client cannot discover translation limits")
	}
	operations, err := machineops.New([]string{"createTranslation", "saveNavigationMenu"})
	if err != nil {
		t.Fatal(err)
	}
	if maxSiteRequest(operations) != editorialservice.CreateBodyLimit+(64<<10) {
		t.Fatal("translation lost native envelope ceiling")
	}
}
