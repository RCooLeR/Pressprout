package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RCooLeR/Pressprout/internal/mail/templates"
)

func TestGeneralSettingsOperatorEligibility(t *testing.T) {
	for _, op := range []string{"getGeneralSettings", "setGeneralSettings"} {
		for _, grant := range []UserGrant{{Role: "admin"}, {Role: "editor"}, {Role: "publisher"}, {Role: "translator"}, {Role: "admin", Locale: "en"}} {
			want := grant.Role == "admin" && grant.Locale == ""
			if got := AllowsOperation(grant, op); got != want {
				t.Errorf("%s role=%s locale=%q: got %v want %v", op, grant.Role, grant.Locale, got, want)
			}
			if got := AllowsOperation(grant, op); got != want {
				t.Errorf("per-call %s got %v want %v", op, got, want)
			}
		}
	}
}

func TestGeneralSettingsOperationsContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	now := sharedMCPClock
	s.now = func() time.Time { return now }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	denied := func(err error) {
		t.Helper()
		if err == nil {
			t.Fatal("General settings accepted nonoperator or invalid issuing authority")
		}
	}
	admin := analyticsOperationSession(t, s, contractSite, "general-operations-admin", UserGrant{Role: "admin"}, true)
	editor := analyticsOperationSession(t, s, contractSite, "general-operations-editor", UserGrant{Role: "editor"}, false)
	for _, op := range []string{"getGeneralSettings", "setGeneralSettings"} {
		_, err := s.PrepareSiteOperation(ctx, OperationAuthority(editor), op)
		denied(err)
		release, err := s.PrepareSiteOperation(ctx, OperationAuthority(admin), op)
		must(err)
		must(s.FenceOperationRelease(ctx, release))
	}
	for _, scope := range []string{"en"} {
		_, err := s.CreatePersonalKey(ctx, admin, "Invalid General selector", PersonalKeyPolicy{Locale: scope, Capabilities: keyCapabilities([]string{"getGeneralSettings"}), ExpiresAt: now.Add(time.Hour)})
		denied(err)
	}
	issued, err := s.CreatePersonalKey(ctx, admin, "General operations", PersonalKeyPolicy{Capabilities: keyCapabilities([]string{"getGeneralSettings", "setGeneralSettings"}), ExpiresAt: now.Add(2 * time.Hour)})
	must(err)
	_, digest, err := ParsePersonalKeyCredential(issued.Credential)
	must(err)
	key := OperationAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: admin.ActorID, ExpectedEpoch: admin.ExpectedEpoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: digest, Operation: "setGeneralSettings"}
	settings := DefaultSiteGeneralSettings().Delegated()
	saved, err := s.WriteOperationGeneralSettings(ctx, key, 0, settings)
	must(err)
	if saved.Settings.Version != 1 || !saved.Release.Committed() {
		t.Fatal("native General save result lost")
	}
	must(s.FenceOperationRelease(ctx, saved.Release))
	same, err := s.WriteOperationGeneralSettings(ctx, key, 1, settings)
	must(err)
	if same.Settings.Version != 1 {
		t.Fatal("unchanged General save advanced native CAS")
	}
	stale, err := s.WriteOperationGeneralSettings(ctx, key, 0, settings)
	must(err)
	if !stale.Conflict || stale.Settings.Version != 1 || stale.Release.Committed() {
		t.Fatal("stale General mutation committed")
	}
	wrong := key
	wrong.Operation = "getGeneralSettings"
	_, err = s.WriteOperationGeneralSettings(ctx, wrong, 1, settings)
	denied(err)
	// A session that expires after its authority lock cannot commit.
	s.provisionHook = func(point string) error {
		if point == "general-settings-operation:before-commit" {
			now = now.Add(2 * time.Hour)
		}
		return nil
	}
	settings.WeekStart = 0
	_, err = s.WriteOperationGeneralSettings(ctx, OperationAuthority(admin), 1, settings)
	denied(err)
	s.provisionHook = nil
	now = sharedMCPClock
	current, err := s.SiteGeneral(ctx, contractSite)
	must(err)
	if current.Version != 1 || current.WeekStart != 1 {
		t.Fatal("expired session committed General settings")
	}
	config, err := s.ConfigureRemoteMCP(ctx, contractSite, 0, true, sha256.Sum256([]byte("general-config")))
	must(err)
	oauth := issueAnalyticsOAuth(t, ctx, s, admin, config, "getGeneralSettings", "setGeneralSettings")
	a, err := s.LookupRemoteMCPOperation(ctx, oauth.authority, "setGeneralSettings")
	must(err)
	changed, err := s.WriteOperationGeneralSettings(ctx, a, 1, settings)
	must(err)
	if changed.Settings.Version != 2 {
		t.Fatal("OAuth General CAS lost")
	}
	must(s.FenceOperationRelease(ctx, changed.Release))
	// The delegated grant expires before the approving session: commit uses the earlier deadline.
	s.provisionHook = func(point string) error {
		if point == "general-settings-operation:before-commit" {
			now = sharedMCPClock.Add(16 * time.Minute)
		}
		return nil
	}
	settings.WeekStart = 2
	_, err = s.WriteOperationGeneralSettings(ctx, a, 2, settings)
	denied(err)
	s.provisionHook = nil
	now = sharedMCPClock
	current, err = s.SiteGeneral(ctx, contractSite)
	must(err)
	if current.Version != 2 || current.WeekStart != 0 {
		t.Fatal("expired delegated grant committed General settings")
	}
	must(s.RevokeAgentConnection(ctx, admin, oauth.id))
	denied(s.FenceOperationRelease(ctx, changed.Release))
	key.Operation = "getGeneralSettings"
	release, err := s.PrepareSiteOperation(ctx, key, key.Operation)
	must(err)
	_, err = s.RevokePersonalKey(ctx, admin, key.KeyID, 1)
	must(err)
	denied(s.FenceOperationRelease(ctx, release))
	// Losing live operator rights fences even a previously authorized session read.
	release, err = s.PrepareSiteOperation(ctx, OperationAuthority(admin), "getGeneralSettings")
	must(err)
	backup := analyticsOperationSession(t, s, contractSite, "general-backup-admin", UserGrant{Role: "admin"}, false)
	_, err = s.SetManagedSiteUserGrant(ctx, contractSite, backup.ActorID, admin.ActorID, 1, UserGrant{Role: "editor"})
	must(err)
	denied(s.FenceOperationRelease(ctx, release))
}

// Both callers observe version zero before either inserts. Native storage wins;
// the delegated write must return a fenced conflict rather than an aborted TX.
func TestGeneralSettingsConcurrentFirstSaveContract(t *testing.T) {
	parent, s, _, _ := contractStore(t, false)
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	admin := analyticsOperationSession(t, s, contractSite, "general-first-save-admin", UserGrant{Role: "admin"}, true)
	nativeReady, delegatedReady := make(chan struct{}), make(chan struct{})
	nativeGo, delegatedGo := make(chan struct{}), make(chan struct{})
	var arrivals atomic.Int32
	s.provisionHook = func(point string) error {
		if point != "site-general:before-first-insert" {
			return nil
		}
		ready, resume := nativeReady, nativeGo
		if arrivals.Add(1) == 2 {
			ready, resume = delegatedReady, delegatedGo
		}
		close(ready)
		select {
		case <-resume:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	wait := func(ready <-chan struct{}) {
		t.Helper()
		select {
		case <-ready:
		case <-ctx.Done():
			t.Fatal("first-save barrier did not complete")
		}
	}
	nativeInput := DefaultSiteGeneralSettings()
	nativeInput.WeekStart = 0
	nativeInput.AdminEmail = "native-first@example.com"
	delegatedInput := DefaultSiteGeneralSettings().Delegated()
	delegatedInput.WeekStart = 2
	nativeResult := make(chan error, 1)
	go func() { _, err := s.SaveSiteGeneral(ctx, contractSite, 0, nativeInput); nativeResult <- err }()
	wait(nativeReady)
	type response struct {
		result OperationGeneralSettingsResult
		err    error
	}
	delegatedResult := make(chan response, 1)
	go func() {
		result, err := s.WriteOperationGeneralSettings(ctx, OperationAuthority(admin), 0, delegatedInput)
		delegatedResult <- response{result, err}
	}()
	wait(delegatedReady)
	close(nativeGo)
	select {
	case err := <-nativeResult:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("native first save did not finish")
	}
	close(delegatedGo)
	var reply response
	select {
	case reply = <-delegatedResult:
	case <-ctx.Done():
		t.Fatal("delegated first save did not finish")
	}
	s.provisionHook = nil
	if reply.err != nil {
		t.Fatal(reply.err)
	}
	if !reply.result.Conflict || reply.result.Release.Committed() || reply.result.Settings.Version != 1 || reply.result.Settings.WeekStart != 0 {
		t.Fatal("concurrent first save lost native CAS or current version")
	}
	if err := s.FenceOperationRelease(ctx, reply.result.Release); err != nil {
		t.Fatal(err)
	}
	current, err := s.SiteGeneral(ctx, contractSite)
	if err != nil || current.Version != 1 || current.WeekStart != 0 || current.AdminEmail != nativeInput.AdminEmail {
		t.Fatal("conflicting first save changed persisted settings", err)
	}
}

func TestGeneralSettingsPreservesSessionEmailContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	now := sharedMCPClock
	s.now = func() time.Time { return now }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	admin := analyticsOperationSession(t, s, contractSite, "general-email-admin", UserGrant{Role: "admin"}, true)
	issued, err := s.CreatePersonalKey(ctx, admin, "Date conventions", PersonalKeyPolicy{Capabilities: keyCapabilities([]string{"getGeneralSettings", "setGeneralSettings"}), ExpiresAt: now.Add(time.Hour)})
	must(err)
	_, digest, err := ParsePersonalKeyCredential(issued.Credential)
	must(err)
	key := OperationAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: admin.ActorID, ExpectedEpoch: admin.ExpectedEpoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: digest, Operation: "setGeneralSettings"}
	native := DefaultSiteGeneralSettings()
	native.AdminEmail = "first-operator@example.com"
	initial, err := s.WriteSessionGeneralSettings(ctx, OperationAuthority(admin), 0, native)
	must(err)
	if initial.Settings.AdminEmail != native.AdminEmail || initial.Settings.Version != 1 {
		t.Fatal("session lost native email control")
	}
	input := native.Delegated()
	input.TimeZone = "Europe/Kyiv"
	saved, err := s.WriteOperationGeneralSettings(ctx, key, 1, input)
	must(err)
	if saved.Settings.Version != 2 {
		t.Fatal("delegated CAS did not advance")
	}
	check := func(email string, version int64) {
		t.Helper()
		current, err := s.SiteGeneral(ctx, contractSite)
		must(err)
		if current.AdminEmail != email || current.Version != version {
			t.Fatal("delegated date conventions changed current native email")
		}
	}
	check(native.AdminEmail, 2)
	native.TimeZone = input.TimeZone
	native.AdminEmail = "current-operator@example.com"
	updated, err := s.WriteSessionGeneralSettings(ctx, OperationAuthority(admin), 2, native)
	must(err)
	if updated.Settings.Version != 3 || updated.Settings.AdminEmail != native.AdminEmail {
		t.Fatal("native session cannot change email")
	}
	stale, err := s.WriteOperationGeneralSettings(ctx, key, 2, input)
	must(err)
	if !stale.Conflict || stale.Settings.Version != 3 {
		t.Fatal("native email update did not participate in same CAS")
	}
	input.WeekStart = 0
	saved, err = s.WriteOperationGeneralSettings(ctx, key, 3, input)
	must(err)
	check(native.AdminEmail, 4)
	same, err := s.WriteOperationGeneralSettings(ctx, key, 4, input)
	must(err)
	if same.Settings.Version != 4 {
		t.Fatal("email-preserving no-op advanced version")
	}
	for _, dto := range []DelegatedGeneralSettings{saved.Settings, stale.Settings, same.Settings} {
		body, err := json.Marshal(dto)
		must(err)
		if strings.Contains(string(body), "admin_email") || strings.Contains(string(body), "operator@example.com") {
			t.Fatal("delegated typed DTO contains administration email")
		}
	}
	if _, err := s.WriteSessionGeneralSettings(ctx, key, 4, native); err == nil {
		t.Fatal("machine authority selected full session mutation")
	}
	must(s.VerifyPersonalKeys(ctx))
}

func TestPendingAdminEmailContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	admin := analyticsOperationSession(t, s, contractSite, "email-change-admin", UserGrant{Role: "admin"}, true)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	draft := DefaultSiteGeneralSettings()
	draft.AdminEmail = "old@example.org"
	saved, err := s.SaveSiteGeneral(ctx, contractSite, 0, draft)
	must(err)
	_, err = s.SaveMailSettings(ctx, contractSite, admin.ActorID, 0, MailSettings{NotificationSender: "sender@example.org", Locale: "en"})
	must(err)
	write := func(action, code string) {
		t.Helper()
		result, err := s.ChangeSessionGeneralSettings(ctx, OperationAuthority(admin), saved.Version, draft, AdminEmailChange{Action: action, Code: code})
		must(err)
		if result.Conflict || result.Settings.Version != saved.Version+1 {
			t.Fatal("pending changes must advance the General settings revision")
		}
		saved = result.Settings
		draft = saved
	}
	checkNotice := func(ref, recipient string) {
		t.Helper()
		must(s.runWrite(ctx, func(tx *sql.Tx) error {
			return s.notifySiteTx(ctx, tx, contractSite, notice{key: templates.SiteUserCreated, ref: ref,
				values: map[string]string{"username": "example", "role": "editor", "actor": "operator"}})
		}))
		var count int
		must(s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM mail_intents WHERE site_id=? AND recipient=? AND initiating_action=?"),
			s.id(contractSite), recipient, templates.SiteUserCreated).Scan(&count))
		if count != 1 {
			t.Fatal("notice did not reach the expected mailbox")
		}
	}
	draft.AdminEmail = "new@example.org"
	write("", "")
	if saved.AdminEmail != "old@example.org" || saved.PendingAdminEmail != "new@example.org" {
		t.Fatal("pending address replaced the active one")
	}
	checkNotice("before", "old@example.org")
	var body string
	must(s.db.QueryRowContext(ctx, s.bind("SELECT message_body FROM mail_intents WHERE site_id=? AND initiating_action=?"),
		s.id(contractSite), "admin-email-confirmation").Scan(&body))
	code := body[strings.LastIndex(body, "\n")+1:]
	write("resend", "")
	if _, err := s.ChangeSessionGeneralSettings(ctx, OperationAuthority(admin), saved.Version, draft, AdminEmailChange{Action: "confirm", Code: code}); err != ErrInvalid {
		t.Fatal("a superseded code was accepted")
	}
	write("cancel", "")
	if saved.PendingAdminEmail != "" || saved.AdminEmail != "old@example.org" {
		t.Fatal("cancel should clear only the pending address")
	}
	draft.AdminEmail = "confirmed@example.org"
	write("", "")
	must(s.db.QueryRowContext(ctx, s.bind("SELECT message_body FROM mail_intents WHERE site_id=? AND recipient=?"),
		s.id(contractSite), "confirmed@example.org").Scan(&body))
	write("confirm", body[strings.LastIndex(body, "\n")+1:])
	if saved.PendingAdminEmail != "" || saved.AdminEmail != "confirmed@example.org" {
		t.Fatal("confirmation did not activate the new address")
	}
	checkNotice("after", "confirmed@example.org")
}
