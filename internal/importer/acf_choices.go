package importer

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func dynamicACFChoices(source ACFField) bool {
	return enabledFlag(source.Ajax) || enabledFlag(source.CreateOptions) || enabledFlag(source.AllowCustom)
}

func compileACFChoices(source ACFField) (storage.FieldChoices, error) {
	raw := bytes.TrimSpace(source.Choices)
	if dynamicACFChoices(source) || len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return "", nil
	}
	badChoices := errors.New("invalid static ACF choices: expected distinct tokens and text labels")
	decoder := json.NewDecoder(bytes.NewReader(raw))
	shape, err := decoder.Token()
	if err != nil || shape != json.Delim('{') && shape != json.Delim('[') {
		return "", badChoices
	}
	var options []storage.FieldChoice
	for decoder.More() {
		// PHP serializes sequential numeric keys as an array. In that shape
		// the index is the persisted token, regardless of the display label.
		value := strconv.Itoa(len(options))
		if shape == json.Delim('{') {
			key, err := decoder.Token()
			var ok bool
			value, ok = key.(string)
			if err != nil || !ok {
				return "", badChoices
			}
		}
		var label *string
		if err := decoder.Decode(&label); err != nil || label == nil {
			return "", badChoices
		}
		options = append(options, storage.FieldChoice{Value: value, Label: *label})
	}
	if _, err := decoder.Token(); err != nil {
		return "", badChoices
	}
	return storage.NewFieldChoices(options)
}
