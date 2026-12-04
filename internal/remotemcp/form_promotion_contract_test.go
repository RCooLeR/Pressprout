package remotemcp

import "testing"

func TestFormPromotionInputContract(t *testing.T) {
	valid := `{"form_key":"survey","submission_id":"11111111-1111-1111-1111-111111111111","title":"Draft","slug":"draft"}`
	if _, _, _, err := parseFormPromotion([]byte(valid)); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{`null`, `{}`, `{"form_key":"survey","submission_id":"11111111-1111-1111-1111-111111111111","title":null,"slug":"draft"}`, `{"form_key":"survey","submission_id":"11111111-1111-1111-1111-111111111111","title":"Draft","slug":"draft","values":{}}`, `{"form_key":"survey","submission_id":"bad","title":"Draft","slug":"draft"}`, `{"form_key":"survey","submission_id":"11111111-1111-1111-1111-111111111111","title":"Draft","title":"Other","slug":"draft"}`} {
		if _, _, _, err := parseFormPromotion([]byte(raw)); err == nil {
			t.Fatal("accepted ambiguous promotion input")
		}
	}
}
