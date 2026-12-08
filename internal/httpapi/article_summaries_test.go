package httpapi

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
)

func TestArticleSummaryIDQuery(t *testing.T) {
	id := uuid.MustParse("3e644879-f038-4b80-a1fb-d0029ec58580")
	valid := "ids=" + id.String()
	ids, ok := parseSummaryIDs(valid + "%2C" + strings.ToUpper(id.String()))
	if !ok || !slices.Equal(ids, []uuid.UUID{id, id}) {
		t.Fatalf("did not decode valid UUIDs: %v", ids)
	}
	for _, query := range []string{
		"", "other=" + id.String(), "ids=", "ids=%zz", valid + ",", valid + ",%20" + id.String(),
		"ids=" + uuid.Nil.String(), "ids=" + strings.ReplaceAll(id.String(), "-", ""),
		valid + "&" + valid, valid + strings.Repeat(","+id.String(), 100),
	} {
		if _, ok := parseSummaryIDs(query); ok {
			t.Errorf("accepted malformed or over-limit ID list %q", query)
		}
	}
	if ids, ok := parseSummaryIDs(valid + strings.Repeat(","+id.String(), 99)); !ok || len(ids) != 100 {
		t.Fatalf("did not accept exactly 100 tokens: %v, %d", ok, len(ids))
	}
}

func TestArticleSummaryPermissionAndValidation(t *testing.T) {
	api := &API{}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/content/summaries?ids=broken", nil)
	denied := httptest.NewRecorder()
	api.articleSummaries(denied, req, access.Principal{SiteID: uuid.New(), UserID: uuid.New(), Role: "unknown"})
	if denied.Code != http.StatusForbidden {
		t.Fatalf("unauthorized request received %d", denied.Code)
	}
	invalid := httptest.NewRecorder()
	api.articleSummaries(invalid, req, access.Principal{SiteID: uuid.New(), UserID: uuid.New(), Role: access.Editor})
	if invalid.Code != http.StatusBadRequest || strings.Contains(invalid.Body.String(), "broken") {
		t.Fatalf("malformed request returned %d or reflected an invalid ID", invalid.Code)
	}
}
