package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func prepareOptionsBackup(t *testing.T, ctx context.Context, source *storage.Store, engine storage.Engine, sourceFile string, site uuid.UUID,
) (func(string), func(*storage.Store) func(string)) {
	t.Helper()
	const key = "front-page"
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	run := func(dsnFile string, arguments ...string) ([]byte, error) {
		t.Helper()
		var out bytes.Buffer
		err := Run(ctx, append([]string{"pressprout", "--engine", string(engine), "--dsn-file", dsnFile, "options"}, arguments...), &out)
		return out.Bytes(), err
	}
	runOK := func(dsnFile string, target any, arguments ...string) {
		t.Helper()
		raw, err := run(dsnFile, arguments...)
		check(err)
		check(json.Unmarshal(raw, target))
	}
	definitionFile := filepath.Join(t.TempDir(), "options.json")
	headline, enabled := uuid.New(), uuid.New()
	fields := []storage.FieldDefinition{
		{ID: headline, Key: "headline", Label: "Headline", Kind: "text"},
		{ID: enabled, Key: "enabled", Label: "Enabled", Kind: "boolean"},
	}
	define := func(page, title, version string, fields []storage.FieldDefinition) storage.OptionPageDefinition {
		t.Helper()
		data, err := json.Marshal(optionPageInput{Title: title, Fields: fields})
		check(err)
		check(os.WriteFile(definitionFile, data, 0600))
		var created storage.OptionPageDefinition
		runOK(sourceFile, &created, "define", "--key", page, "--file", definitionFile, "--expected-version", version)
		return created
	}
	page := define(key, "Front page settings", "0", fields)
	if page.Version != 1 || page.Key != key {
		t.Fatalf("unexpected option page creation: %+v", page)
	}
	otherPage := define("newsletter", "Newsletter settings", "0", []storage.FieldDefinition{})
	if _, err := run(sourceFile, "define", "--key", key, "--file", definitionFile, "--expected-version", "0"); !errors.Is(err, storage.ErrConflict) {
		t.Fatalf("stale option definition returned %v", err)
	}
	session := func(db *storage.Store) (uuid.UUID, [32]byte) {
		t.Helper()
		account, err := db.SiteUserCredential(ctx, site, "install-owner")
		check(err)
		digest := sha256.Sum256([]byte(uuid.NewString()))
		check(db.CreateUserSession(ctx, site, account.UserID, account.Version, digest, time.Now().UTC().Add(time.Hour)))
		return account.UserID, digest
	}
	actor, token := session(source)
	values := func(label string, show bool) []storage.FieldValue {
		return []storage.FieldValue{
			{ID: uuid.New(), FieldID: headline, State: "scalar", Kind: "text", Text: &label},
			{ID: uuid.New(), FieldID: enabled, Ordinal: 1, State: "scalar", Kind: "boolean", Boolean: &show},
		}
	}
	en, err := source.SaveOptionEdition(ctx, site, actor, token, key, "en", 0, page.Version, values("Recovered English headline", true))
	check(err)
	uk, err := source.SaveOptionEdition(ctx, site, actor, token, key, "uk", 0, page.Version, values("Відновлений заголовок", false))
	check(err)
	page = define(key, "Restored front page settings", "1", fields)
	if page.Version != 2 {
		t.Fatalf("option page definition update = version %d, want 2", page.Version)
	}
	en.Page, uk.Page = page, page
	verify := func(expectedEN storage.OptionPageEdition) func(string) {
		t.Helper()
		return func(file string) {
			t.Helper()
			for _, expected := range []storage.OptionPageEdition{expectedEN, uk, {Page: page, Locale: "fr", Values: []storage.FieldValue{}}} {
				var edition storage.OptionPageEdition
				runOK(file, &edition, "show", "--key", key, "--locale", expected.Locale)
				if !reflect.DeepEqual(edition, expected) {
					t.Fatalf("recovered %s edition differs from the saved definition or values: %+v", expected.Locale, edition)
				}
			}
			var listed struct {
				Items []storage.OptionPageSummary `json:"items"`
				Next  string                      `json:"next"`
			}
			runOK(file, &listed, "list", "--limit", "1")
			if len(listed.Items) != 1 || listed.Items[0] != page.OptionPageSummary || listed.Next != key {
				t.Fatalf("unexpected first page of recovered option definitions: %+v", listed)
			}
			listed.Next = ""
			runOK(file, &listed, "list", "--limit", "1", "--after", listed.Items[0].Key)
			if len(listed.Items) != 1 || listed.Items[0] != otherPage.OptionPageSummary || listed.Next != "" {
				t.Fatalf("unexpected continuation of recovered option definitions: %+v", listed)
			}
		}
	}
	verify(en)(sourceFile)
	return verify(en), func(restored *storage.Store) func(string) {
		t.Helper()
		if _, err := restored.SaveOptionEdition(ctx, site, actor, token, key, "en", en.Version, page.Version, en.Values); !errors.Is(err, storage.ErrForbidden) {
			t.Fatalf("old options editor session survived restore: %v", err)
		}
		actor, token := session(restored)
		updated := append([]storage.FieldValue(nil), en.Values...)
		text := "Updated after the first restore"
		for index := range updated {
			if updated[index].FieldID == headline {
				updated[index].Text = &text
			}
		}
		next, err := restored.SaveOptionEdition(ctx, site, actor, token, key, "en", en.Version, page.Version, updated)
		check(err)
		if next.Version != en.Version+1 {
			t.Fatal("the next backup did not contain a new option edition version")
		}
		return verify(next)
	}
}
