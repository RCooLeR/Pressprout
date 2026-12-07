package content

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
)

const (
	backgroundBlock   = "00000000-0000-4000-8000-000000000001"
	backgroundRow     = "00000000-0000-4000-8000-000000000002"
	backgroundVersion = "019ac000-0000-7000-8000-000000000078"
)

func backgroundDocument(design string) json.RawMessage {
	return json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[
		{"id":"` + backgroundBlock + `","type":"core.paragraph","version":1,"attrs":{"text":"Intro"}}],"design":` + design + `}`)
}

func TestDesignBackgroundsAndPresets(t *testing.T) {
	valid := []string{
		`{"preset":"dark"}`,
		`{"background":{"gradient":"sunrise"}}`,
		`{"background":{"image":{"version_id":"` + backgroundVersion + `"}}}`,
		`{"background":{"color":"forest","image":{"version_id":"` + backgroundVersion + `","size":"contain","position":"bottom-right","overlay":"ink","opacity":60}}}`,
		`{"background":{"image":{"version_id":"` + backgroundVersion + `","overlay":"ink"}}}`,
	}
	for _, entry := range valid {
		if _, _, err := ParseBlocks(backgroundDocument(`{"` + backgroundRow + `":` + entry + `}`)); err != nil {
			t.Errorf("refused %s: %v", entry, err)
		}
	}
	invalid := []string{
		`{"preset":"Dark"}`,
		`{"background":{}}`,
		`{"background":{"image":{"version_id":"00000000-0000-0000-0000-000000000000"}}}`,
		`{"background":{"image":{"version_id":"` + backgroundVersion + `","size":"stretch"}}}`,
		`{"background":{"image":{"version_id":"` + backgroundVersion + `","position":"middle"}}}`,
		`{"background":{"image":{"version_id":"` + backgroundVersion + `","opacity":60}}}`,
		`{"background":{"image":{"version_id":"` + backgroundVersion + `","overlay":"ink","opacity":55}}}`,
		`{"background":{"image":{"version_id":"` + backgroundVersion + `","url":"/x.jpg"}}}`,
	}
	for _, entry := range invalid {
		if _, _, err := ParseBlocks(backgroundDocument(`{"` + backgroundRow + `":` + entry + `}`)); err == nil {
			t.Errorf("accepted %s", entry)
		}
	}
	if ValidatePreset(Design{Anchor: "top"}) == nil || ValidatePreset(Design{Preset: "dark"}) == nil ||
		ValidatePreset(Design{Background: &Background{Image: &BackgroundImage{VersionID: uuid.MustParse(backgroundVersion)}}}) == nil ||
		ValidatePreset(Design{Width: "wide"}) != nil {
		t.Fatal("preset validation")
	}
}

func TestMergeDesignPutsTheEditorsSettingsOverAPreset(t *testing.T) {
	preset := Design{Background: &Background{Color: "ink", Gradient: "sunrise"}, Text: &TextStyle{Color: "paper", Size: "l"},
		Elements: map[string]TextStyle{"title": {Color: "mint", Weight: 700}, "lead": {Size: "s"}}, Padding: &Sides{Top: "l", Bottom: "m"},
		Width: "wide", Mobile: &DesignOverrides{Padding: &Sides{Top: "s"}}}
	image := &BackgroundImage{VersionID: uuid.MustParse(backgroundVersion)}
	own := Design{Preset: "dark", Background: &Background{Color: "forest", Image: image}, Text: &TextStyle{Size: "xl"},
		Elements: map[string]TextStyle{"title": {Size: "2xl"}}, Padding: &Sides{Top: "xl"}, Anchor: "adopt",
		Mobile: &DesignOverrides{Padding: &Sides{Bottom: "none"}}}
	merged := MergeDesign(preset, own)
	if merged.Background.Color != "forest" || merged.Background.Gradient != "sunrise" || merged.Background.Image != image ||
		*merged.Text != (TextStyle{Color: "paper", Size: "xl"}) || merged.Elements["title"] != (TextStyle{Color: "mint", Size: "2xl", Weight: 700}) ||
		merged.Elements["lead"].Size != "s" || *merged.Padding != (Sides{Top: "xl", Bottom: "m"}) || merged.Width != "wide" ||
		merged.Anchor != "adopt" || merged.Preset != "dark" || *merged.Mobile.Padding != (Sides{Top: "s", Bottom: "none"}) {
		t.Fatalf("merged: %+v", merged)
	}
	if preset.Elements["title"].Size != "" || preset.Padding.Top != "l" {
		t.Fatal("merging changed the preset")
	}
}

func TestDesignImagesMoveAndChange(t *testing.T) {
	other := uuid.MustParse("019ac000-0000-7000-8000-000000000099")
	body := backgroundDocument(`{"` + backgroundRow + `":{"background":{"image":{"version_id":"` + backgroundVersion + `","overlay":"ink","opacity":40}},"anchor":"adopt"},
		"` + backgroundBlock + `":{"padding":{"top":"l"}}}`)
	images := DesignImages(ReadDesign(body))
	if len(images) != 1 || images[backgroundRow] != uuid.MustParse(backgroundVersion) {
		t.Fatalf("images: %v", images)
	}
	moved, changed, err := MapDesignImages(body, func(uuid.UUID) uuid.UUID { return other })
	if err != nil || !changed {
		t.Fatalf("map: %v %v", changed, err)
	}
	design := ReadDesign(moved)
	if image := design[backgroundRow].Background.Image; image.VersionID != other || image.Opacity != 40 || design[backgroundRow].Anchor != "adopt" ||
		design[backgroundBlock].Padding.Top != "l" {
		t.Fatalf("moved design: %+v", design)
	}
	if _, changed, _ := MapDesignImages(backgroundDocument(`{"`+backgroundBlock+`":{"padding":{"top":"l"}}}`), func(uuid.UUID) uuid.UUID { return other }); changed {
		t.Fatal("a body without images changed")
	}
	replaced, err := ReplaceDesignImage(body, backgroundRow, uuid.MustParse(backgroundVersion), other)
	if err != nil || DesignImages(ReadDesign(replaced))[backgroundRow] != other {
		t.Fatalf("replace: %v", err)
	}
	if _, err := ReplaceDesignImage(body, backgroundRow, other, uuid.MustParse(backgroundVersion)); err == nil || !strings.Contains(err.Error(), "no longer") {
		t.Fatalf("replacing a version the entry no longer shows: %v", err)
	}
}
