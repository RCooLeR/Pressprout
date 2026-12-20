package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/RCooLeR/consent"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type announcementSink struct{ calls int }

func (s *announcementSink) RecordAnnouncementEvent(ctx context.Context, site uuid.UUID, event storage.AnnouncementEvent) error {
	s.calls++
	return storage.ErrForbidden
}

func TestAnnouncementEventRequests(t *testing.T) {
	const origin = "https://news.example"
	store := &announcementSink{}
	handler := announcementEvents(uuid.New(), origin, store, func(*http.Request) (consent.Location, error) {
		return consent.Location{Source: "unknown"}, nil
	})
	for _, tc := range []struct {
		header, value, data string
		status              int
	}{
		{"Origin", "https://other.example", "{}", 403},
		{"DNT", "1", "{}", 403},
		{"Sec-GPC", "1", "{}", 403},
		{"User-Agent", "Mozilla/5.0 (crawler)", "{}", 403},
		{"Authorization", "present", "{}", 403},
		{"Content-Type", "text/plain", "{}", 400},
		{"Origin", origin, `{"link":"unexpected"}`, 400},
		{"Origin", origin, "{}{}", 400},
		{"Origin", origin, strings.Repeat(" ", 1025) + "{}", 400},
		{"Origin", origin, `{"action":"view"}`, 204},
	} {
		req := httptest.NewRequest(http.MethodPost, origin+"/_pressprout/announcements/event", strings.NewReader(tc.data))
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "Mozilla/5.0 Firefox/100")
		req.Header.Set(tc.header, tc.value)
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, req)
		if out.Code != tc.status || out.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: got %d want %d", tc.header, out.Code, tc.status)
		}
	}
	req := httptest.NewRequest("POST", origin+"/_pressprout/announcements/event", nil)
	out := httptest.NewRecorder()
	handler.ServeHTTP(out, req.WithContext(builtinmodules.NewContext(req.Context(), builtinmodules.Defaults())))
	if out.Code != 404 || store.calls != 1 {
		t.Fatalf("disabled route %d, forwarded %d events", out.Code, store.calls)
	}
}

func TestAnnouncementConsentDoesNotExtendVendorEligibility(t *testing.T) {
	local := consent.Service{ID: storage.AnnouncementAnalytics, Kind: "custom", Category: "analytics",
		Name: "Announcements", Description: "Counts actions.", Provider: "Pressprout", PolicyURL: "/privacy",
		Storage: []consent.Storage{{Name: "pressprout-announcements", Type: "localStorage"}}, Processing: &consent.Processing{}}
	google := consent.Service{ID: "ga4", Kind: "ga4", Category: "analytics", Processing: &consent.Processing{Sharing: true},
		Name: "Google Analytics", Description: "Counts page views.", Provider: "Google", PolicyURL: "https://policies.google.com/privacy",
		Destination: "https://www.google-analytics.com", MeasurementID: "G-TEST123", Storage: []consent.Storage{}}
	config := consent.Config{Enabled: true, Policy: consent.Policy{
		SchemaVersion: consent.SchemaVersion, Site: uuid.NewString(), Epoch: uuid.NewString(), Version: 1,
		ExpiresAfterDays: 90, RetentionDays: 365, Services: []consent.Service{local, google},
		Notices:  map[string]consent.Notice{"en": {Title: "Privacy", Description: "Choose services.", PrivacyURL: "/privacy"}},
		Regional: &consent.RegionalPolicy{RulesVersion: consent.RegionalRulesVersion, ApplicableProfiles: []string{}},
	}}
	for _, tc := range []struct {
		announcements, article, archive bool
		want                            []string
	}{
		{true, false, false, []string{local.ID}},
		{true, true, true, []string{local.ID}},
		{false, true, false, []string{google.ID}},
		{true, true, false, []string{local.ID, google.ID}},
		{false, false, false, nil},
	} {
		allowed, err := allowedPageServices(t.Context(), config, tc.announcements, tc.article, tc.archive)
		if err != nil || !slices.Equal(allowed.AllowedServices, tc.want) {
			t.Errorf("%+v: services %v, %v", tc, allowed.AllowedServices, err)
		}
	}
}
