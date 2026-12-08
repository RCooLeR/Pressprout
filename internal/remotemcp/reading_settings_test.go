package remotemcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/readingservice"
)

func TestReadingToolArguments(t *testing.T) {
	valid := `{"if_match":"\"0\"","default_locale":"en","locales":[{"locale":"en","posts_page_id":null}]}`
	if _, _, err := parseReadingInput("setReadingSettings", []byte(valid)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := parseReadingInput("getReadingSettings", []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{`null`, `{}`, `{"if_match":"\"0\"","default_locale":"en","locales":[{"locale":"en","admin_email":""}]}`, `{"if_match":"\"0\"","default_locale":"en","locales":[{"locale":"en","site_title":null}]}`, strings.TrimSuffix(valid, "}") + `,"host_id":"other"}`, strings.TrimSuffix(valid, "}") + `,"admin_email":null}`, strings.TrimSuffix(valid, "}") + `,"admin_email":""}`, strings.TrimSuffix(valid, "}") + `,"site_id":"other"}`, strings.TrimSuffix(valid, "}") + `,"feed_items":101}`, strings.TrimSuffix(valid, "}") + `,"feed_content":"invalid"}`, strings.TrimSuffix(valid, "}") + `,"default_locale":"uk"}`, strings.Repeat(" ", readingservice.BodyLimit) + valid} {
		if _, _, err := parseReadingInput("setReadingSettings", []byte(raw)); err == nil {
			t.Fatal("invalid delegated Reading arguments accepted")
		}
	}
	if _, _, err := parseReadingInput("getReadingSettings", []byte(`{"host_id":"other"}`)); err == nil {
		t.Fatal("read accepted caller host")
	}
	payload := map[string]any{"if_match": `"0"`, "default_locale": "en"}
	locales := make([]map[string]any, 32)
	for i := range locales {
		locales[i] = map[string]any{"locale": "en", "site_title": strings.Repeat("🌱", 120), "tagline": strings.Repeat("🌱", 280)}
	}
	payload["locales"] = locales
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	raw = []byte(strings.ReplaceAll(string(raw), "🌱", `\ud83c\udf31`))
	if len(raw) <= 64<<10 || len(raw) > readingservice.BodyLimit {
		t.Fatal("large Reading fixture does not cross old transport ceiling")
	}
	if _, _, err := parseReadingInput("setReadingSettings", raw); err != nil {
		t.Fatal("native-size Reading arguments rejected", err)
	}
	fields, _ := readingInputFields("setReadingSettings")
	for _, name := range []string{"site_id", "host_id", "admin_email"} {
		if _, ok := fields[name]; ok {
			t.Fatal("Reading tool offers caller identity or email")
		}
	}
	if _, _, err := parseAnalyticsInput("getAnalyticsSummary", []byte(strings.Repeat(" ", 64<<10)+`{}`)); err == nil {
		t.Fatal("analytics parser adopted Reading size limit")
	}
}
