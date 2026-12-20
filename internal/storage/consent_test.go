package storage

import (
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/RCooLeR/consent"
	"github.com/google/uuid"
)

func TestConsentPolicyMapping(t *testing.T) {
	setting := defaultConsentSetting()
	for _, id := range []string{"G-A", "G-TEST123", "G-ABCDEFGHIJKLMNOPQRSTUVWXYZ123456"} {
		policy, err := consentPolicy(contractSite, uuid.Nil, setting, MeasurementSetting{Enabled: true, ID: id, Version: 4})
		if err != nil || policy.Version != 7 || len(policy.Services) != 1 || policy.Services[0].ID != "ga4" {
			t.Fatalf("GA4 mapping %q: %+v %v", id, policy, err)
		}
	}
	setting.Services = []consent.Service{{ID: "ga4"}}
	if _, err := consentPolicy(contractSite, uuid.Nil, setting, MeasurementSetting{}); !errors.Is(err, ErrInvalid) {
		t.Fatal("duplicate editable GA4 accepted")
	}

	// GTM beside GA4 needs an explicit delivery; while GA4 is off the stored
	// choice is left out of the policy instead of making it invalid.
	vendor := defaultConsentSetting()
	vendor.Services = []consent.Service{consentTagManager()}
	ga4 := MeasurementSetting{Enabled: true, ID: "G-TEST123", Version: 1}
	if _, err := consentPolicy(contractSite, uuid.Nil, vendor, ga4); !errors.Is(err, ErrInvalid) {
		t.Fatal("GTM beside GA4 accepted without a delivery")
	}
	vendor.Vendors = &consent.VendorSettings{Mode: consent.VendorModeBasic, Google: &consent.GoogleSettings{GA4Delivery: consent.GA4DeliveryGTM}}
	policy, err := consentPolicy(contractSite, uuid.Nil, vendor, ga4)
	if err != nil || policy.Vendors == nil || policy.Vendors.Google.GA4Delivery != consent.GA4DeliveryGTM || len(policy.Services) != 2 {
		t.Fatalf("GTM delivery: %+v %v", policy.Vendors, err)
	}
	policy, err = consentPolicy(contractSite, uuid.Nil, vendor, MeasurementSetting{})
	if err != nil || policy.Vendors == nil || policy.Vendors.Google.GA4Delivery != "" || vendor.Vendors.Google.GA4Delivery != consent.GA4DeliveryGTM {
		t.Fatalf("delivery without GA4: %+v %v", policy.Vendors, err)
	}
	vendor.Vendors = &consent.VendorSettings{Mode: consent.VendorModeBasic, Google: &consent.GoogleSettings{RegionDefaults: []consent.RegionDefault{{Regions: []string{"US-CA"}, Granted: []string{"analytics_storage"}}}}}
	if _, err = consentPolicy(contractSite, uuid.Nil, vendor, MeasurementSetting{}); !errors.Is(err, ErrInvalid) {
		t.Fatal("region defaults accepted in basic mode")
	}
	vendor.Services[0].TagID = "UA-12345"
	vendor.Vendors = nil
	if _, err = consentPolicy(contractSite, uuid.Nil, vendor, MeasurementSetting{}); !errors.Is(err, ErrInvalid) {
		t.Fatal("malformed container ID accepted")
	}
}

func consentTagManager() consent.Service {
	return consent.Service{ID: "tag-manager", Name: "Google Tag Manager", Description: "Loads the site's tag container after you allow analytics.",
		Provider: "Google", Category: "analytics", Kind: "gtm", TagID: "GTM-ABC123", PolicyURL: "https://policies.google.com/privacy",
		Storage: []consent.Storage{}}
}

func TestConsentStorageContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	setting, policy, err := s.ConsentPolicy(ctx, contractSite)
	if err != nil || setting.Version != 0 || policy.Version != 3 || len(policy.Services) != 0 {
		t.Fatalf("defaults: %+v %+v %v", setting, policy, err)
	}
	if _, err = s.SetMeasurementSetting(ctx, contractSite, 0, true, "G-TEST123"); err != nil {
		t.Fatal(err)
	}
	setting, policy, err = s.ConsentPolicy(ctx, contractSite)
	if err != nil || policy.Version != 4 || len(policy.Services) != 1 {
		t.Fatalf("measurement mapping: %+v %v", policy, err)
	}
	setting.ReceiptRetentionDays = 1
	if _, err = s.SetConsentSetting(ctx, contractSite, 0, setting); !errors.Is(err, ErrInvalid) {
		t.Fatalf("timed choice outlives evidence: %v", err)
	}
	setting.ChoiceTTLDays = 1
	setting, err = s.SetConsentSetting(ctx, contractSite, 0, setting)
	if err != nil || setting.Version != 1 {
		t.Fatal(err)
	}
	if _, err = s.SetConsentSetting(ctx, contractSite, 0, setting); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale settings accepted: %v", err)
	}
	_, policy, err = s.ConsentPolicy(ctx, contractSite)
	if err != nil {
		t.Fatal(err)
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	in := consent.Submission{EventID: uuid.NewString(), Site: policy.Site, Epoch: policy.Epoch, PolicyVersion: policy.Version, Locale: "uk", DecidedAt: now, Sequence: 1, Choices: consent.Choices{Analytics: true}}
	location := consent.Location{Source: "unknown", ResolutionVersion: "storage-test"}
	selection, err := consent.ResolveRegion(policy, location)
	if err != nil {
		t.Fatal(err)
	}
	in.Region = &selection
	in.PrivacySignals = &consent.PrivacySignals{}
	in.Restrictions = &consent.Processing{}
	ctx = consent.WithRequestPrivacy(ctx, location, false)
	adapter := ConsentReceiptStore{Store: s, Site: contractSite}
	receipt, err := adapter.Record(ctx, policy, in, now)
	if err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	results := make(chan consent.Receipt, 2)
	failures := make(chan error, 2)
	for range 2 {
		group.Add(1)
		go func() { defer group.Done(); r, e := adapter.Record(ctx, policy, in, now); results <- r; failures <- e }()
	}
	group.Wait()
	close(results)
	close(failures)
	for e := range failures {
		if e != nil {
			t.Fatal(e)
		}
	}
	for got := range results {
		if !reflect.DeepEqual(got, receipt) {
			t.Fatal("retry changed durable receipt")
		}
	}
	changed := in
	changed.Choices.Analytics = false
	if _, err = adapter.Record(ctx, policy, changed, now); !errors.Is(err, consent.ErrConflict) {
		t.Fatalf("event reuse accepted: %v", err)
	}
	if _, err = (ConsentReceiptStore{Store: s, Site: uuid.New()}).Record(ctx, policy, in, now); !errors.Is(err, consent.ErrStalePolicy) {
		t.Fatalf("site boundary: %v", err)
	}
	moved := consent.WithRequestPrivacy(ctx, consent.Location{Country: "US", Subdivision: "US-CA", Source: "host", ResolutionVersion: "storage-test"}, false)
	if _, err = adapter.Record(moved, policy, in, now); !errors.Is(err, consent.ErrStaleRegion) {
		t.Fatalf("region change accepted: %v", err)
	}
	if _, err = adapter.Record(consent.WithRequestPrivacy(ctx, location, true), policy, in, now); !errors.Is(err, consent.ErrPrivacySignals) {
		t.Fatalf("GPC false bypass accepted: %v", err)
	}
	old := in
	old.EventID = uuid.NewString()
	old.DecidedAt = now.Add(-48 * time.Hour)
	if _, err = adapter.Record(ctx, policy, old, old.DecidedAt); err != nil {
		t.Fatal(err)
	}
	for _, window := range []struct {
		from, until time.Time
		total       int64
	}{
		{old.DecidedAt, now, 1},
		{now, now.Add(time.Microsecond), 1},
		{old.DecidedAt, now.Add(time.Microsecond), 2},
		{now.Add(time.Microsecond), now.Add(time.Hour), 0},
	} {
		got, err := s.ConsentReceiptsBetween(ctx, contractSite, window.from, window.until)
		if err != nil || got.Total != window.total || got.Analytics != got.Total {
			t.Fatalf("consent window %+v: %+v %v", window, got, err)
		}
	}
	if _, err = s.PruneConsent(ctx, contractSite); err != nil {
		t.Fatal(err)
	}
	summaries, err := s.ConsentReceipts(ctx, contractSite)
	if err != nil || len(summaries) != 1 || summaries[0].ID != receipt.ID {
		t.Fatalf("retention/history: %+v %v", summaries, err)
	}
	if acceptance, err := s.SummarizeConsentReceipts(ctx, contractSite); err != nil || acceptance != (ConsentAcceptanceSummary{Total: 1, Analytics: 1}) {
		t.Fatalf("acceptance summary: %+v %v", acceptance, err)
	}
	setting.Notices["en"] = consent.Notice{Title: "Updated notice", Description: "An updated purpose description.", PrivacyURL: "/privacy"}
	if _, err = s.SetConsentSetting(ctx, contractSite, setting.Version, setting); err != nil {
		t.Fatal(err)
	}
	in.EventID = uuid.NewString()
	if _, err = adapter.Record(ctx, policy, in, now); !errors.Is(err, consent.ErrStalePolicy) {
		t.Fatalf("old policy accepted: %v", err)
	}
	if _, err = s.PruneConsent(ctx, contractSite); err != nil {
		t.Fatal(err)
	}
	history, err := s.ConsentPolicies(ctx, contractSite)
	if err != nil || len(history) != 2 {
		t.Fatalf("referenced policy lost: %d %v", len(history), err)
	}
	// Historical nil-regional snapshots remain interpretable after cutover.
	legacy := policy
	legacy.Regional = nil
	legacy.Version = 1
	legacySubmission := in
	legacySubmission.EventID = uuid.NewString()
	legacySubmission.PolicyVersion = 1
	legacySubmission.Region = nil
	legacySubmission.PrivacySignals = nil
	legacySubmission.Restrictions = nil
	legacyReceipt := consent.Receipt{ID: uuid.NewString(), Submission: legacySubmission, Policy: legacy, ReceivedAt: now, ExpiresAt: now.AddDate(0, 0, legacy.RetentionDays)}
	rawLegacy, _ := json.Marshal(legacyReceipt)
	if err = s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.saveConsentPolicyTx(ctx, tx, contractSite, legacy, now); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, s.bind("INSERT INTO consent_receipts(site_id,event_id,receipt_id,epoch,policy_version,receipt_json,received_at,expires_at) VALUES (?,?,?,?,?,?,?,?)"), s.id(contractSite), legacySubmission.EventID, legacyReceipt.ID, legacy.Epoch, legacy.Version, string(rawLegacy), now, legacyReceipt.ExpiresAt)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// Vendor adapters are stored with the settings and checked against the
	// current GA4 setting under the same locks.
	current, err := s.GetConsentSetting(ctx, contractSite)
	if err != nil || current.Vendors != nil {
		t.Fatalf("vendors before configuration: %+v %v", current.Vendors, err)
	}
	withGTM := current
	withGTM.Services = append(append([]consent.Service{}, current.Services...), consentTagManager())
	if _, err = s.SetConsentSetting(ctx, contractSite, current.Version, withGTM); !errors.Is(err, ErrInvalid) {
		t.Fatalf("GTM beside GA4 saved without a delivery: %v", err)
	}
	withGTM.Vendors = &consent.VendorSettings{Mode: consent.VendorModeAdvanced, Google: &consent.GoogleSettings{GA4Delivery: consent.GA4DeliveryGTM, WaitForUpdateMS: 500}}
	saved, err := s.SetConsentSetting(ctx, contractSite, current.Version, withGTM)
	if err != nil || saved.Vendors == nil || saved.Vendors.Mode != consent.VendorModeAdvanced || saved.Vendors.Google.WaitForUpdateMS != 500 {
		t.Fatalf("vendor settings: %+v %v", saved.Vendors, err)
	}
	_, vendorPolicy, err := s.ConsentPolicy(ctx, contractSite)
	if err != nil || vendorPolicy.Vendors == nil || vendorPolicy.Vendors.Google.GA4Delivery != consent.GA4DeliveryGTM || vendorPolicy.Services[len(vendorPolicy.Services)-2].TagID != "GTM-ABC123" {
		t.Fatalf("vendor policy: %+v %v", vendorPolicy.Vendors, err)
	}
	// Turning GA4 off keeps the stored delivery out of the policy; turning it on restores it.
	if _, err = s.SetMeasurementSetting(ctx, contractSite, 1, false, "G-TEST123"); err != nil {
		t.Fatal(err)
	}
	if _, vendorPolicy, err = s.ConsentPolicy(ctx, contractSite); err != nil || vendorPolicy.Vendors.Google.GA4Delivery != "" {
		t.Fatalf("delivery without GA4: %+v %v", vendorPolicy.Vendors, err)
	}
	if _, err = s.SetMeasurementSetting(ctx, contractSite, 2, true, "G-TEST123"); err != nil {
		t.Fatal(err)
	}
	if _, vendorPolicy, err = s.ConsentPolicy(ctx, contractSite); err != nil || vendorPolicy.Vendors.Google.GA4Delivery != consent.GA4DeliveryGTM {
		t.Fatalf("delivery after GA4 returns: %+v %v", vendorPolicy.Vendors, err)
	}
	if err = s.VerifyConsent(ctx); err != nil {
		t.Fatal(err)
	}
	// A historically altered receipt must stop restore release even if its JSON
	// remains syntactically valid and its indexed identity still matches.
	if _, err = s.db.ExecContext(ctx, s.bind("UPDATE consent_receipts SET receipt_json=? WHERE site_id=?"), "{}", s.id(contractSite)); err != nil {
		t.Fatal(err)
	}
	if err = s.VerifyConsent(ctx); err == nil {
		t.Fatal("restore accepted malformed historical receipt")
	}
}

func TestConsentUntilChangeContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	setting := defaultConsentSetting()
	setting.RememberUntilChange = true
	setting.ReceiptRetentionDays = 1
	if _, err := s.SetConsentSetting(ctx, contractSite, 0, setting); err != nil {
		t.Fatal(err)
	}
	setting, policy, err := s.ConsentPolicy(ctx, contractSite)
	if err != nil || !policy.RememberUntilChange || !setting.RememberUntilChange {
		t.Fatalf("until-change policy: %+v %v", policy, err)
	}
	location := consent.Location{Source: "unknown", ResolutionVersion: "storage-test"}
	region, err := consent.ResolveRegion(policy, location)
	if err != nil {
		t.Fatal(err)
	}
	ctx = consent.WithRequestPrivacy(ctx, location, false)
	when := s.now().UTC().Truncate(time.Microsecond).AddDate(0, 0, -2)
	in := consent.Submission{EventID: uuid.NewString(), Site: policy.Site, Epoch: policy.Epoch, PolicyVersion: policy.Version,
		Locale: "en", DecidedAt: when, Sequence: 1, Choices: consent.Choices{Analytics: true}, Region: &region,
		PrivacySignals: &consent.PrivacySignals{}, Restrictions: &consent.Processing{}}
	receipt, err := (ConsentReceiptStore{Store: s, Site: contractSite}).Record(ctx, policy, in, when)
	if err != nil || !receipt.ExpiresAt.Equal(policy.ChoiceExpiry(when)) {
		t.Fatalf("until-change acknowledgement: %v %v", receipt.ExpiresAt, err)
	}
	check := func(want int) {
		t.Helper()
		if _, err := s.PruneConsent(ctx, contractSite); err != nil {
			t.Fatal(err)
		}
		if rows, err := s.ConsentReceipts(ctx, contractSite); err != nil || len(rows) != want {
			t.Fatalf("got %d receipts, want %d: %v", len(rows), want, err)
		}
	}
	check(1)
	setting.RememberUntilChange = false
	setting.ChoiceTTLDays = 1
	if _, err := s.SetConsentSetting(ctx, contractSite, setting.Version, setting); err != nil {
		t.Fatal(err)
	}
	check(0)
}

func TestConsentHistoryPages(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	_, policy, err := s.ConsentPolicy(ctx, contractSite)
	if err != nil {
		t.Fatal(err)
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		for i := range 129 {
			snapshot := policy
			snapshot.Version += int64(i)
			if err := s.saveConsentPolicyTx(ctx, tx, contractSite, snapshot, now); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	location := consent.Location{Source: "unknown", ResolutionVersion: "storage-test"}
	selection, err := consent.ResolveRegion(policy, location)
	if err != nil {
		t.Fatal(err)
	}
	ctx = consent.WithRequestPrivacy(ctx, location, false)
	adapter := ConsentReceiptStore{Store: s, Site: contractSite}
	for range 51 {
		in := consent.Submission{EventID: uuid.NewString(), Site: policy.Site, Epoch: policy.Epoch, PolicyVersion: policy.Version, Locale: "uk", DecidedAt: now, Sequence: 1, Region: &selection, PrivacySignals: &consent.PrivacySignals{}, Restrictions: &consent.Processing{}}
		if _, err = adapter.Record(ctx, policy, in, now); err != nil {
			t.Fatal(err)
		}
	}
	policies, next, err := s.ConsentPoliciesPage(ctx, contractSite, "")
	if err != nil || len(policies) != 128 || next == "" {
		t.Fatalf("policy page: %d %v", len(policies), err)
	}
	tail, next, err := s.ConsentPoliciesPage(ctx, contractSite, next)
	if err != nil || len(tail) != 1 || next != "" {
		t.Fatalf("policy tail: %d %v", len(tail), err)
	}
	for i, p := range append(policies, tail...) {
		if p.Version != policy.Version+128-int64(i) {
			t.Fatal("policy skipped or repeated")
		}
	}
	receipts, next, err := s.ConsentReceiptsPage(ctx, contractSite, "")
	if err != nil || len(receipts) != 50 || next == "" {
		t.Fatalf("receipt page: %d %v", len(receipts), err)
	}
	rest, next, err := s.ConsentReceiptsPage(ctx, contractSite, next)
	if err != nil || len(rest) != 1 || next != "" {
		t.Fatalf("receipt tail: %d %v", len(rest), err)
	}
	for i, r := range append(receipts, rest...) {
		if i > 0 && receipts[i-1].EventID <= r.EventID {
			t.Fatal("receipt skipped or repeated")
		}
	}
}

func TestConsentHistoryCursor(t *testing.T) {
	c := consentCursor{At: time.Now().UTC(), Epoch: uuid.NewString(), Event: uuid.NewString()}
	if decoded, err := decodeConsentCursor(c.encode(), true); err != nil || decoded != c {
		t.Fatal("receipt cursor round trip failed")
	}
	if _, err := decodeConsentCursor(c.encode(), false); err == nil {
		t.Fatal("accepted receipt cursor as policy cursor")
	}
	if _, err := decodeConsentCursor("invalid", true); err == nil {
		t.Fatal("accepted malformed cursor")
	}
}
