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

// Exercise operator enrollment, the signed-out desk API and a real loopback
// SMTP transaction together. Only the fixture recipient can read the link.
func TestPasswordRecoveryHTTPAndSMTPContract(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || engine == "" || dsn == "" {
		t.Skip("account recovery requires a disposable database")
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
	oldPassword, newPassword := uuid.NewString(), uuid.NewString()
	command("user", "bootstrap", "--site-id", site.String(), "--username", "newsroom", "--password-file", file("password", oldPassword))
	const sender, recipient = "desk@example.org", "editor@example.net"
	command("user", "recovery-email", "--site-id", site.String(), "--username", "Newsroom", "--email-file", file("mailbox", recipient+"\r\n"))
	store, err := storage.Open(ctx, engine, dsn)
	check(err)
	t.Cleanup(func() { store.Close() })
	const origin = "https://desk.example"
	config := siteConfig{admin: origin, public: "https://public.example", themesDir: dir}
	handler, err := siteHandler(ctx, site, uuid.New(), store, config)
	check(err)
	call := func(method, path, requestOrigin string, cookie *http.Cookie, data any, status int, languages ...string) *httptest.ResponseRecorder {
		t.Helper()
		raw, err := json.Marshal(data)
		check(err)
		req := httptest.NewRequest(method, origin+"/api/v1/"+path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", requestOrigin)
		for _, locale := range languages {
			req.Header.Add("Accept-Language", locale)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != status || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("%s returned %d, want %d and no-store", path, w.Code, status)
		}
		return w
	}
	if !strings.Contains(call("GET", "account-recovery", "", nil, nil, 200).Body.String(), "false") {
		t.Fatal("expected recovery disabled by default")
	}
	user := map[string]string{"username": "newsroom"}
	const requestPath, resetPath = "account-recovery/request", "account-recovery/reset"
	call("POST", requestPath, origin, nil, user, 404)
	var secret [32]byte
	rand.Read(secret[:])
	keyFile := file("key", hex.EncodeToString(secret[:]))
	config.recoveryKey, err = mail.LoadRecoveryKey(keyFile)
	check(err)
	config.recoveryFrom = sender
	handler, err = siteHandler(ctx, site, uuid.New(), store, config)
	check(err)
	signIn := func(password string, status int) *httptest.ResponseRecorder {
		t.Helper()
		return call("POST", "session", origin, nil, map[string]string{"username": "newsroom", "password": password}, status)
	}
	prior := signIn(oldPassword, 200).Result().Cookies()[0]
	call("POST", requestPath, "https://other.example", nil, user, 403)
	unknown := call("POST", requestPath, origin, nil, map[string]string{"username": "missing"}, 202)
	response := call("POST", requestPath, origin, nil, user, 202, "en-US;q=0.2", "uk-UA;q=0.9")
	if response.Body.String() != unknown.Body.String() {
		t.Fatal("reset request identified an enrolled account")
	}
	call("POST", requestPath, origin, nil, user, 202, "en")
	queue, err := store.ListMail(ctx, site, "queued", uuid.Nil, 10)
	check(err)
	if len(queue.Items) != 1 {
		t.Fatal("expected one reset mail for repeated requests")
	}
	// Set up a deterministic empty drain: this queued message becomes due
	// only after a real drain confirms that no work was claimed.
	driver, mailKey := "mysql", "site_id=? AND mail_id=?"
	mailID := queue.Items[0].ID
	var keys = []any{site[:], mailID[:]}
	if engine == storage.PostgreSQL {
		driver, mailKey = "pgx", "site_id=$1 AND mail_id=$2"
		keys = []any{site.String(), mailID.String()}
	}
	fixtureDB, err := sql.Open(driver, dsn)
	check(err)
	defer fixtureDB.Close()
	availability := func(ctx context.Context, makeDue bool) {
		t.Helper()
		clock := "retain_until"
		if makeDue {
			clock = "created_at"
		}
		result, err := fixtureDB.ExecContext(ctx, "UPDATE mail_intents SET available_at="+clock+
			" WHERE "+mailKey+" AND state='queued' AND attempts=0", keys...)
		check(err)
		count, err := result.RowsAffected()
		check(err)
		if count != 1 {
			t.Fatal("expected one unattempted recovery fixture message")
		}
	}
	availability(ctx, false)
	held := true
	listener := listenMailRoute(t)
	deliver := func(wantSubject string) string {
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
			var mail result
			if err == nil {
				mail.subject, err = new(mime.WordDecoder).DecodeHeader(message.Header.Get("Subject"))
			}
			if err == nil {
				mail.body, err = io.ReadAll(quotedprintable.NewReader(message.Body))
			}
			mail.err = err
			done <- mail
		}()
		wait, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		for {
			var receipt bytes.Buffer
			check(Run(wait, append(base, "mail", "drain", "--site-id", site.String(), "--limit", "1", "--smtp-mode", "plain", "--smtp-allow-local-plaintext",
				"--smtp-addr", listener.Addr().String(), "--account-recovery-key-file", keyFile), &receipt))
			if receipt.Len() != 0 {
				var status storage.MailStatus
				if err := json.Unmarshal(receipt.Bytes(), &status); err != nil || status.State != "accepted" || status.Attempts != 1 || held {
					t.Fatalf("mail drain for %q did not accept exactly one attempt: state=%q code=%q attempts=%d (receipt: %v)",
						wantSubject, status.State, status.Code, status.Attempts, err)
				}
				break
			}
			pending, err := store.ListMail(wait, site, "queued", uuid.Nil, 10)
			check(err)
			if len(pending.Items) != 1 || pending.Items[0].Attempts != 0 {
				t.Fatal("no due work without one unattempted queued recovery message")
			}
			if held {
				availability(wait, true)
				held = false
			}
			// A VM clock adjustment can briefly make queued work not due.
			// Retry only when the CLI returned no receipt (no work claimed).
			select {
			case <-tick.C:
			case <-wait.Done():
				t.Fatal("queued recovery mail did not become due within ten seconds")
			}
		}
		delivered := <-done
		check(delivered.err)
		if delivered.subject != wantSubject {
			t.Fatalf("delivery subject = %q, want %q", delivered.subject, wantSubject)
		}
		return string(delivered.body)
	}
	linkPattern := regexp.MustCompile(regexp.QuoteMeta(origin) + `/admin/#reset-password=([A-Za-z0-9_-]{43})(?:\s|$)`)
	tokenFrom := func(body string) string {
		t.Helper()
		link := linkPattern.FindStringSubmatch(body)
		if len(link) != 2 {
			t.Fatal("expected a fragment reset link on the configured admin origin")
		}
		return link[1]
	}
	body := deliver("Відновлення пароля Pressprout")
	if !strings.Contains(body, "Відкрийте посилання протягом 30 хвилин") || !strings.Contains(body, "проігноруйте цей лист.") {
		t.Fatal("expected the Ukrainian password reset instructions")
	}
	token := tokenFrom(body)
	reset := map[string]string{"token": token, "password": "short"}
	call("POST", resetPath, origin, nil, reset, 422)
	reset["password"] = newPassword
	call("POST", resetPath, "https://other.example", nil, reset, 403)
	completed := call("POST", resetPath, origin, prior, reset, 204, "en;q=0, pl;q=0, uk;q=0.6, *;q=1")
	if cookies := completed.Result().Cookies(); len(cookies) != 1 || cookies[0].MaxAge >= 0 {
		t.Fatal("reset did not expire browser cookie")
	}
	call("POST", resetPath, origin, nil, reset, 400)
	call("GET", "session", "", prior, nil, 401)
	signIn(oldPassword, 401)
	signIn(newPassword, 200)
	if notice := deliver("Пароль Pressprout змінено"); !strings.Contains(notice, "попередні сеанси завершено") || strings.Contains(notice, token) || strings.Contains(notice, newPassword) {
		t.Fatal("owner did not receive the expected secret-free password change notice")
	}
	call("POST", requestPath, origin, nil, user, 202)
	legacyBody := deliver("Reset your Pressprout password")
	if !strings.Contains(legacyBody, "Open this link within 30 minutes") || !strings.Contains(legacyBody, "If you did not request a reset, you can ignore this email.") {
		t.Fatal("expected the legacy English password reset instructions")
	}
	legacyToken := tokenFrom(legacyBody)
	reset = map[string]string{"token": legacyToken, "password": oldPassword}
	call("POST", resetPath, origin, nil, reset, 204)
	if notice := deliver("Your Pressprout password was changed"); !strings.Contains(notice, "password was reset") || strings.Contains(notice, legacyToken) || strings.Contains(notice, oldPassword) {
		t.Fatal("owner did not receive the expected secret-free English password change notice")
	}
	call("POST", requestPath, origin, nil, user, 202, "pl-PL")
	polishBody := deliver("Ustaw nowe hasło do Pressprout")
	if !strings.Contains(polishBody, "w ciągu 30 minut") {
		t.Fatal("missing validity window on Polish reset email")
	}
	polishToken := tokenFrom(polishBody)
	call("POST", resetPath, origin, nil, map[string]string{"token": polishToken, "password": newPassword}, 204, "pl")
	if notice := deliver("Hasło do Pressprout zostało zmienione"); !strings.Contains(notice, "sesje zostały zakończone") || strings.Contains(notice, polishToken) {
		t.Fatal("incorrect Polish password-change notice")
	}
	call("POST", requestPath, origin, nil, user, 202)
	// Five requests for this username are accepted per window. A known
	// account and an unknown one must both acquire their own account bucket.
	if call("POST", requestPath, origin, nil, user, 429).Header().Get("Retry-After") == "" {
		t.Fatal("missing retry interval")
	}
	command("user", "recovery-email", "--site-id", site.String(), "--username", "newsroom", "--clear")
}
