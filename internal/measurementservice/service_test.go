package measurementservice

import (
	"context"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"testing"
)

func TestMeasurementThemeSlots(t *testing.T) {
	for _, entry := range []struct{ text, want string }{{"{{.Consent}}", "present"}, {"{{.Measurement}}", "present"}, {"Article", "missing"}} {
		theme, err := rendering.LoadLocalizedTheme(map[string]string{"single.html": entry.text}, nil, nil, "", nil, rendering.ThemeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		service := Service{CurrentTheme: func(context.Context) (*rendering.Renderer, error) { return theme, nil }}
		if got := service.settings(t.Context(), storage.MeasurementSetting{}).DefaultArticleSlot; got != entry.want {
			t.Fatalf("%s: got %s", entry.text, got)
		}
	}
}
