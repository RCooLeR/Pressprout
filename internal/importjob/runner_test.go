package importjob

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestBoundedReportOmittedDetails(t *testing.T) {
	report := importer.Report{OmittedDetails: 1, Details: []importer.ItemResult{{Reason: strings.Repeat("x", storage.MaxImportReportBytes)}}}
	var stored importer.Report
	if err := json.Unmarshal(boundedReport(report), &stored); err != nil {
		t.Fatal(err)
	}
	if stored.Details == nil || len(stored.Details) != 0 || stored.OmittedDetails != 2 {
		t.Fatalf("unexpected reduced report: %+v", stored)
	}
}
