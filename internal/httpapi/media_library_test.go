package httpapi

import (
	"errors"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestMediaLibraryQuery(t *testing.T) {
	q, err := mediaLibraryQuery(url.Values{"view": {"files"}, "type": {"document"}, "month": {"2026-12"},
		"unattached": {"1"}, "prefix": {"plot_"}, "limit": {"40"}})
	if err != nil {
		t.Fatal(err)
	}
	if !q.Files || q.Type != "document" || !q.Unattached || q.Prefix != "plot_" || q.Limit != 41 ||
		!q.From.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) || !q.Until.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("query = %+v", q)
	}
	if q, err := mediaLibraryQuery(url.Values{}); err != nil || q.Files || q.Limit != 51 || !q.From.IsZero() {
		t.Fatalf("default query = %+v, %v", q, err)
	}
	for _, bad := range []url.Values{
		{"view": {"grid"}}, {"type": {"font"}}, {"month": {"2026-13"}}, {"month": {"2026-1"}},
		{"unattached": {"yes"}}, {"type": {"image", "video"}}, {"before": {"bad"}}, {"limit": {"101"}},
	} {
		if _, err := mediaLibraryQuery(bad); !errors.Is(err, storage.ErrInvalid) {
			t.Fatalf("query %v: %v", bad, err)
		}
	}
}

func TestMediaLibraryRequestsCheckAccessFirst(t *testing.T) {
	a := &API{siteID: uuid.New()}
	editor := access.Principal{SiteID: a.siteID, UserID: uuid.New(), Role: access.Editor, Locale: "uk"}
	path := "/api/v1/media/versions/" + uuid.NewString() + "/texts"
	for _, tc := range []struct {
		name, method, target string
		call                 authenticated
		role                 access.Principal
		want                 int
	}{
		{"months need an operator", "GET", "/", a.mediaFileMonths, editor, 403},
		{"delete needs an operator", "DELETE", "/", a.deleteMediaFile, editor, 403},
		{"saving texts needs an operator", "PUT", path + "?locale=uk", a.mediaTexts, editor, 403},
		{"reading texts needs draft access", "GET", path + "?locale=uk", a.mediaTexts, access.Principal{}, 403},
		{"reading texts needs one locale", "GET", path, a.mediaTexts, editor, 422},
		{"reading texts rejects two locales", "GET", path + "?locale=uk&locale=en", a.mediaTexts, editor, 422},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(tc.method, tc.target, nil)
		r.SetPathValue("id", uuid.NewString())
		tc.call(w, r, tc.role)
		if w.Code != tc.want {
			t.Fatalf("%s: got %d, want %d", tc.name, w.Code, tc.want)
		}
	}
}
