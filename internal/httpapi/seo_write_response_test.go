package httpapi

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSEOWriteUnknownResponseWithholdsReceipt(t *testing.T) {
	w := httptest.NewRecorder()
	w.Header().Set("ETag", `"12"`)
	seoWriteUnknown(w)
	if w.Code != 503 || w.Header().Get("ETag") != "" || !strings.Contains(w.Body.String(), "outcome-unknown") || strings.Contains(w.Body.String(), `"data"`) {
		t.Fatal("uncertain SEO outcome exposed a receipt")
	}
}
