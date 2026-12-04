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
		if err != nil || policy.Version != 6 || len(policy.Services) != 1 || policy.Services[0].ID != "ga4" {
			t.Fatalf("GA4 mapping %q: %+v %v", id, policy, err)
		}
	}
	setting.Services = []consent.Service{{ID: "ga4"}}
	if _, err := consentPolicy(contractSite, uuid.Nil, setting, MeasurementSetting{}); !errors.Is(err, ErrInvalid) {
		t.Fatal("duplicate editable GA4 accepted")
	}
}

func TestConsentStorageContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	setting, policy, err := s.ConsentPolicy(ctx, contractSite)
	if err != nil || setting.Version != 0 || policy.Version != 2 || len(policy.Services) != 0 {
		t.Fatalf("defaults: %+v %+v %v", setting, policy, err)
	}
	if _, err = s.SetMeasurementSetting(ctx, contractSite, 0, true, "G-TEST123"); err != nil {
		t.Fatal(err)
	}
	setting, policy, err = s.ConsentPolicy(ctx, contractSite)
	if err != nil || policy.Version != 3 || len(policy.Services) != 1 {
		t.Fatalf("measurement mapping: %+v %v", policy, err)
	}
	setting.ReceiptRetentionDays = 1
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
	if _, err = s.PruneConsent(ctx, contractSite); err != nil {
		t.Fatal(err)
	}
	summaries, err := s.ConsentReceipts(ctx, contractSite)
	if err != nil || len(summaries) != 1 || summaries[0].ID != receipt.ID {
		t.Fatalf("retention/history: %+v %v", summaries, err)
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
	checkGuardedDowngrade(t, s, "000307_consent_regional_policy", "retained regional consent policy")
	if err = s.VerifyConsent(ctx); err != nil {
		t.Fatal(err)
	}
	checkGuardedDowngrade(t, s, "000303_consent_settings", "retained consent data")
	checkGuardedDowngrade(t, s, "000304_consent_policies", "retained consent data")
	checkGuardedDowngrade(t, s, "000305_consent_receipts", "retained consent data")
	// A historically altered receipt must stop restore release even if its JSON
	// remains syntactically valid and its indexed identity still matches.
	if _, err = s.db.ExecContext(ctx, s.bind("UPDATE consent_receipts SET receipt_json=? WHERE site_id=?"), "{}", s.id(contractSite)); err != nil {
		t.Fatal(err)
	}
	if err = s.VerifyConsent(ctx); err == nil {
		t.Fatal("restore accepted malformed historical receipt")
	}
}
