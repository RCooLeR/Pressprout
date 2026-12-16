package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime"
	"mime/quotedprintable"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/mail"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// An operator invites a teammate, the invitation crosses a real loopback SMTP
// transaction, its link chooses the first password, and the operator can then
// mail the account an ordinary reset link.
func TestAccountInvitationHTTPAndSMTPContract(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || engine == "" || dsn == "" {
		t.Skip("account invitations require a disposable database")
	}
	ctx, dir := t.Context(), t.TempDir()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	file := func(name, value string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		check(os.WriteFile(path, []byte(value), 0600))
		return path
	}
	site := uuid.New()
	base := []string{"pressprout", "--engine", string(engine), "--dsn-file", file("database", dsn)}
	command := func(args ...string) {
		t.Helper()
		check(Run(ctx, append(base, args...), io.Discard))
	}
	command("migrate")
	operatorPassword, chosenPassword := uuid.NewString(), uuid.NewString()
	command("user", "bootstrap", "--site-id", site.String(), "--username", "owner", "--password-file", file("password", operatorPassword))
	store, err := storage.Open(ctx, engine, dsn)
	check(err)
	t.Cleanup(func() { store.Close() })
	const origin, sender, invitee = "https://desk.example", "desk@example.org", "newcomer@example.net"
	config := siteConfig{admin: origin, public: "https://public.example", themesDir: dir}
	handler, err := siteHandler(ctx, site, uuid.New(), store, config)
	check(err)
	call := func(method, path string, cookie *http.Cookie, data any, status int) *httptest.ResponseRecorder {
		t.Helper()
		raw, err := json.Marshal(data)
		check(err)
		req := httptest.NewRequest(method, origin+"/api/v1/"+path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", origin)
		req.Header.Set("Accept-Language", "en")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, w.Code, status, w.Body.String())
		}
		return w
	}
	signIn := func(username, password string, status int) *httptest.ResponseRecorder {
		t.Helper()
		return call("POST", "session", nil, map[string]string{"username": username, "password": password}, status)
	}
	operator := signIn("owner", operatorPassword, 200).Result().Cookies()[0]
	invitation := map[string]string{"username": "newcomer", "invite_email": invitee, "role": "editor"}

	// Without recovery mail the server cannot invite, and never takes both a password and an address.
	call("POST", "users", operator, invitation, 409)
	var secret [32]byte
	rand.Read(secret[:])
	keyFile := file("key", hex.EncodeToString(secret[:]))
	config.recoveryKey, err = mail.LoadRecoveryKey(keyFile)
	check(err)
	config.recoveryFrom = sender
	handler, err = siteHandler(ctx, site, uuid.New(), store, config)
	check(err)
	operator = signIn("owner", operatorPassword, 200).Result().Cookies()[0]
	call("POST", "users", operator, map[string]string{"username": "newcomer", "invite_email": invitee, "password": chosenPassword, "role": "editor"}, 422)
	call("POST", "users", operator, map[string]string{"username": "newcomer", "invite_email": "not an address", "role": "editor"}, 422)

	var created struct {
		UserID uuid.UUID `json:"user_id"`
	}
	check(json.Unmarshal(call("POST", "users", operator, invitation, 201).Body.Bytes(), &created))
	signIn("newcomer", chosenPassword, 401)
	// Pressprout has no self-registration: an account without a session cannot be created at all.
	call("POST", "users", nil, map[string]string{"username": "intruder", "password": uuid.NewString(), "role": "admin"}, 401)

	driver, siteKey := "mysql", "site_id=?"
	keys := []any{site[:]}
	if engine == storage.PostgreSQL {
		driver, siteKey = "pgx", "site_id=$1"
		keys = []any{site.String()}
	}
	fixtureDB, err := sql.Open(driver, dsn)
	check(err)
	defer fixtureDB.Close()
	listener := listenMailRoute(t)
	deliver := func(recipient, wantSubject string) string {
		t.Helper()
		type result struct {
			subject string
			body    []byte
			err     error
		}
		done := make(chan result, 1)
		check(listener.SetDeadline(time.Now().Add(10 * time.Second)))
		go func() {
			message, err := acceptMailRoute(listener, sender, recipient, "250 accepted")
			var delivered result
			if err == nil {
				delivered.subject, err = new(mime.WordDecoder).DecodeHeader(message.Header.Get("Subject"))
			}
			if err == nil {
				delivered.body, err = io.ReadAll(quotedprintable.NewReader(message.Body))
			}
			delivered.err = err
			done <- delivered
		}()
		wait, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		for {
			// Queued recovery mail is due at once; a VM clock step can briefly hide it.
			_, err := fixtureDB.ExecContext(wait, "UPDATE mail_intents SET available_at=created_at WHERE "+siteKey+" AND state='queued' AND attempts=0", keys...)
			check(err)
			var receipt bytes.Buffer
			check(Run(wait, append(base, "mail", "drain", "--site-id", site.String(), "--limit", "1", "--smtp-mode", "plain", "--smtp-allow-local-plaintext",
				"--smtp-addr", listener.Addr().String(), "--account-recovery-key-file", keyFile), &receipt))
			if receipt.Len() != 0 {
				break
			}
			select {
			case <-time.After(100 * time.Millisecond):
			case <-wait.Done():
				t.Fatalf("%q was not delivered within ten seconds", wantSubject)
			}
		}
		delivered := <-done
		check(delivered.err)
		if delivered.subject != wantSubject {
			t.Fatalf("delivery subject = %q, want %q", delivered.subject, wantSubject)
		}
		return string(delivered.body)
	}
	token := func(fragment, body string) string {
		t.Helper()
		link := regexp.MustCompile(regexp.QuoteMeta(origin) + `/admin/#` + fragment + `=([A-Za-z0-9_-]{43})(?:\s|$)`).FindStringSubmatch(body)
		if len(link) != 2 {
			t.Fatalf("expected a %s link on the admin origin in %q", fragment, body)
		}
		return link[1]
	}

	body := deliver(invitee, "You are invited to a Pressprout site")
	if !strings.Contains(body, "newcomer") || !strings.Contains(body, "within 72 hours") {
		t.Fatalf("invitation body = %q", body)
	}
	invited := token("accept-invitation", body)
	// The invitation is a pending link: the operator cannot send another one over it.
	call("POST", "users/"+created.UserID.String()+"/password-reset", operator, map[string]any{}, 409)
	// Accepting an invitation sets only a password. A role in the request is refused, and the link stays usable.
	call("POST", "account-recovery/reset", nil, map[string]string{"token": invited, "password": chosenPassword, "role": "admin"}, 400)
	call("POST", "account-recovery/reset", nil, map[string]string{"token": invited, "password": chosenPassword}, 204)
	call("POST", "account-recovery/reset", nil, map[string]string{"token": invited, "password": chosenPassword}, 400)
	newcomer := signIn("newcomer", chosenPassword, 200).Result().Cookies()[0]
	var account struct {
		Role string `json:"role"`
	}
	check(json.Unmarshal(call("GET", "session", newcomer, nil, 200).Body.Bytes(), &account))
	if account.Role != "editor" {
		t.Fatalf("invited role = %q, want the operator's choice editor", account.Role)
	}
	// Only a site-wide operator creates accounts or changes grants: an editor can do neither, not even for itself.
	call("POST", "users", newcomer, map[string]string{"username": "friend", "invite_email": "friend@example.net", "role": "editor"}, 403)
	call("PUT", "users/"+created.UserID.String()+"/grant", newcomer, map[string]string{"role": "admin"}, 403)
	deliver(invitee, "Your Pressprout password was changed")

	call("POST", "users/"+created.UserID.String()+"/password-reset", operator, map[string]any{}, 202)
	call("POST", "users/"+created.UserID.String()+"/password-reset", operator, map[string]any{}, 409)
	reset := token("reset-password", deliver(invitee, "Reset your Pressprout password"))
	call("POST", "account-recovery/reset", nil, map[string]string{"token": reset, "password": operatorPassword}, 204)
	signIn("newcomer", chosenPassword, 401)
	signIn("newcomer", operatorPassword, 200)

	deliver(invitee, "Your Pressprout password was changed")

	// Age a second invitation without waiting for the 72-hour window.
	const lateEmail = "late@example.net"
	invitation["username"], invitation["invite_email"] = "late", lateEmail
	check(json.Unmarshal(call("POST", "users", operator, invitation, 201).Body.Bytes(), &created))
	expired := token("accept-invitation", deliver(lateEmail, "You are invited to a Pressprout site"))
	ageInvitation := func(elapsed time.Duration) {
		t.Helper()
		query := "UPDATE site_user_recovery SET expires_at=? WHERE site_id=? AND email='late@example.net'"
		if driver == "pgx" {
			query = "UPDATE site_user_recovery SET expires_at=$1 WHERE site_id=$2 AND email='late@example.net'"
		}
		_, err := fixtureDB.ExecContext(ctx, query, time.Now().UTC().Add(storage.InvitationLifetime-elapsed), keys[0])
		check(err)
	}
	ageInvitation(24 * time.Hour)
	path := "users/" + created.UserID.String() + "/password-reset"
	pending := call("POST", path, operator, map[string]any{}, 409)
	if !strings.Contains(pending.Body.String(), "reset-pending") || strings.Contains(pending.Body.String(), "30 minutes") {
		t.Fatal("expected an age-neutral pending link message")
	}
	ageInvitation(73 * time.Hour)
	call("POST", "account-recovery/reset", nil, map[string]string{"token": expired, "password": chosenPassword}, 400)
	call("POST", "account-recovery/request", nil, map[string]string{"username": "late"}, 202)
	replacement := token("reset-password", deliver(lateEmail, "Reset your Pressprout password"))
	call("POST", "account-recovery/reset", nil, map[string]string{"token": replacement, "password": chosenPassword}, 204)
	signIn("late", chosenPassword, 200)

	var bootstrapID uuid.UUID
	check(fixtureDB.QueryRowContext(ctx, "SELECT user_id FROM site_users WHERE "+siteKey+" AND username='owner'", keys...).Scan(&bootstrapID))
	// The operator has no recovery address, so there is nowhere to send a link.
	call("POST", "users/"+bootstrapID.String()+"/password-reset", operator, map[string]any{}, 409)
}
