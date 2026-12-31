package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func testPrincipalWithCaps(siteID uuid.UUID, caps ...storage.Capability) access.Principal {
	names := make([]string, len(caps))
	for i, c := range caps {
		names[i] = string(c)
	}
	return access.Principal{
		SiteID: siteID,
		UserID: uuid.New(),
		Access: storage.AccessFromCapabilities("", names),
	}
}

func TestBulkReplacePermissionEnforcement(t *testing.T) {
	siteID := uuid.New()
	api := &API{siteID: siteID, hostID: uuid.New()}
	readOnly := testPrincipalWithCaps(siteID, storage.CapView)

	for _, tc := range []struct {
		name    string
		handler func(http.ResponseWriter, *http.Request, access.Principal)
		body    string
	}{
		{"preview", api.bulkReplacePreview, `{"find":"old","replace":"new"}`},
		{"apply", api.bulkReplaceApply, `{"find":"old","replace":"new","targets":[{"content_id":"` + uuid.NewString() + `","expected_version":1}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/api/v1/content/replace", strings.NewReader(tc.body))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			tc.handler(w, r, readOnly)
			if w.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403; body = %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestBulkReplacePreviewHandler(t *testing.T) {
	siteID := uuid.New()
	hostID := uuid.New()
	typeID := uuid.New()
	gardenID := uuid.New()
	contentID := uuid.New()
	api := &API{siteID: siteID, hostID: hostID}
	editor := testPrincipalWithCaps(siteID, storage.CapContent)

	origPreview := previewBulkReplaceStore
	t.Cleanup(func() { previewBulkReplaceStore = origPreview })

	var captured storage.BulkReplaceFilter
	previewBulkReplaceStore = func(_ *storage.Store, _ context.Context, filter storage.BulkReplaceFilter) (storage.BulkReplacePreview, error) {
		captured = filter
		return storage.BulkReplacePreview{
			Find:    filter.Find,
			Replace: filter.Replace,
			Items: []storage.BulkReplaceMatch{{
				ContentID:  contentID,
				Version:    4,
				Title:      "Old Title",
				Locale:     "uk",
				GardenID:   gardenID,
				MatchCount: 2,
				Snippets:   []string{"Old Title → New Title"},
			}},
			TotalMatches: 2,
			Truncated:    false,
		}, nil
	}

	payload := map[string]any{
		"find":           "Old",
		"replace":        "New",
		"case_sensitive": true,
		"garden_id":      gardenID.String(),
		"type_id":        typeID.String(),
		"locale":         "uk-UA",
		"limit":          25,
	}
	raw, _ := json.Marshal(payload)
	r := httptest.NewRequest(http.MethodPost, "/api/v1/content/replace/preview", bytes.NewReader(raw))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	api.bulkReplacePreview(w, r, editor)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("missing no-store cache header: %v", w.Header())
	}
	if captured.Scope.SiteID != siteID || captured.Scope.GardenID != gardenID || captured.Scope.TypeID != typeID ||
		captured.Scope.Locale != "uk-UA" || !captured.CaseSensitive || captured.Limit != 25 || captured.Scope.Reach.Empty() {
		t.Fatalf("unexpected captured filter: %+v", captured)
	}

	var resp storage.BulkReplacePreview
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid JSON response: %v", err)
	}
	if resp.Find != "Old" || resp.Replace != "New" || resp.TotalMatches != 2 || len(resp.Items) != 1 || resp.Items[0].ContentID != contentID {
		t.Fatalf("unexpected preview response: %+v", resp)
	}

	// Bad inputs return 400.
	for _, body := range []string{
		`{"find":"old","replace":"new","type_id":"not-a-uuid"}`,
		`{"find":"old","replace":"new","locale":"not a locale"}`,
		`{"find":"old","replace":"new","garden_id":"00000000-0000-0000-0000-000000000000"}`,
		`{"find":"old","replace":"new","unknown":true}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/content/replace/preview", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		api.bulkReplacePreview(rec, req, editor)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("input %s: status = %d, want 400", body, rec.Code)
		}
	}
}

func TestBulkReplaceApplyHandler(t *testing.T) {
	siteID := uuid.New()
	api := &API{siteID: siteID, hostID: uuid.New()}
	editor := testPrincipalWithCaps(siteID, storage.CapContent)

	origApply := applyBulkReplaceStore
	origAuth := bulkReplaceAuthority
	t.Cleanup(func() {
		applyBulkReplaceStore = origApply
		bulkReplaceAuthority = origAuth
	})

	expectedAuth := storage.EditorialAuthority{
		Kind:    storage.EditorialSession,
		SiteID:  siteID,
		ActorID: editor.UserID,
	}
	bulkReplaceAuthority = func(*API, http.ResponseWriter, *http.Request, access.Principal) (storage.EditorialAuthority, bool) {
		return expectedAuth, true
	}

	idUpdated := uuid.New()
	idConflict := uuid.New()
	var capturedIn storage.BulkReplaceApplyInput
	applyBulkReplaceStore = func(_ *storage.Store, _ context.Context, auth storage.EditorialAuthority, in storage.BulkReplaceApplyInput) (storage.BulkReplaceApplyResult, error) {
		if auth.SiteID != expectedAuth.SiteID || auth.ActorID != expectedAuth.ActorID {
			t.Fatalf("unexpected authority: %+v", auth)
		}
		capturedIn = in
		return storage.BulkReplaceApplyResult{
			Updated:   1,
			Unchanged: 0,
			Failed:    1,
			Items: []storage.BulkReplaceApplyItem{
				{ContentID: idUpdated, NewVersion: 4, Replacements: 2, Status: "updated"},
				{ContentID: idConflict, Status: "conflict", Error: "version conflict"},
			},
		}, nil
	}

	reqBody := storage.BulkReplaceApplyInput{
		Find:          "Old",
		Replace:       "New",
		CaseSensitive: false,
		Targets: []storage.BulkReplaceTarget{
			{ContentID: idUpdated, ExpectedVersion: 3},
			{ContentID: idConflict, ExpectedVersion: 1},
		},
	}
	raw, _ := json.Marshal(reqBody)
	r := httptest.NewRequest(http.MethodPost, "/api/v1/content/replace", bytes.NewReader(raw))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	api.bulkReplaceApply(w, r, editor)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("missing no-store cache header: %v", w.Header())
	}
	if capturedIn.Find != "Old" || capturedIn.Replace != "New" || len(capturedIn.Targets) != 2 {
		t.Fatalf("unexpected apply input: %+v", capturedIn)
	}

	var resp storage.BulkReplaceApplyResult
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid JSON response: %v", err)
	}
	if resp.Updated != 1 || resp.Failed != 1 || len(resp.Items) != 2 || resp.Items[0].NewVersion != 4 || resp.Items[1].Status != "conflict" {
		t.Fatalf("unexpected apply response: %+v", resp)
	}

	// Storage ErrInvalid maps to 422; ErrEditorialCredentials maps to 401.
	applyBulkReplaceStore = func(*storage.Store, context.Context, storage.EditorialAuthority, storage.BulkReplaceApplyInput) (storage.BulkReplaceApplyResult, error) {
		return storage.BulkReplaceApplyResult{}, storage.ErrInvalid
	}
	r = httptest.NewRequest(http.MethodPost, "/api/v1/content/replace", bytes.NewReader(raw))
	r.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	api.bulkReplaceApply(w, r, editor)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("ErrInvalid status = %d, want 422", w.Code)
	}

	applyBulkReplaceStore = func(*storage.Store, context.Context, storage.EditorialAuthority, storage.BulkReplaceApplyInput) (storage.BulkReplaceApplyResult, error) {
		return storage.BulkReplaceApplyResult{}, storage.ErrEditorialCredentials
	}
	r = httptest.NewRequest(http.MethodPost, "/api/v1/content/replace", bytes.NewReader(raw))
	r.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	api.bulkReplaceApply(w, r, editor)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("ErrEditorialCredentials status = %d, want 401", w.Code)
	}
}
