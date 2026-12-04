package roleservice

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAuditFullEscapedPageFits(t *testing.T) {
	details := json.RawMessage(`{"label":"` + strings.Repeat("<", 4080) + `"}`)
	if len(details) > 4096 || !json.Valid(details) {
		t.Fatal("invalid bounded details fixture")
	}
	page := AuditPage{Items: make([]AuditEntry, 100)}
	for i := range page.Items {
		page.Items[i] = AuditEntry{Action: "role.updated", Details: details}
	}
	body, err := json.Marshal(page)
	if err != nil || len(body) <= 1<<20 || len(body) > AuditResponseLimit {
		t.Fatalf("escaped full page: %d %v", len(body), err)
	}
}
