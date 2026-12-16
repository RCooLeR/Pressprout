package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/mail/templates"
)

type queuedNotice struct {
	to, action, subject, body, locale string
}

func queuedNotices(t *testing.T, ctx context.Context, store *Store, site uuid.UUID, action string) []queuedNotice {
	t.Helper()
	rows, err := store.db.QueryContext(ctx, store.bind(`SELECT recipient,initiating_action,subject,message_body,locale FROM mail_intents
		WHERE site_id=? AND initiating_action=? ORDER BY mail_id`), store.id(site), action)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var notices []queuedNotice
	for rows.Next() {
		var n queuedNotice
		if err := rows.Scan(&n.to, &n.action, &n.subject, &n.body, &n.locale); err != nil {
			t.Fatal(err)
		}
		notices = append(notices, n)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return notices
}

// TestNotificationContract covers the notification settings, each account's
// notification choices, the notifications queued in the transaction of their
// change (new account, role change, authenticator reset, recovery address
// change, sign-in from a new browser, review request, publication), the
// command-line audit with a nil actor.
func TestNotificationContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, other := uuid.New(), uuid.New()
	owner, err := store.CreateSiteUser(ctx, site, "notify-owner", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)

	// Without a sender nothing is queued.
	_, err = store.CreateSiteUser(ctx, site, "notify-quiet", "fixture-verifier", UserGrant{Role: "editor"}, false)
	must(err)
	if got := queuedNotices(t, ctx, store, site, templates.SiteUserCreated); len(got) != 0 {
		t.Fatalf("notification without a sender: %+v", got)
	}

	// Settings: validation, versions, site isolation.
	if settings, err := store.MailSettings(ctx, site); err != nil || settings.Version != 0 || settings.Locale != "en" {
		t.Fatalf("unsaved settings: %+v %v", settings, err)
	}
	for _, bad := range []MailSettings{
		{NotificationSender: "not an address", Locale: "en"},
		{NotificationSender: "notify@example.test", DeskOrigin: "https://desk.example.test/admin", Locale: "en"},
		{NotificationSender: "notify@example.test", Locale: "not a tag"},
	} {
		if _, err := store.SaveMailSettings(ctx, site, owner, 0, bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid settings %+v: %v", bad, err)
		}
	}
	settings, err := store.SaveMailSettings(ctx, site, owner, 0, MailSettings{NotificationSender: "notify@example.test",
		DeskOrigin: "https://desk.example.test", Locale: "uk"})
	if err != nil || settings.Version != 1 || settings.UpdatedBy == nil || *settings.UpdatedBy != owner {
		t.Fatalf("saved settings: %+v %v", settings, err)
	}
	if _, err := store.SaveMailSettings(ctx, site, owner, 0, settings); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale settings save: %v", err)
	}
	if same, err := store.SaveMailSettings(ctx, site, uuid.Nil, 1, settings); err != nil || same.Version != 1 {
		t.Fatalf("unchanged settings save: %+v %v", same, err)
	}
	if foreign, err := store.MailSettings(ctx, other); err != nil || foreign.Version != 0 {
		t.Fatalf("settings crossed sites: %+v %v", foreign, err)
	}

	// Site notifications need the administration address.
	writer, err := store.CreateSiteUser(ctx, site, "notify-writer", "fixture-verifier", UserGrant{Role: "editor"}, false)
	must(err)
	if got := queuedNotices(t, ctx, store, site, templates.SiteUserCreated); len(got) != 0 {
		t.Fatalf("site notification without an administration address: %+v", got)
	}
	general := DefaultSiteGeneralSettings()
	general.AdminEmail = "admin@example.test"
	_, err = store.SaveSiteGeneral(ctx, site, 0, general)
	must(err)
	reviewer, err := store.CreateSiteUser(ctx, site, "notify-reviewer", "fixture-verifier", UserGrant{Role: "publisher"}, false)
	must(err)
	created := queuedNotices(t, ctx, store, site, templates.SiteUserCreated)
	if len(created) != 1 || created[0].to != "admin@example.test" || created[0].locale != "uk" ||
		!strings.Contains(created[0].body, "notify-reviewer") || !strings.Contains(created[0].body, templates.CommandLineActor) {
		t.Fatalf("user created notice: %+v", created)
	}
	must(store.ChangeSiteUserGrant(ctx, site, "notify-reviewer", UserGrant{Role: "editor"}))
	must(store.ChangeSiteUserGrant(ctx, site, "notify-reviewer", UserGrant{Role: "editor", Locale: "en"}))
	must(store.ChangeSiteUserGrant(ctx, site, "notify-reviewer", UserGrant{Role: "publisher"}))
	changed := queuedNotices(t, ctx, store, site, templates.SiteRoleChanged)
	if len(changed) != 2 || !strings.Contains(changed[0].body, "publisher") || !strings.Contains(changed[0].body, "editor") {
		t.Fatalf("role changed notices (a scope change alone is none): %+v", changed)
	}

	// Recovery address changes tell the previous address; the command is audited with a nil actor.
	must(store.SetRecoveryEmail(ctx, site, "notify-writer", "writer-old@example.test"))
	must(store.SetRecoveryEmail(ctx, site, "notify-writer", "writer-new@example.test"))
	must(store.SetRecoveryEmail(ctx, site, "notify-writer", ""))
	previous := queuedNotices(t, ctx, store, site, templates.RecoveryEmailChanged)
	if len(previous) != 2 || previous[0].to != "writer-old@example.test" || previous[1].to != "writer-new@example.test" ||
		previous[0].locale != "en" || !strings.Contains(previous[0].body, "notify-writer") {
		t.Fatalf("recovery address change notices: %+v", previous)
	}
	var nilActorAudits int
	must(store.db.QueryRowContext(ctx, store.bind(`SELECT COUNT(*) FROM site_account_audit WHERE site_id=? AND user_id=? AND actor_id IS NULL
		AND action IN (?,?)`), store.id(site), store.id(writer), AuditRecoveryEmailConfirmed, AuditRecoveryEmailRemoved).Scan(&nilActorAudits))
	if nilActorAudits != 3 {
		t.Fatalf("recovery address command audits: %d", nilActorAudits)
	}
	must(store.SetRecoveryEmail(ctx, site, "notify-writer", "writer@example.test"))

	// Command-line role definitions and federation links are audited with a nil actor.
	_, err = store.SetSiteRole(ctx, site, "custom:notify-desk", "Desk", []string{"seo"}, 0)
	must(err)
	_, err = store.SetSiteRole(ctx, site, "custom:notify-desk", "Desk editors", []string{"content", "seo"}, 1)
	must(err)
	must(store.LinkFederatedIdentity(ctx, site, writer, "https://issuer.example.test", "writer-subject"))
	must(store.UnlinkFederatedIdentity(ctx, site, writer, "https://issuer.example.test", "writer-subject"))
	for action, want := range map[string]int{AuditRoleCreated: 1, AuditRoleUpdated: 1, AuditFederationLinked: 1, AuditFederationUnlinked: 1} {
		var count int
		must(store.db.QueryRowContext(ctx, store.bind(`SELECT COUNT(*) FROM site_account_audit WHERE site_id=? AND actor_id IS NULL AND action=?`),
			store.id(site), action).Scan(&count))
		if count != want {
			t.Fatalf("command audit %s: %d", action, count)
		}
	}
	var details string
	must(store.db.QueryRowContext(ctx, store.bind(`SELECT details FROM site_account_audit WHERE site_id=? AND action=?`),
		store.id(site), AuditRoleUpdated).Scan(&details))
	var role RoleAuditDetails
	must(json.Unmarshal([]byte(details), &role))
	if role.PreviousLabel != "Desk" || role.Label != "Desk editors" || len(role.Capabilities) != 2 {
		t.Fatalf("role update audit details: %+v", role)
	}

	// Account choices: validation, canonical order, address and switches.
	for _, bad := range []AccountNotifications{
		{Email: "not an address"}, {Locale: "not a tag"}, {Off: []string{templates.PasswordReset}},
		{Off: []string{templates.ReviewRequested, templates.ReviewRequested}},
	} {
		if _, err := store.SaveAccountNotifications(ctx, site, writer, 0, bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid choices %+v: %v", bad, err)
		}
	}
	prefs, err := store.SaveAccountNotifications(ctx, site, writer, 0, AccountNotifications{Email: "writer-news@example.test", Locale: "pl",
		Off: []string{templates.ContentPublished, templates.NewDeviceSignIn}})
	if err != nil || prefs.Version != 1 || prefs.Preferences.Off[0] != templates.NewDeviceSignIn {
		t.Fatalf("saved choices: %+v %v", prefs, err)
	}
	if same, err := store.SaveAccountNotifications(ctx, site, writer, 1, AccountNotifications{Email: "writer-news@example.test", Locale: "pl",
		Off: []string{templates.NewDeviceSignIn, templates.ContentPublished}}); err != nil || same.Version != 1 {
		t.Fatalf("unchanged choices in another order: %+v %v", same, err)
	}
	prefs, err = store.SaveAccountNotifications(ctx, site, writer, 1, AccountNotifications{Email: "writer-news@example.test", Locale: "pl"})
	must(err)
	if read, err := store.AccountNotificationsOf(ctx, site, writer); err != nil || read.Version != 2 || !read.Preferences.Wants(templates.ContentPublished) {
		t.Fatalf("read choices: %+v %v", read, err)
	}

	// Sign-in from a new browser: the first remembered browser is not news;
	// a second one is; the same one again is not.
	device := func(seed byte) context.Context {
		var digest [32]byte
		digest[0] = seed
		return WithSignInDevice(ctx, SignInDevice{Digest: digest, Address: "203.0.113.24", Browser: "Firefox · Linux"})
	}
	session := func(ctx context.Context, seed byte) {
		t.Helper()
		var token [32]byte
		token[0], token[1] = seed, byte(time.Now().UnixNano())
		credential, err := store.SiteUserCredential(context.Background(), site, "notify-writer")
		must(err)
		must(store.CreateUserSession(ctx, site, writer, credential.Version, token, time.Now().Add(time.Hour)))
	}
	session(device(1), 1)
	session(device(1), 2)
	if got := queuedNotices(t, ctx, store, site, templates.NewDeviceSignIn); len(got) != 0 {
		t.Fatalf("first browser reported as new: %+v", got)
	}
	session(device(2), 3)
	session(ctx, 4)
	alerts := queuedNotices(t, ctx, store, site, templates.NewDeviceSignIn)
	if len(alerts) != 1 || alerts[0].to != "writer-news@example.test" || alerts[0].locale != "pl" ||
		!strings.Contains(alerts[0].body, "203.0.113.24") || !strings.Contains(alerts[0].body, "Firefox · Linux") {
		t.Fatalf("new browser notice: %+v", alerts)
	}
	var devices int
	must(store.db.QueryRowContext(ctx, store.bind(`SELECT COUNT(*) FROM site_user_devices WHERE site_id=? AND user_id=?`),
		store.id(site), store.id(writer)).Scan(&devices))
	if devices != 2 {
		t.Fatalf("remembered browsers: %d", devices)
	}
	if more, err := store.PruneSignInDevices(ctx, site); err != nil || more {
		t.Fatalf("prune fresh browsers: %v %v", more, err)
	}

	// Review requests go to the chosen reviewer, or to every eligible one;
	// publications by someone else go to the owner.
	must(store.SetRecoveryEmail(ctx, site, "notify-reviewer", "reviewer@example.test"))
	kind, article := uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "contract", Key: "notify", Label: "Notify"}))
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: kind, ContentID: article, OwnerID: writer, EditorID: writer,
		Locale: "en", Title: "Seed library", Body: []byte("[]")})
	must(err)
	_, err = store.SubmitEditorialReview(ctx, EditorialReviewRequest{SiteID: site, ContentID: article, ActorID: writer,
		Revision: draft.Revision, ExpectedVersion: draft.Version, Note: "Please review."})
	must(err)
	requests := queuedNotices(t, ctx, store, site, templates.ReviewRequested)
	if len(requests) != 1 || requests[0].to != "reviewer@example.test" || !strings.Contains(requests[0].subject, "Seed library") ||
		!strings.Contains(requests[0].body, "https://desk.example.test/admin/articles/"+article.String()) {
		t.Fatalf("review request notices: %+v", requests)
	}
	_, err = store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: article, ActorID: owner,
		ExpectedVersion: draft.Version}, Revision: draft.Revision, HostID: contractHost, Path: "/en/notify-seed", Visibility: "public"})
	if errors.Is(err, ErrReviewRequired) {
		_, err = store.DecideEditorialReview(ctx, EditorialReviewDecision{SiteID: site, ContentID: article, ActorID: reviewer,
			Revision: draft.Revision, ExpectedVersion: 1, Decision: "approved", Note: "Fine."})
		must(err)
		_, err = store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: article, ActorID: owner,
			ExpectedVersion: draft.Version}, Revision: draft.Revision, HostID: contractHost, Path: "/en/notify-seed", Visibility: "public"})
	}
	must(err)
	published := queuedNotices(t, ctx, store, site, templates.ContentPublished)
	if len(published) != 1 || published[0].to != "writer-news@example.test" || !strings.Contains(published[0].body, "/en/notify-seed") ||
		!strings.Contains(published[0].body, "notify-owner") {
		t.Fatalf("publication notices: %+v", published)
	}

	decisions := queuedNotices(t, ctx, store, site, templates.ReviewDecided)
	if len(decisions) != 1 || decisions[0].to != "writer-news@example.test" || !strings.Contains(decisions[0].body, article.String()+"?review=1") {
		t.Fatalf("review decision notices: %+v", decisions)
	}
	feedback, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: writer, EditorID: writer,
		Locale: "en", Title: "Second story", Body: []byte("[]")})
	must(err)
	_, err = store.SubmitEditorialReview(ctx, EditorialReviewRequest{SiteID: site, ContentID: feedback.ContentID, ActorID: writer,
		Revision: feedback.Revision, ExpectedVersion: feedback.Version})
	must(err)
	decision := EditorialReviewDecision{SiteID: site, ContentID: feedback.ContentID, ActorID: reviewer,
		Revision: feedback.Revision, ExpectedVersion: 1, Decision: "changes_requested", Note: "Please revise."}
	_, err = store.DecideEditorialReview(ctx, decision)
	must(err)
	if _, err = store.DecideEditorialReview(ctx, decision); !errors.Is(err, ErrReviewStale) {
		t.Fatalf("stale review: %v", err)
	}
	if got := queuedNotices(t, ctx, store, site, templates.ReviewDecided); len(got) != 2 {
		t.Fatalf("expected one notice per decision: %+v", got)
	}

	// Replaying a scheduled launch sends one notice to this article's follower.
	moved, err := store.MailSettings(ctx, site)
	must(err)
	moved.DeskOrigin = "https://new.example.test"
	_, err = store.SaveMailSettings(ctx, site, owner, moved.Version, moved)
	must(err)
	_, err = store.SaveAccountNotifications(ctx, site, reviewer, 0, AccountNotifications{Locale: "uk"})
	must(err)
	must(store.SetPublicationSubscription(ctx, site, article, reviewer, true))
	must(store.SetPublicationSubscription(ctx, site, article, reviewer, true))
	if following, err := store.PublicationSubscription(ctx, site, article, reviewer); err != nil || !following {
		t.Fatalf("read subscription: %t, %v", following, err)
	}
	launch := func(id uuid.UUID, generation int64) {
		must(store.runWrite(ctx, func(tx *sql.Tx) error {
			return store.notifyPublishedTx(ctx, tx, PublishedItem{SiteID: site, ContentID: id, Title: "Seed library", Locale: "en", Path: "/en/seed", Generation: generation}, owner, true)
		}))
	}
	launch(feedback.ContentID, 2)
	launch(article, 2)
	launch(article, 2)
	must(store.SetPublicationSubscription(ctx, site, article, reviewer, false))
	launch(article, 3)
	count := 0
	for _, n := range queuedNotices(t, ctx, store, site, templates.ContentPublished) {
		if n.to == "reviewer@example.test" {
			count++
			if n.locale != "uk" || !strings.Contains(n.body, moved.DeskOrigin+"/admin/articles/"+article.String()) {
				t.Fatalf("unexpected follower notice: %+v", n)
			}
		}
	}
	if count != 1 {
		t.Fatalf("got %d follower notices, want 1", count)
	}

	// Turning a notification off stops it; erasure forgets choices and browsers.
	_, err = store.SaveAccountNotifications(ctx, site, writer, prefs.Version, AccountNotifications{Off: []string{templates.NewDeviceSignIn}})
	must(err)
	session(device(3), 5)
	if got := queuedNotices(t, ctx, store, site, templates.NewDeviceSignIn); len(got) != 1 {
		t.Fatalf("notification sent after it was turned off: %+v", got)
	}
}

// TestMailRecipientSearchContract covers recipient digests, search by
// address, failed messages kept for an operator resend, pruning after the
// retention window, the site's routes document and the guarded downgrades.
func TestMailRecipientSearchContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, other, operator := uuid.New(), uuid.New(), uuid.New()
	cleanupMailFixture(t, ctx, store, site, other)
	intent := func(siteID uuid.UUID, key, to string) MailIntent {
		return MailIntent{SiteID: siteID, Key: key, From: "sender@example.test", To: to, Subject: "Search fixture",
			Body: "Private body", Locale: "en", Template: "fixture.v1", Action: "fixture.search"}
	}
	plain, err := store.EnqueueMail(ctx, intent(site, "no-key", "reader@example.test"))
	must(err)
	if _, err := store.ListMailLog(ctx, site, MailLogFilter{Recipient: "reader@example.test", Limit: 10}); !errors.Is(err, ErrMailSearchUnavailable) {
		t.Fatalf("search without a key: %v", err)
	}
	var raw [32]byte
	copy(raw[:], "notify-security-contract-key-000")
	store.UseMailSearchKey(NewMailSearchKey(raw))
	first, err := store.EnqueueMail(ctx, intent(site, "with-key", "Reader@Example.test"))
	must(err)
	_, err = store.EnqueueMail(ctx, intent(site, "someone-else", "other@example.test"))
	must(err)
	foreign, err := store.EnqueueMail(ctx, intent(other, "foreign", "reader@example.test"))
	must(err)
	found, err := store.ListMailLog(ctx, site, MailLogFilter{Recipient: " reader@EXAMPLE.test ", Limit: 10})
	if err != nil || len(found.Items) != 1 || found.Items[0].ID != first.ID {
		t.Fatalf("search by address: %+v %v (plain %s, foreign %s)", found, err, plain.ID, foreign.ID)
	}
	if _, err := store.ListMailLog(ctx, site, MailLogFilter{Recipient: "not an address", Limit: 10}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("search with text: %v", err)
	}

	// A failed message keeps its data for a resend until retain_until.
	claim, err := store.ClaimMailWithRoute(ctx, site, first.ID, func(string, int) string { return "primary" })
	must(err)
	failed, err := store.FinishMail(ctx, claim, "failed", "smtp_550")
	must(err)
	detail, err := store.MailDetail(ctx, site, first.ID)
	if err != nil || failed.State != "failed" || !detail.Resendable {
		t.Fatalf("failed message detail: %+v %+v %v", failed, detail, err)
	}
	if _, err := store.ResendFailedMail(ctx, site, first.ID, operator, 1, false); !errors.Is(err, ErrInvalid) {
		t.Fatalf("resend without accepting a duplicate: %v", err)
	}
	if _, err := store.ResendFailedMail(ctx, site, first.ID, operator, 2, true); !errors.Is(err, ErrConflict) {
		t.Fatalf("resend with a stale attempt count: %v", err)
	}
	if _, err := store.ResendFailedMail(ctx, other, first.ID, operator, 1, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("resend across sites: %v", err)
	}
	queued, err := store.ResendFailedMail(ctx, site, first.ID, operator, 1, true)
	if err != nil || queued.State != "queued" || queued.Code != "operator_resend" {
		t.Fatalf("resend: %+v %v", queued, err)
	}
	if _, err := store.ResendFailedMail(ctx, site, first.ID, operator, 1, true); !errors.Is(err, ErrConflict) {
		t.Fatalf("second resend: %v", err)
	}
	detail, err = store.MailDetail(ctx, site, first.ID)
	if err != nil || len(detail.Decisions) != 1 || detail.Decisions[0].Resolution != "resend" || *detail.Decisions[0].ActorID != operator {
		t.Fatalf("resend decision: %+v %v", detail.Decisions, err)
	}
	claim, err = store.ClaimMailWithRoute(ctx, site, first.ID, func(string, int) string { return "primary" })
	must(err)
	if claim.Intent.To != "Reader@Example.test" || claim.Intent.Body != "Private body" {
		t.Fatalf("resent claim lost its data: %+v", claim.Intent)
	}
	_, err = store.FinishMail(ctx, claim, "failed", "smtp_550")
	must(err)

	// After retain_until the worker drops the data and the digest.
	_, err = store.db.ExecContext(ctx, store.bind(`UPDATE mail_intents SET retain_until=? WHERE site_id=?`), time.Now().Add(-time.Minute).UTC(), store.id(site))
	must(err)
	if _, err := store.PruneMail(ctx, site); err != nil {
		t.Fatal(err)
	}
	var recipient, body string
	var digest sql.NullString
	must(store.db.QueryRowContext(ctx, store.bind(`SELECT recipient,message_body,recipient_digest FROM mail_intents WHERE site_id=? AND mail_id=?`),
		store.id(site), store.id(first.ID)).Scan(&recipient, &body, &digest))
	if recipient != "" || body != "" || digest.Valid {
		t.Fatalf("expired failed message kept data: %q %q %v", recipient, body, digest)
	}
	if found, err := store.ListMailLog(ctx, site, MailLogFilter{Recipient: "reader@example.test", Limit: 10}); err != nil || len(found.Items) != 0 {
		t.Fatalf("search after the retention window: %+v %v", found, err)
	}

	// Routes document: versions, objects only, removal, site isolation.
	if routes, err := store.MailRoutes(ctx, site); err != nil || routes.Version != 0 {
		t.Fatalf("unsaved routes: %+v %v", routes, err)
	}
	document := []byte(`{"version":1,"default":"primary","connections":{"primary":{"address":"smtp.example.test:587","username":"mailer","password_file":"/run/secrets/smtp"}}}`)
	for _, bad := range [][]byte{[]byte(`[]`), []byte(`"text"`), []byte(`{`)} {
		if _, err := store.SaveMailRoutes(ctx, site, operator, 0, bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid routes %s: %v", bad, err)
		}
	}
	saved, err := store.SaveMailRoutes(ctx, site, operator, 0, document)
	if err != nil || saved.Version != 1 {
		t.Fatalf("saved routes: %+v %v", saved, err)
	}
	if version, err := store.MailRoutesVersion(ctx, site); err != nil || version != 1 {
		t.Fatalf("routes version: %d %v", version, err)
	}
	if _, err := store.SaveMailRoutes(ctx, site, operator, 0, document); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale routes save: %v", err)
	}
	if same, err := store.SaveMailRoutes(ctx, site, operator, 1, document); err != nil || same.Version != 1 {
		t.Fatalf("unchanged routes save: %+v %v", same, err)
	}
	if foreign, err := store.MailRoutesVersion(ctx, other); err != nil || foreign != 0 {
		t.Fatalf("routes crossed sites: %d %v", foreign, err)
	}

	retained, err := store.EnqueueMail(ctx, intent(site, "retained", "kept@example.test"))
	must(err)
	if _, err := store.SaveMailRoutes(ctx, site, operator, 1, nil); err != nil {
		t.Fatalf("remove routes: %v", err)
	}
	if routes, err := store.MailRoutes(ctx, site); err != nil || routes.Version != 0 {
		t.Fatalf("removed routes: %+v %v (%s)", routes, err, retained.ID)
	}
}

// TestSecurityEventsContract covers persisted refusals with full addresses,
// temporary IP blocks, pruning by the worker and the guarded downgrades.
func TestSecurityEventsContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, other := uuid.New(), uuid.New()
	operator, err := store.CreateSiteUser(ctx, site, "events-operator", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	now := time.Now().UTC().Truncate(time.Microsecond)
	blocked := SecurityEvent{ID: uuid.New(), Kind: SecurityEventBlocked, Address: "203.0.113.7", Scope: "203.0.113.0/24", Attempts: 3, FirstAt: now.Add(-time.Minute), LastAt: now.Add(-50 * time.Second)}
	limited := SecurityEvent{ID: uuid.New(), Kind: SecurityEventRateLimited, Address: "2001:db8::1", Scope: "source", Attempts: 1, FirstAt: now.Add(-40 * time.Second), LastAt: now.Add(-40 * time.Second)}
	locked := SecurityEvent{ID: uuid.New(), Kind: SecurityEventLockedOut, Address: "198.51.100.9", Scope: "account", Attempts: 2, FirstAt: now.Add(-30 * time.Second), LastAt: now.Add(-20 * time.Second)}
	for _, bad := range []SecurityEvent{
		{ID: uuid.New(), Kind: "other", Address: "203.0.113.7", Attempts: 1, FirstAt: now, LastAt: now},
		{ID: uuid.New(), Kind: SecurityEventBlocked, Address: "203.0.113.0/24", Attempts: 1, FirstAt: now, LastAt: now},
		{ID: uuid.New(), Kind: SecurityEventBlocked, Address: "203.0.113.7", Attempts: 0, FirstAt: now, LastAt: now},
		{ID: uuid.New(), Kind: SecurityEventBlocked, Address: "203.0.113.7", Attempts: 1, FirstAt: now, LastAt: now.Add(-time.Second)},
	} {
		if err := store.RecordSecurityEvents(ctx, site, []SecurityEvent{bad}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid event %+v: %v", bad, err)
		}
	}
	must(store.RecordSecurityEvents(ctx, site, []SecurityEvent{blocked, limited, locked}))
	again := blocked
	again.Attempts, again.FirstAt, again.LastAt = 2, now.Add(-10*time.Second), now.Add(-5*time.Second)
	must(store.RecordSecurityEvents(ctx, site, []SecurityEvent{again}))
	must(store.RecordSecurityEvents(ctx, other, []SecurityEvent{{ID: uuid.New(), Kind: SecurityEventBlocked, Address: "192.0.2.1", Scope: "192.0.2.0/24",
		Attempts: 1, FirstAt: now, LastAt: now}}))
	events, err := store.SecurityEvents(ctx, site, SecurityEventQuery{Limit: 10})
	if err != nil || len(events) != 3 || events[0].ID != blocked.ID || events[0].Attempts != 5 || !events[0].FirstAt.Equal(blocked.FirstAt) ||
		events[0].Address != "203.0.113.7" {
		t.Fatalf("events: %+v %v", events, err)
	}
	if page, err := store.SecurityEvents(ctx, site, SecurityEventQuery{Limit: 1, Before: &SecurityEventCursor{LastAt: events[0].LastAt, ID: events[0].ID}}); err != nil ||
		len(page) != 1 || page[0].ID != locked.ID {
		t.Fatalf("next page: %+v %v", page, err)
	}
	if byKind, err := store.SecurityEvents(ctx, site, SecurityEventQuery{Kind: SecurityEventRateLimited, Limit: 10}); err != nil || len(byKind) != 1 || byKind[0].ID != limited.ID {
		t.Fatalf("by kind: %+v %v", byKind, err)
	}
	if byAddress, err := store.SecurityEvents(ctx, site, SecurityEventQuery{Address: "2001:DB8::1", Limit: 10}); err != nil || len(byAddress) != 1 {
		t.Fatalf("by address: %+v %v", byAddress, err)
	}
	if _, err := store.SecurityEvents(ctx, site, SecurityEventQuery{Address: "not an address", Limit: 10}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("filter with text: %v", err)
	}
	totals, err := store.SecurityEventTotals(ctx, site, now.Add(-time.Hour))
	if err != nil || totals[SecurityEventBlocked] != 5 || totals[SecurityEventRateLimited] != 1 || totals[SecurityEventLockedOut] != 2 {
		t.Fatalf("totals: %+v %v", totals, err)
	}

	// Temporary blocks: blocks only, hidden once expired, removed by the worker.
	network := netip.MustParsePrefix("198.51.100.0/24")
	if _, err := store.AddIPRule(ctx, site, operator, netip.MustParsePrefix("192.0.2.0/24"), "allow", "", time.Hour); !errors.Is(err, ErrInvalid) {
		t.Fatalf("temporary allow entry: %v", err)
	}
	temporary, err := store.AddIPRule(ctx, site, operator, network, "block", "Brute force", 24*time.Hour)
	if err != nil || temporary.ExpiresAt == nil || temporary.ExpiresAt.Sub(temporary.CreatedAt) != 24*time.Hour {
		t.Fatalf("temporary block: %+v %v", temporary, err)
	}
	permanent, err := store.AddIPRule(ctx, site, operator, netip.MustParsePrefix("203.0.113.0/24"), "block", "", 0)
	must(err)
	rules, err := store.IPRules(ctx, site)
	if err != nil || len(rules) != 2 {
		t.Fatalf("rules: %+v %v", rules, err)
	}
	for _, rule := range rules {
		if (rule.ID == temporary.ID) != (rule.ExpiresAt != nil) {
			t.Fatalf("expiry of %s: %+v", rule.Network, rule.ExpiresAt)
		}
	}
	_, err = store.db.ExecContext(ctx, store.bind(`UPDATE security_ip_rules SET expires_at=? WHERE site_id=? AND rule_id=?`),
		now.Add(-time.Hour), store.id(site), store.id(temporary.ID))
	must(err)
	if rules, err := store.IPRules(ctx, site); err != nil || len(rules) != 1 || rules[0].ID != permanent.ID {
		t.Fatalf("expired block still listed: %+v %v", rules, err)
	}
	if again, err := store.AddIPRule(ctx, site, operator, network, "block", "", time.Hour); err != nil {
		t.Fatalf("block a network whose temporary block expired: %+v %v", again, err)
	}
	_, err = store.db.ExecContext(ctx, store.bind(`UPDATE security_ip_rules SET expires_at=? WHERE site_id=? AND network=?`),
		now.Add(-time.Hour), store.id(site), network.String())
	must(err)
	_, err = store.db.ExecContext(ctx, store.bind(`UPDATE security_events SET first_at=?,last_at=? WHERE site_id=? AND event_id=?`),
		now.Add(-SecurityEventRetention-time.Hour), now.Add(-SecurityEventRetention-time.Minute), store.id(site), store.id(locked.ID))
	must(err)
	if _, err := store.PruneSecurityEvents(ctx, site); err != nil {
		t.Fatal(err)
	}
	var expiredRules int
	must(store.db.QueryRowContext(ctx, store.bind(`SELECT COUNT(*) FROM security_ip_rules WHERE site_id=? AND expires_at IS NOT NULL`), store.id(site)).Scan(&expiredRules))
	if events, err := store.SecurityEvents(ctx, site, SecurityEventQuery{Limit: 10}); err != nil || len(events) != 2 || expiredRules != 0 {
		t.Fatalf("after pruning: %+v %d %v", events, expiredRules, err)
	}
}
