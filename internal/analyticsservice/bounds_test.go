package analyticsservice

import (
	"bytes"
	"encoding/base64"
	json "encoding/json/v2"
	"errors"
	"github.com/google/uuid"
	"testing"
)

func TestEncodedTransferBudgetRefusesBeforeBufferGrowth(t *testing.T) {
	var buffer bytes.Buffer
	writer := boundedWriter{Writer: &buffer, Remaining: 16}
	err := json.MarshalWrite(&writer, map[string]string{"text": "<&>\"\\\n012345678901234567890"})
	if !errors.Is(err, ErrExportLimit) || buffer.Len() > 16 {
		t.Fatalf("encoded response exceeded budget: bytes=%d err=%v", buffer.Len(), err)
	}
	buffer.Reset()
	writer = boundedWriter{Writer: &buffer, Remaining: 16}
	if err := json.MarshalWrite(&writer, []int{1, 2, 3}); err != nil || buffer.String() != "[1,2,3]" {
		t.Fatal("bounded writer changed permitted JSON")
	}
}

func TestCSVSpreadsheetEscapingPreservesNativeCells(t *testing.T) {
	for _, value := range []string{"=1+1", "+SUM(A1)", "-1", "@formula", "\tformula", "\rformula"} {
		if csvText(value) != "'"+value {
			t.Fatal("spreadsheet formula cell was not escaped")
		}
	}
	for _, value := range []string{"", "plain", "comma,value", "quote\"value", "line\nvalue", "uk:Привіт"} {
		if csvText(value) != value {
			t.Fatal("ordinary cell changed")
		}
	}
}

func TestExportContinuationIsClosedAndSiteBound(t *testing.T) {
	site := uuid.New()
	raw, err := json.Marshal(exportCursor{1, site, "articles", "2026-11-01", "2026-11-30", 100})
	if err != nil {
		t.Fatal(err)
	}
	valid := base64.RawURLEncoding.EncodeToString(raw)
	if c, err := decodeExportCursor(valid, site, 1); err != nil || c.Offset != 100 {
		t.Fatal("valid continuation rejected")
	}
	if _, err := decodeExportCursor(valid, uuid.New(), 1); err == nil {
		t.Fatal("cross-site cursor accepted")
	}
	if _, err := decodeExportCursor(valid, site, 2); err == nil {
		t.Fatal("cursor silently crossed semantic version")
	}
	for _, raw := range []string{`null`, `{}`, `{"version":1,"site_id":"` + site.String() + `","report":"articles","from":null,"to":"2026-11-30","offset":100}`, `{"version":1,"site_id":"` + site.String() + `","report":"articles","from":"2026-11-01","to":"2026-11-30","offset":0}`, `{"version":1,"site_id":"` + site.String() + `","report":"articles","from":"2026-11-01","to":"2026-11-30","offset":1,"offset":2}`, `{"version":1,"site_id":"` + site.String() + `","report":"articles","from":"2026-11-01","to":"2026-11-30","offset":1,"actor":"other"}`} {
		if _, err := decodeExportCursor(base64.RawURLEncoding.EncodeToString([]byte(raw)), site, 1); err == nil {
			t.Fatal("malformed continuation accepted")
		}
	}
}
