package importer

import "testing"

func TestWordPressReportPrioritizesReviewInTraversalOrder(t *testing.T) {
	report := Report{Outcomes: make(map[string]int)}
	for i := 1; i <= maxReportDetails+3; i++ {
		outcome := "created"
		switch i {
		case 10, maxReportDetails:
			outcome = "conflict"
		case maxReportDetails + 1, maxReportDetails + 3:
			outcome = "rejected"
		}
		report.record(ItemResult{ExternalID: int64(i), Outcome: outcome})
	}
	if len(report.Details) != maxReportDetails || report.OmittedDetails != 3 ||
		report.Outcomes["created"] != maxReportDetails-1 || report.Outcomes["conflict"] != 2 || report.Outcomes["rejected"] != 2 {
		t.Fatalf("wrong detail and outcome counts: %v, omitted %d", report.Outcomes, report.OmittedDetails)
	}
	for i, detail := range report.Details[:maxReportDetails-3] {
		if detail.ExternalID != int64(i+1) {
			t.Fatalf("early detail %d was replaced by %d", i+1, detail.ExternalID)
		}
	}
	for i, id := range []int64{maxReportDetails, maxReportDetails + 1, maxReportDetails + 3} {
		if got := report.Details[maxReportDetails-3+i].ExternalID; got != id {
			t.Fatalf("expected late review detail %d, got %d", id, got)
		}
	}
}

func TestWordPressReportRetainsEarliestReviewAtCap(t *testing.T) {
	report := Report{Outcomes: make(map[string]int)}
	for i := range maxReportDetails + 4 {
		outcome := "conflict"
		if i%2 == 1 {
			outcome = "rejected"
		}
		report.record(ItemResult{ExternalID: int64(i + 1), Outcome: outcome})
	}
	if len(report.Details) != maxReportDetails || report.OmittedDetails != 4 ||
		report.Outcomes["conflict"] != maxReportDetails/2+2 || report.Outcomes["rejected"] != maxReportDetails/2+2 {
		t.Fatalf("wrong review counts: %v, omitted %d", report.Outcomes, report.OmittedDetails)
	}
	for i, detail := range report.Details {
		if detail.ExternalID != int64(i+1) {
			t.Fatalf("early review detail %d was replaced by %d", i+1, detail.ExternalID)
		}
	}
}
