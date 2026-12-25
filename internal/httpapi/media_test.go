package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/downloads"
)

func TestMediaSelectionRequests(t *testing.T) {
	a := &API{siteID: uuid.New()}
	editor := access.Principal{SiteID: a.siteID, UserID: uuid.New(), Role: access.Editor, Locale: "uk"}
	admin := access.Principal{SiteID: a.siteID, UserID: uuid.New(), Role: access.Admin}
	for _, tc := range []struct {
		query string
		call  authenticated
		role  access.Principal
		want  int
	}{
		{"?kind=image", a.mediaSelections, access.Principal{}, 403},
		{"?ids=bad", a.mediaSelectionSummaries, access.Principal{}, 403},
		{"?kind=file&kind=image", a.mediaSelections, editor, 422},
		{"?prefix=old&prefix=new", a.mediaSelections, editor, 422},
		{"?prefix=%zz", a.mediaSelections, editor, 422},
		{"?before=bad", a.mediaSelections, editor, 422},
		{"?ids=bad", a.mediaSelectionSummaries, editor, 400},
	} {
		w := httptest.NewRecorder()
		tc.call(w, httptest.NewRequest("GET", "/"+tc.query, nil), tc.role)
		if w.Code != tc.want {
			t.Fatalf("query %q: got %d, want %d", tc.query, w.Code, tc.want)
		}
	}
	for _, tc := range []struct {
		role access.Principal
		body string
		want int
	}{{editor, `{"editorial":true}`, 403}, {admin, `{}`, 422}, {admin, `{"editorial":null}`, 422}} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("PUT", "/", strings.NewReader(tc.body))
		r.SetPathValue("id", uuid.NewString())
		r.Header.Set("Content-Type", "application/json")
		a.setMediaEditorial(w, r, tc.role)
		if w.Code != tc.want {
			t.Fatalf("sharing state: got %d, want %d", w.Code, tc.want)
		}
	}
}

func TestMediaUploadValidation(t *testing.T) {
	a := &API{privateFilesDir: t.TempDir()}
	for _, input := range []struct {
		name   string
		media  string
		length int64
		want   int
	}{
		{"private.txt", "application/octet-stream", downloads.MaxFileBytes + 1, http.StatusRequestEntityTooLarge},
		{"..%2fprivate.txt", "application/octet-stream", 1, http.StatusUnprocessableEntity},
		{"private.txt", "multipart/form-data", 1, http.StatusUnsupportedMediaType},
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/media/files?name="+input.name, strings.NewReader("x"))
		req.Header.Set("Content-Type", input.media)
		req.ContentLength = input.length
		record := httptest.NewRecorder()
		a.uploadMedia(record, req, uuid.Nil, uuid.Nil)
		if record.Code != input.want {
			t.Errorf("validation returned %d, want %d", record.Code, input.want)
		}
	}
	emptyReq := httptest.NewRequest(http.MethodPost, "/api/v1/media/files?name=empty.txt", strings.NewReader(""))
	emptyReq.Header.Set("Content-Type", "application/octet-stream")
	emptyRec := httptest.NewRecorder()
	a.uploadMedia(emptyRec, emptyReq, uuid.Nil, uuid.Nil)
	if emptyRec.Code != http.StatusUnprocessableEntity || !strings.Contains(emptyRec.Body.String(), "empty-file") || !strings.Contains(emptyRec.Body.String(), "The file is empty.") {
		t.Fatalf("empty upload returned %d: %s", emptyRec.Code, emptyRec.Body.String())
	}
}

func TestFeaturedRenditionApprovalRequiresMedia(t *testing.T) {
	a := &API{siteID: uuid.New()}
	for _, tc := range []struct {
		role   access.Role
		body   string
		status int
	}{
		{access.Publisher, `{"enabled":true}`, http.StatusForbidden},
		{access.Translator, `{"enabled":false}`, http.StatusForbidden},
		{access.Admin, `{"enabled":null}`, http.StatusUnprocessableEntity},
		{access.Admin, `{"editorial":true}`, http.StatusBadRequest},
		{access.Admin, `{"enabled":true}`, http.StatusServiceUnavailable},
	} {
		req := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(tc.body))
		req.SetPathValue("id", uuid.NewString())
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		a.setFeaturedRendition(res, req, access.Principal{SiteID: a.siteID, UserID: uuid.New(), Role: tc.role})
		if res.Code != tc.status {
			t.Errorf("role %s body %s: got %d, want %d", tc.role, tc.body, res.Code, tc.status)
		}
	}
}
