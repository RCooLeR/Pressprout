package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/forms"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestFormNotificationCLIAndHTTPContract(t *testing.T) {
	engine, dsn, store, peer := nativeAppStores(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, field, typ := uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "forms", Key: "note", Label: "Note",
		Fields: []storage.FieldDefinition{{ID: field, Key: "note", Label: "Note", Kind: "text", Required: true}}}))
	dir := t.TempDir()
	database, file := filepath.Join(dir, "dsn"), filepath.Join(dir, "input.json")
	must(os.WriteFile(database, []byte(dsn), 0600))
	run := func(args ...string) []byte {
		t.Helper()
		var out bytes.Buffer
		base := []string{"pressprout", "--engine", string(engine), "--dsn-file", database, "form"}
		args = append(args, "--site-id", site.String())
		must(Run(ctx, append(base, args...), &out))
		return out.Bytes()
	}
	write := func(in any) {
		t.Helper()
		raw, err := json.Marshal(in)
		must(err)
		must(os.WriteFile(file, raw, 0600))
	}
	const key = "newsdesk"
	const from = "forms@example.test"
	define := func(expected int, recipient string) storage.FormNotificationRef {
		t.Helper()
		write(map[string]string{"from": from, "to": recipient, "subject": "Editorial contribution"})
		raw := run("notification", "define", "--key", key, "--file", file, "--expected-version", strconv.Itoa(expected))
		var ref storage.FormNotificationRef
		must(json.Unmarshal(raw, &ref))
		if ref.Key != key || ref.Version != int64(expected+1) || bytes.Contains(raw, []byte(recipient)) {
			t.Fatal("definition receipt lost its revision or exposed recipient data")
		}
		return ref
	}
	old := define(0, "first@example.test")
	def := storage.FormDefinition{Key: "field-notes", Title: "Field notes", TypeID: typ, Locale: "en",
		FieldIDs: []uuid.UUID{field}, Enabled: true, Notification: &old}
	bind := func(d storage.FormDefinition, expected int) {
		t.Helper()
		write(d)
		run("set", "--file", file, "--expected-version", strconv.Itoa(expected))
	}
	bind(def, 0)
	second := def
	second.Key, second.Locale = "field-notes-uk", "uk"
	bind(second, 0)
	updated := define(1, "second@example.test")
	var firstAction storage.FormNotification
	must(json.Unmarshal(run("notification", "show", "--key", key, "--version", "1"), &firstAction))
	if firstAction.To != "first@example.test" || firstAction.Version != 1 {
		t.Fatal("a revised configuration replaced a pinned version")
	}
	archive := firstAction
	archive.Key = "archive"
	_, err := peer.DefineFormNotification(ctx, site, 0, archive)
	must(err)
	var page struct {
		Items []storage.FormNotificationRef `json:"items"`
		Next  string                        `json:"next"`
	}
	raw := run("notification", "list", "--limit", "1")
	must(json.Unmarshal(raw, &page))
	if len(page.Items) != 1 || page.Next != archive.Key || page.Items[0].Key != archive.Key || bytes.Contains(raw, []byte("@")) {
		t.Fatal("notification listing did not return a private paged catalog")
	}
	if raw := run("notification", "list", "--limit", "1", "--after", page.Next); !bytes.Contains(raw, []byte(`"version":2`)) || bytes.Contains(raw, []byte(`"next"`)) {
		t.Fatal("notification listing lost the latest revision or repeated its cursor")
	}
	if _, err := peer.DefineFormNotification(ctx, site, 1, firstAction); !errors.Is(err, storage.ErrConflict) {
		t.Fatalf("stale action update returned %v", err)
	}
	if _, err := peer.FormNotification(ctx, uuid.New(), key, 1); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("site scope returned %v", err)
	}
	invalid := def
	invalid.NotifyFrom, invalid.NotifyTo = from, firstAction.To
	if _, err := store.SaveForm(ctx, site, 1, invalid); !errors.Is(err, storage.ErrInvalid) {
		t.Fatal("form accepted competing notification policies")
	}
	invalid = def
	invalid.Notification = &storage.FormNotificationRef{Key: key, Version: 3}
	if _, err := store.SaveForm(ctx, site, 1, invalid); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal("form adopted an unknown revision")
	}
	second.Notification = &updated
	bind(second, 1)

	const origin = "https://public.example"
	handler, err := siteHandler(ctx, site, uuid.New(), peer, siteConfig{public: origin, admin: "https://desk.example", preview: "https://preview.example", themesDir: t.TempDir()})
	must(err)
	call := func(form, method, body string) string {
		t.Helper()
		request := httptest.NewRequest(method, origin+forms.PathPrefix+form, strings.NewReader(body))
		if method == http.MethodPost {
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			request.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, request)
		page := w.Body.String()
		if w.Code != http.StatusOK || strings.Contains(page, "@example.test") || strings.Contains(page, key) {
			t.Fatalf("unexpected public notification form response (status %d)", w.Code)
		}
		return page
	}
	issuedID := regexp.MustCompile(`name="submission_id" value="([a-f0-9-]{36})"`)
	const privateAnswer = "Private observation"
	// A visitor retries the same native POST after losing its response. Only
	// one mail intent may be created, even when another form shares the action.
	for _, tc := range []struct{ key, version, recipient, locale string }{
		{def.Key, "1", "first@example.test", "en"}, {second.Key, "2", "second@example.test", "uk"},
	} {
		match := issuedID.FindStringSubmatch(call(tc.key, "GET", ""))
		if len(match) != 2 {
			t.Fatal("public form omitted its submission ID")
		}
		body := url.Values{"version": {tc.version}, "submission_id": {match[1]}, field.String(): {privateAnswer}}.Encode()
		for range 2 {
			if !strings.Contains(call(tc.key, "POST", body), "<code>"+match[1]+"</code>") {
				t.Fatal("resubmission did not recover its receipt")
			}
		}
		page, err := store.ListMail(ctx, site, "queued", uuid.Nil, 10)
		must(err)
		if len(page.Items) != 1 {
			t.Fatal("form did not queue exactly one notification")
		}
		claim, err := store.ClaimMail(ctx, site, page.Items[0].ID)
		must(err)
		if claim.Intent.From != from || claim.Intent.To != tc.recipient || claim.Intent.Locale != tc.locale || claim.Intent.Subject != firstAction.Subject ||
			!strings.Contains(claim.Intent.Body, match[1]) || strings.Contains(claim.Intent.Body, privateAnswer) {
			t.Fatal("notification used incorrect pinned routing or included a visitor's answer")
		}
	}
	must(store.VerifyFormNotifications(ctx))
}
