package storage

import (
	"errors"
	"github.com/google/uuid"
	"sync"
	"testing"
	"time"
)

func TestMeasurementOperationsAuthorityAndCAS(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	now := sharedMCPClock
	s.now = func() time.Time { return now }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	owner := analyticsOperationSession(t, s, contractSite, "measurement-admin", UserGrant{Role: "admin"}, true)
	editor := analyticsOperationSession(t, s, contractSite, "measurement-editor", UserGrant{Role: "editor"}, false)
	for _, op := range []string{"getMeasurementSettings", "setMeasurementSettings"} {
		if _, err := s.PrepareSiteOperation(ctx, OperationAuthority(editor), op); err == nil {
			t.Fatal("editor gained site settings")
		}
		proof, err := s.PrepareSiteOperation(ctx, OperationAuthority(owner), op)
		must(err)
		must(s.FenceOperationRelease(ctx, proof))
		for _, g := range []UserGrant{{Role: "admin", Locale: "en"}, {Role: "admin", ObjectID: uuid.New()}} {
			if AllowsSiteOperation(g, op) || AllowsPerCallOperation(g, op) {
				t.Fatal("scoped account gained site settings")
			}
		}
	}
	for _, scope := range []PersonalKeyScope{{Locale: "en"}, {TypeID: &contractType}, {ContentID: &contractType}} {
		if _, err := s.CreatePersonalKey(ctx, owner, "restricted", PersonalKeyPolicy{Operations: []string{"getMeasurementSettings"}, Scope: scope, ExpiresAt: now.Add(time.Hour)}); err == nil {
			t.Fatal("credential selectors accepted")
		}
	}
	issued, err := s.CreatePersonalKey(ctx, owner, "measurement", PersonalKeyPolicy{Operations: []string{"getMeasurementSettings", "setMeasurementSettings"}, ExpiresAt: now.Add(time.Hour)})
	must(err)
	_, digest, err := ParsePersonalKeyCredential(issued.Credential)
	must(err)
	key := OperationAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: owner.ActorID, ExpectedEpoch: owner.ExpectedEpoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: digest, Operation: "setMeasurementSettings"}
	first, err := s.WriteOperationMeasurement(ctx, key, 0, true, "G-FIRST")
	must(err)
	if first.Conflict || !first.Release.Committed() || first.Setting.Version != 1 {
		t.Fatal("first CAS result lost")
	}
	must(s.FenceOperationRelease(ctx, first.Release))
	_, policy, err := s.ConsentPolicy(ctx, contractSite)
	must(err)
	if policy.Version != 3 || len(policy.Services) != 1 || policy.Services[0].MeasurementID != "G-FIRST" {
		t.Fatal("policy snapshot not atomic")
	}
	wrong := key
	wrong.Operation = "getMeasurementSettings"
	if _, err = s.WriteOperationMeasurement(ctx, wrong, 1, false, ""); err == nil {
		t.Fatal("read operation wrote settings")
	}
	stale := key
	stale.ExpectedEpoch = uuid.New()
	if _, err = s.WriteOperationMeasurement(ctx, stale, 1, false, ""); err == nil {
		t.Fatal("stale epoch wrote settings")
	}
	s.provisionHook = func(point string) error {
		if point == "measurement-operation:before-commit" {
			now = now.Add(2 * time.Hour)
		}
		return nil
	}
	if _, err = s.WriteOperationMeasurement(ctx, key, 1, false, ""); err == nil {
		t.Fatal("expired credential committed")
	}
	s.provisionHook = nil
	now = sharedMCPClock
	current, err := s.GetMeasurementSetting(ctx, contractSite)
	must(err)
	if current.Version != 1 || current.ID != "G-FIRST" {
		t.Fatal("expired write escaped rollback")
	}
	var wg sync.WaitGroup
	results := make(chan OperationMeasurementResult, 2)
	failures := make(chan error, 2)
	for range 2 {
		wg.Go(func() {
			v, e := s.WriteOperationMeasurement(ctx, key, 1, false, "G-SECOND")
			results <- v
			failures <- e
		})
	}
	wg.Wait()
	close(results)
	close(failures)
	for e := range failures {
		must(e)
	}
	wins, conflicts := 0, 0
	for r := range results {
		if r.Conflict {
			conflicts++
		} else if r.Release.Committed() {
			wins++
		}
	}
	if wins != 1 || conflicts != 1 {
		t.Fatalf("CAS race: %d commits, %d conflicts", wins, conflicts)
	}
	current, err = s.GetMeasurementSetting(ctx, contractSite)
	must(err)
	if current.Version != 2 || current.Enabled || first.Setting.Version != 1 || first.Setting.ID != "G-FIRST" {
		t.Fatal("committed snapshot changed")
	}
	policies, err := s.ConsentPolicies(ctx, contractSite)
	must(err)
	if len(policies) != 2 {
		t.Fatal("unexpected policy commits")
	}
	must(s.FenceOperationRelease(ctx, first.Release))
	_, err = s.RevokePersonalKey(ctx, owner, issued.Key.ID, 1)
	must(err)
	if err = s.FenceOperationRelease(ctx, first.Release); err == nil {
		t.Fatal("revoked key released settings")
	}
	if _, err = s.WriteOperationMeasurement(ctx, key, 2, true, "G-THIRD"); err == nil {
		t.Fatal("revoked key changed settings")
	}
	if _, err = s.SetMeasurementSetting(ctx, contractSite, 1, true, "G-THIRD"); !errors.Is(err, ErrConflict) {
		t.Fatal("native CAS changed")
	}
}
