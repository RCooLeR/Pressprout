package content

import (
	"bytes"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
)

var errInvalidArticleSticky = errors.New("sticky: expected a native boolean")

// ArticleSticky reports the requested sticky setting of a native article.
// Legacy bodies and native bodies without the member default to false.
func ArticleSticky(body json.RawMessage) (bool, error) {
	// Older revisions ordinarily do not contain the member. Also allow an
	// escaped spelling without interpreting differently cased keys.
	if !bytes.Contains(body, []byte(`"sticky"`)) && !bytes.Contains(body, []byte(`\u`)) {
		return false, nil
	}
	var marker struct {
		Format string `json:"format"`
	}
	if json.Unmarshal(body, &marker) != nil || marker.Format != documentFormat {
		return false, nil
	}
	return nativeArticleSticky(body, false)
}

func nativeArticleSticky(body json.RawMessage, required bool) (bool, error) {
	var header struct {
		Format  string          `json:"format"`
		Version int             `json:"version"`
		Sticky  json.RawMessage `json:"sticky"`
	}
	if err := jsonv2.Unmarshal(body, &header); err != nil || header.Format != documentFormat || header.Version != 1 {
		return false, errInvalidArticleSticky
	}
	switch string(bytes.TrimSpace(header.Sticky)) {
	case "true":
		return true, nil
	case "false":
		return false, nil
	case "":
		if !required {
			return false, nil
		}
	}
	return false, errInvalidArticleSticky
}
