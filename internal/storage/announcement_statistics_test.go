package storage

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/RCooLeR/consent"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

func TestAnnouncementIdentity(t *testing.T) {
	site := uuid.New()
	legacy := []byte(`[{"message":"Sale","placement":"bar"},{"message":"Sale","placement":"bar"}]`)
	list, err := decodeAnnouncements(site, 1, legacy)
	if err != nil {
		t.Fatal(err)
	}
	again, err := decodeAnnouncements(site, 1, legacy)
	if err != nil || list.Items[0].ID == uuid.Nil || list.Items[0].ID == list.Items[1].ID || list.Items[0].ID != again.Items[0].ID {
		t.Fatal("legacy IDs must be stable and distinct")
	}
	if _, err := normalizeAnnouncements([]Announcement{list.Items[0], list.Items[0]}); !errors.Is(err, ErrInvalid) {
		t.Fatal("repeated ID accepted")
	}
}

// Part of TestBuiltinModuleMigrationContract on all supported engines.
func checkAnnouncementStatistics(t *testing.T, ctx context.Context, store *Store, admin EditorialAuthority, saved Announcements) int64 {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	setting, err := store.GetConsentSetting(ctx, contractSite)
	must(err)
	setting.Services = []consent.Service{{
		ID: AnnouncementAnalytics, Kind: "custom", Category: "analytics", Name: "Announcement analytics",
		Description: "Counts views, clicks and dismissals.", Provider: "Pressprout", PolicyURL: "/",
		Processing: &consent.Processing{}, Storage: []consent.Storage{{Name: "pressprout-announcements", Type: "localStorage"}},
	}}
	setting, err = store.SetConsentSetting(ctx, contractSite, setting.Version, setting)
	must(err)
	_, policy, err := store.ConsentPolicy(ctx, contractSite)
	must(err)
	location := consent.Location{Source: "unknown", ResolutionVersion: "storage-test"}
	ctx = consent.WithRequestPrivacy(ctx, location, false)
	region, err := consent.ResolveRegion(policy, location)
	must(err)
	receipt := func(granted bool) uuid.UUID {
		t.Helper()
		id := uuid.New()
		now := store.now().UTC().Truncate(time.Microsecond)
		in := consent.Submission{EventID: id.String(), Site: policy.Site, Epoch: policy.Epoch, PolicyVersion: policy.Version,
			Locale: "en", DecidedAt: now, Sequence: 1, Choices: consent.Choices{Analytics: granted}, Region: &region,
			PrivacySignals: &consent.PrivacySignals{}, Restrictions: &consent.Processing{}}
		_, err := (ConsentReceiptStore{Store: store, Site: contractSite}).Record(ctx, policy, in, now)
		must(err)
		return id
	}
	item := saved.Items[0]
	e := AnnouncementEvent{ID: item.ID, Key: item.Key(), Action: "view", First: true, ConsentEvent: receipt(false)}
	check := func(want error) {
		t.Helper()
		if err := store.RecordAnnouncementEvent(ctx, contractSite, e); !errors.Is(err, want) {
			t.Fatalf("%s: got %v, want %v", e.Action, err, want)
		}
	}
	check(ErrForbidden)
	e.ConsentEvent = receipt(true)
	check(ErrNotFound) // draft
	item.Enabled = true
	saved, err = store.SaveAnnouncements(ctx, admin, saved.Version, []Announcement{item})
	must(err)
	check(ErrNotFound) // stale display
	e.Key = item.Key()
	check(nil)
	e.First = false
	check(nil)
	e.Action, e.First = "click", true
	check(ErrNotFound) // no link
	item.LinkLabel, item.LinkURL = "Read", "/news"
	saved, err = store.SaveAnnouncements(ctx, admin, saved.Version, []Announcement{{Message: "Other", Placement: "bar"}, item})
	must(err)
	e.Key = item.Key()
	check(nil)
	e.Action = "dismiss"
	check(nil)
	e.Action = "invalid"
	check(ErrInvalid)
	e.Action = "view"
	_, err = store.SetModule(ctx, builtinmodules.Analytics, false)
	must(err)
	check(ErrModuleDisabled)
	_, err = store.SetModule(ctx, builtinmodules.Analytics, true)
	must(err)
	setting.ChoiceTTLDays--
	_, err = store.SetConsentSetting(ctx, contractSite, setting.Version, setting)
	must(err)
	check(ErrForbidden)
	counts, err := store.AnnouncementStatistics(ctx, contractSite)
	must(err)
	want := AnnouncementStatistics{Views: 2, Viewers: 1, Clicks: 1, Clickers: 1, Dismissals: 1, Dismissers: 1}
	if len(counts) != 1 || counts[item.ID] != want {
		t.Fatalf("counters after edit and reorder: %+v", counts)
	}
	return saved.Version
}
