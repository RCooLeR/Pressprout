package importer

import (
	"bytes"
	"errors"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func acfColorUnsupported(field ACFField) string {
	if !disabledACFChoiceFlag(field.EnableOpacity) {
		return "transparency_enabled_or_unknown"
	}
	switch string(bytes.TrimSpace(field.ReturnFormat)) {
	case "", "null", `""`, `"string"`:
	default:
		return "unsupported_return_format"
	}
	switch string(bytes.TrimSpace(field.ShowColorWheel)) {
	case "", "null", "true", "1", `"1"`:
	default:
		return "nonstandard_color_wheel"
	}
	return ""
}

func acfColorHasPalette(field ACFField) bool {
	return !disabledACFChoiceFlag(field.CustomPaletteSource) || !disabledACFChoiceFlag(field.PaletteColors)
}

func validateACFColor(source ACFField, value string) error {
	if source.Type == "color_picker" && value != "" && !storage.ValidHexColor(value) {
		return errors.New("expected an opaque six-digit hex color")
	}
	return nil
}
