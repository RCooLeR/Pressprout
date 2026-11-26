package app

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/storage"
)

const previousReleaseRecoverySchema = 158

func seedPreviousReleaseRecovery(t *testing.T, previous, work string, run func(string, ...string) []byte) func(*testing.T, string, storage.Engine, string, uuid.UUID, *storage.Store) {
	t.Helper()
	const username = "upgrade-recovery-editor"
	const password = "Synthetic upgrade fixture password"
	secret := filepath.Join(work, "recovery-password.txt")
	if err := os.WriteFile(secret, []byte(password+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	site := demoType.SiteID
	args := []string{"--site-id", site.String(), "--username", username}
	run(previous, append([]string{"user", "create", "--role", "editor", "--password-file", secret}, args...)...)
	var prior struct {
		UserID uuid.UUID `json:"user_id"`
	}
	if err := json.Unmarshal(run(previous, append([]string{"user", "lookup"}, args...)...), &prior); err != nil || prior.UserID == uuid.Nil {
		t.Fatalf("prior CLI did not create a local recovery fixture account: %v", err)
	}
	return func(t *testing.T, current string, engine storage.Engine, credential string, host uuid.UUID, store *storage.Store) {
		identity := access.New(store)
		session, err := identity.SignIn(t.Context(), site, username, password)
		if err != nil {
			t.Fatal(err)
		}
		readAccount := func(mailbox string) {
			t.Helper()
			account, err := identity.ExportAccount(t.Context(), site, session.Token)
			if err != nil || account.UserID != prior.UserID || account.RecoveryEmail != mailbox {
				t.Fatalf("unexpected recovery enrollment for migrated account: %v", err)
			}
		}
		readAccount("")
		const mailbox = "rehearsal@example.test"
		mailboxFile := filepath.Join(work, "recovery-mailbox.txt")
		if err := os.WriteFile(mailboxFile, []byte(mailbox+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		output := run(current, append([]string{"user", "recovery-email", "--email-file", mailboxFile}, args...)...)
		if strings.Contains(string(output), mailbox) {
			t.Fatal("operator enrollment exposed the recovery address in command output")
		}
		readAccount(mailbox)
		desk := releaseDesk(t, current, engine, credential, host, session.Token)
		_, body := desk(http.MethodGet, "desk.example", "/api/v1/account-recovery", "", "", "", http.StatusOK)
		var recovery struct {
			Enabled *bool `json:"enabled"`
		}
		if err := json.Unmarshal(body, &recovery); err != nil || recovery.Enabled == nil || *recovery.Enabled {
			t.Fatalf("recovery was not disabled by default after upgrade: %v", err)
		}
		desk(http.MethodPost, "desk.example", "/api/v1/account-recovery/request", `{"username":"upgrade-recovery-editor"}`, "", "", http.StatusNotFound)
		t.Log("the prior account kept its identity and password, accepted fresh mailbox enrollment, and left self-service disabled by default")
	}
}

func seedPreviousReleasePendingRecovery(t *testing.T, previous, work string, engine storage.Engine, dsn, credential string,
	host uuid.UUID, db *sql.DB, run func(string, ...string) []byte) func(*testing.T, string, *storage.Store) {
	t.Helper()
	ctx, site := t.Context(), demoType.SiteID
	require := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	file := func(name, contents string) string {
		t.Helper()
		path := filepath.Join(work, name)
		require(os.WriteFile(path, []byte(contents), 0600))
		return path
	}
	const username, mailbox = "upgrade-pending-editor", "rehearsal-pending@example.test"
	const sender = "desk@example.test"
	password := uuid.NewString()
	var key [32]byte
	rand.Read(key[:])
	serveFlags := []string{"--account-recovery-from", sender, "--account-recovery-key-file", file("pending-key", hex.EncodeToString(key[:]))}
	accountArgs := []string{"--site-id", site.String(), "--username", username}
	run(previous, append([]string{"user", "create", "--role", "admin", "--password-file", file("pending-password", password)}, accountArgs...)...)
	output := run(previous, append([]string{"user", "recovery-email", "--email-file", file("pending-mailbox", mailbox)}, accountArgs...)...)
	if strings.Contains(string(output), mailbox) {
		t.Fatal("prior operator enrollment exposed the recovery address")
	}
	prior, err := storage.Open(ctx, engine, dsn)
	require(err)
	defer prior.Close()
	var session string
	if !t.Run("prior_binary_enrolls_and_queues_recovery", func(t *testing.T) {
		call := releaseDesk(t, previous, engine, credential, host, "", serveFlags...)
		login, err := json.Marshal(map[string]string{"username": username, "password": password})
		if err != nil {
			t.Fatal(err)
		}
		headers, _ := call(http.MethodPost, "desk.example", "/api/v1/session", string(login), "", "", http.StatusOK)
		response := http.Response{Header: headers}
		for _, cookie := range response.Cookies() {
			if cookie.Name == "__Host-pressprout" {
				session = cookie.Value
				break
			}
		}
		if session == "" {
			t.Fatal("prior executable did not establish the recovery account session")
		}
		_, body := call(http.MethodPost, "desk.example", "/api/v1/account-recovery/request",
			`{"username":"`+username+`"}`, "", "", http.StatusAccepted)
		if strings.Contains(string(body), mailbox) {
			t.Fatal("prior recovery request exposed the contact")
		}
	}) {
		t.FailNow()
	}
	principal, err := access.New(prior).Authenticate(ctx, site, session)
	if err != nil || principal.UserID == uuid.Nil {
		t.Fatal("could not identify the pre-upgrade recovery account")
	}
	rawVersion, err := prior.RegisterPrivateFileVersion(ctx, site, storage.PrivateFileVersion{
		Checksum: strings.Repeat("a", 64), Size: 123, ContentType: "image/png", Name: "Rehearsal photo",
	})
	require(err)
	expiry := time.Now().UTC().Truncate(time.Microsecond).Add(48 * time.Hour)
	terms, err := prior.SaveMediaVersionRights(ctx, storage.SaveMediaRightsInput{
		SiteID: site, VersionID: rawVersion.ID, ActorID: principal.UserID, Territory: "UA",
		MediaRightsTerms: storage.MediaRightsTerms{Creator: "Rehearsal photographer", Credit: "Rehearsal credit",
			License: "Rehearsal editorial use", ExpiresAt: &expiry},
	})
	require(err)
	id := func(value uuid.UUID) any { return value[:] }
	challengeSQL := `SELECT r.email,r.token_digest,r.expires_at,r.credential_version,r.mail_id,
		m.recipient,m.state,m.attempts,m.message_body FROM site_user_recovery r JOIN mail_intents m
		ON m.site_id=r.site_id AND m.mail_id=r.mail_id WHERE r.site_id=? AND r.user_id=?`
	bucketSQL := "SELECT attempts,expires_at FROM sign_in_limits WHERE site_id=? AND bucket=?"
	indexSQL := "SELECT COUNT(*) FROM information_schema.statistics WHERE table_schema=DATABASE() AND table_name='sign_in_limits' AND index_name='sign_in_limits_site_expiry'"
	if engine == storage.PostgreSQL {
		id = func(value uuid.UUID) any { return value.String() }
		challengeSQL = strings.Replace(challengeSQL, "r.site_id=? AND r.user_id=?", "r.site_id=$1 AND r.user_id=$2", 1)
		bucketSQL = strings.Replace(bucketSQL, "site_id=? AND bucket=?", "site_id=$1 AND bucket=$2", 1)
		indexSQL = "SELECT COUNT(*) FROM pg_indexes WHERE schemaname=current_schema() AND tablename='sign_in_limits' AND indexname='sign_in_limits_site_expiry'"
	}
	type pendingState struct {
		tokenHash, messageHash [32]byte
		expires                time.Time
		version                int64
		mail                   uuid.UUID
	}
	pending := func(t *testing.T) pendingState {
		t.Helper()
		var state pendingState
		var digest, message []byte
		var contact, recipient, queueState string
		var attempts int
		err := db.QueryRowContext(t.Context(), challengeSQL, id(site), id(principal.UserID)).Scan(
			&contact, &digest, &state.expires, &state.version, &state.mail, &recipient, &queueState, &attempts, &message)
		if err != nil || contact != mailbox || recipient != mailbox || len(digest) != 32 || state.mail == uuid.Nil ||
			state.version < 1 || queueState != "queued" || attempts != 0 || len(message) == 0 {
			t.Fatal("expected an enrolled recovery contact, pending challenge and original queued email")
		}
		state.tokenHash, state.messageHash = sha256.Sum256(digest), sha256.Sum256(message)
		return state
	}
	original := pending(t)
	if !original.expires.After(time.Now()) {
		t.Fatal("prior executable did not queue a live recovery challenge")
	}
	now, otherSite := time.Now().UTC().Truncate(time.Microsecond), uuid.New()
	type limitFixture struct {
		site, digestSite uuid.UUID
		scope, subject   string
		age              time.Duration
		prune            bool
	}
	limits := []limitFixture{
		{site, site, "source", "prior-source", -48 * time.Hour, true},
		{site, site, "password-reset-account", "prior-account", -48 * time.Hour, true},
		{site, site, "password-reset-source", "recent-source", -time.Hour, false},
		{site, site, "account", "active-account", time.Hour, false},
		{otherSite, site, "password-reset-account", "prior-account", -48 * time.Hour, false},
	}
	for _, entry := range limits {
		key := storage.SignInBucketDigest(entry.digestSite, entry.scope, entry.subject)
		_, err := prior.ReserveSignIn(ctx, entry.site, now.Add(entry.age-time.Hour), time.Hour, storage.SignInBucket{Digest: key, Limit: 1})
		require(err)
	}
	checkLimits := func(t *testing.T, afterWorker bool) {
		t.Helper()
		for _, entry := range limits {
			key := storage.SignInBucketDigest(entry.digestSite, entry.scope, entry.subject)
			var attempts int
			var expires time.Time
			err := db.QueryRowContext(t.Context(), bucketSQL, id(entry.site), key[:]).Scan(&attempts, &expires)
			if afterWorker && entry.prune {
				if !errors.Is(err, sql.ErrNoRows) {
					t.Fatal("worker did not remove an aged bucket for its site")
				}
			} else if err != nil || attempts != 1 || !expires.Equal(now.Add(entry.age)) {
				t.Fatal("migration or worker changed a retained rate-limit window")
			}
		}
	}
	return func(t *testing.T, current string, store *storage.Store) {
		var indexes int
		if err := db.QueryRowContext(t.Context(), indexSQL).Scan(&indexes); err != nil || indexes == 0 {
			t.Fatal("candidate migration did not install the site expiry index")
		}
		checkLimits(t, false)
		if pending(t) != original {
			t.Fatal("candidate migration changed the prior recovery challenge or queued email")
		}
		account, err := access.New(store).ExportAccount(t.Context(), site, session)
		if err != nil || account.UserID != principal.UserID || account.RecoveryEmail != mailbox {
			t.Fatal("candidate did not preserve the prior account, session and recovery contact")
		}
		if got, err := store.MediaVersionRights(t.Context(), site, rawVersion.ID, "UA"); err != nil ||
			got.Revision != terms.Revision || got.ChangedBy != principal.UserID || got.Credit != terms.Credit ||
			got.Creator != terms.Creator || got.License != terms.License || got.ExpiresAt == nil || !got.ExpiresAt.Equal(expiry) {
			t.Fatal("candidate changed the prior media rights terms")
		}
		// Start without an SMTP transport so the worker can prune while leaving
		// the recovery delivery queued for a separately configured mail worker.
		run(current, "worker", "--once", "--site-id", site.String())
		checkLimits(t, true)
		if pending(t) != original {
			t.Fatal("candidate worker changed the pending recovery challenge or queued email")
		}
		desk := releaseDesk(t, current, engine, credential, host, session, serveFlags...)
		_, body := desk(http.MethodGet, "desk.example", "/api/v1/account-recovery", "", "", "", http.StatusOK)
		var recovery struct{ Enabled bool }
		if err := json.Unmarshal(body, &recovery); err != nil || !recovery.Enabled {
			t.Fatal("candidate did not enable configured account recovery")
		}
		t.Log("candidate retained the prior recovery contact, session, queued challenge and media rights while pruning aged rate limits only for its site")
	}
}
