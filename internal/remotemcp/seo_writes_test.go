package remotemcp

import (
	"reflect"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/content"
)

func TestSEOWriteMCPInputGrammar(t *testing.T) {
	id := "019ab080-0000-7000-8000-000000000003"
	for op, raw := range map[string]string{"saveEditorialSEO": `{"content_id":"` + id + `","if_match":"\"1\"","patch":{"title":"x"}}`, "setArticleSEOFocus": `{"content_id":"` + id + `","if_match":"\"0\"","phrases":[]}`, "setSiteSEOSettings": `{"if_match":"\"0\"","settings":{}}`} {
		if _, _, _, err := parseSEOWriteArguments(op, []byte(raw)); err != nil {
			t.Fatal("valid SEO mutation rejected", op, err)
		}
		for _, bad := range []string{`null`, `{}`, strings.Replace(raw, `"if_match":`, `"actor_id":"x","if_match":`, 1), strings.Replace(raw, `"if_match":`, `"admin_email":"x","if_match":`, 1), strings.Replace(raw, `"if_match":"\"`, `"if_match":"W/\"`, 1)} {
			if _, _, _, err := parseSEOWriteArguments(op, []byte(bad)); err == nil {
				t.Fatal("invalid SEO mutation accepted", op, bad)
			}
		}
	}
}

func TestSEOWriteSiteSettingsSchemaMatchesNativeShape(t *testing.T) {
	fields, required := seoWriteFields("setSiteSEOSettings")
	if len(required) != 2 || required[0] != "if_match" || required[1] != "settings" {
		t.Fatal("site replacement schema lost its native precondition")
	}
	schema := fields["settings"].(map[string]any)
	properties := schema["properties"].(map[string]any)
	if schema["additionalProperties"] != false {
		t.Fatal("site settings schema accepts unknown fields")
	}
	native := reflect.TypeFor[content.SiteSEO]()
	if len(properties) != native.NumField() {
		t.Fatal("site settings schema differs from native fields")
	}
	for i := range native.NumField() {
		name := strings.Split(native.Field(i).Tag.Get("json"), ",")[0]
		if _, ok := properties[name]; !ok {
			t.Fatal("native site setting missing from tool schema", name)
		}
	}
	for _, name := range []string{"admin_email", "site_id", "actor_id", "host_id", "password"} {
		if _, ok := properties[name]; ok {
			t.Fatal("private identity or configuration advertised")
		}
	}
	types := properties["types"].(map[string]any)
	if types["maxProperties"] != 256 {
		t.Fatal("native type limit lost")
	}
	entry := types["additionalProperties"].(map[string]any)
	typeFields := entry["properties"].(map[string]any)
	if len(typeFields) != reflect.TypeFor[content.TypeSEO]().NumField() || typeFields["description"].(map[string]any)["maxLength"] != 512 {
		t.Fatal("native per-type shape or limit lost")
	}
	services := properties["verification"].(map[string]any)["properties"].(map[string]any)
	if len(services) != len(content.VerificationServices) {
		t.Fatal("native verification services lost")
	}
	if properties["organization_same_as"].(map[string]any)["maxItems"] != 10 || properties["robots_txt"].(map[string]any)["maxLength"] != 8192 {
		t.Fatal("native collection or robots bounds lost")
	}
}
