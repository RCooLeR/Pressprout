package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/consent"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func prepareMeasurementBackup(t *testing.T, ctx context.Context, source *storage.Store, site, host, kind, actor uuid.UUID, themes string) func(*storage.Store, string) {
	t.Helper()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const path = "/uk/вимірювання"
	draft, err := source.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, Locale: "uk", Title: "Measurement backup", Slug: "вимірювання", OwnerID: actor, EditorID: actor, Body: []byte("[]")})
	check(err)
	_, err = source.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version}, HostID: host, Path: path, Revision: draft.Revision, Visibility: "public"})
	check(err)
	_, err = source.SetMeasurementSetting(ctx, site, 0, true, "G-TEST123")
	check(err)
	_, initialPolicy, err := source.ConsentPolicy(ctx, site)
	check(err)
	now := time.Now().UTC().Truncate(time.Microsecond)
	location := consent.Location{Country: "CA", Subdivision: "CA-QC", Source: "host", ResolutionVersion: "backup-fixture"}
	selection, err := consent.ResolveRegion(initialPolicy, location)
	check(err)
	receipt, err := (storage.ConsentReceiptStore{Store: source, Site: site}).Record(consent.WithRequestPrivacy(ctx, location, false), initialPolicy, consent.Submission{EventID: uuid.NewString(), Site: initialPolicy.Site, Epoch: initialPolicy.Epoch, PolicyVersion: initialPolicy.Version, Locale: "uk", DecidedAt: now, Sequence: 1, Choices: consent.Choices{Analytics: true}, Region: &selection, PrivacySignals: &consent.PrivacySignals{}, Restrictions: &consent.Processing{}}, now)
	check(err)
	earlier := uuid.Nil
	inspect := func(store *storage.Store, dir string) uuid.UUID {
		t.Helper()
		h, err := siteHandler(ctx, site, host, store, siteConfig{public: readerFixtureOrigin, themesDir: dir, cacheEpoch: uuid.NewString()})
		check(err)
		escaped := (&url.URL{Path: path}).EscapedPath()
		first := readerRequest(t, h, http.MethodGet, escaped, "", "", "", nil, http.StatusOK)
		hit := readerRequest(t, h, http.MethodGet, escaped, "", "", "", nil, http.StatusOK)
		tag := first.Header().Get("ETag")
		readerRequest(t, h, http.MethodGet, escaped, "", "", tag, nil, http.StatusNotModified)
		if !strings.Contains(first.Body.String(), measurementPrefix+"runtime.js") || !strings.Contains(hit.Body.String(), measurementPrefix+"runtime.js") || hit.Header().Get("Cache-Status") != "Pressprout; hit" {
			t.Fatal("native cached article did not retain measurement slot")
		}
		readerRequest(t, h, http.MethodGet, measurementPrefix+"config?lang=en&path=%2Fen%2Fbackup-reader-edition", "", "", "", nil, http.StatusNotFound)
		config := readerRequest(t, h, http.MethodGet, measurementPrefix+"config?lang=uk&path="+url.QueryEscape(escaped), "", "", "", nil, http.StatusOK)
		var payload struct {
			Epoch  uuid.UUID `json:"epoch"`
			Policy int64     `json:"policy"`
		}
		check(json.Unmarshal(config.Body.Bytes(), &payload))
		if payload.Policy < 1 {
			t.Fatal("missing policy generation")
		}
		return payload.Epoch
	}
	earlier = inspect(source, themes)
	return func(restored *storage.Store, dir string) {
		t.Helper()
		consentSetting, err := restored.GetConsentSetting(ctx, site)
		check(err)
		if modules, err := restored.ReadModules(ctx); err != nil || modules.On(builtinmodules.Consent) {
			t.Fatalf("restore did not turn the consent module off: %v", err)
		}
		receipts, err := restored.ConsentReceipts(ctx, site)
		check(err)
		if len(receipts) != 1 || receipts[0].ID != receipt.ID || receipts[0].Epoch != initialPolicy.Epoch || receipts[0].PolicyVersion != initialPolicy.Version || receipts[0].Region == nil || receipts[0].Region.ProfileID != "ca-qc" || receipts[0].Region.SelectionID != selection.SelectionID {
			t.Fatal("restore changed historical consent receipt")
		}
		check(restored.VerifyConsent(ctx))
		_, err = restored.SetModule(ctx, builtinmodules.Consent, true)
		check(err)
		_, err = restored.SetConsentSetting(ctx, site, consentSetting.Version, consentSetting)
		check(err)
		before, err := restored.GetMeasurementSetting(ctx, site)
		check(err)
		if before.Enabled || before.ID != "G-TEST123" {
			t.Fatal("restore did not disarm measurement")
		}
		_, err = restored.SetMeasurementSetting(ctx, site, before.Version, true, before.ID)
		check(err)
		epoch := inspect(restored, dir)
		if epoch == uuid.Nil || epoch == earlier {
			t.Fatal("restore reused prior measurement consent epoch")
		}
		earlier = epoch
	}
}
