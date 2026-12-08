package seoreadservice

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestSettingsOutputBoundCoversNativeLimits(t *testing.T) {
	settings := content.SiteSEO{Types: map[string]content.TypeSEO{}}
	for i := range 256 {
		settings.Types[fmt.Sprintf("type-%03d", i)] = content.TypeSEO{TitlePattern: "{title}" + strings.Repeat("<", 249), Description: strings.Repeat("<", 512)}
	}
	if err := settings.Validate(); err != nil {
		t.Fatal(err)
	}
	var request bytes.Buffer
	encoder := json.NewEncoder(&request)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(settings); err != nil {
		t.Fatal(err)
	}
	if request.Len() > 512<<10 {
		t.Fatal("fixture exceeds native settings request bound", request.Len())
	}
	result := struct {
		Data storage.SiteSEOSettings `json:"data"`
		ETag string                  `json:"etag"`
	}{storage.SiteSEOSettings{Version: 1, Settings: settings}, `"1"`}
	response, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if len(response) <= 512<<10 || len(response) > SettingsLimit {
		t.Fatal("valid settings escaped output does not fit expanded bound", len(response))
	}
	t.Logf("native request %d bytes; complete escaped MCP result %d bytes", request.Len(), len(response))
}
