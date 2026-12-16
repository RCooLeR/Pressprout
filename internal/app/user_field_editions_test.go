package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestUserFieldEditionsCLIAndHTTPContract(t *testing.T) {
	engine, dsn, store, peer := nativeAppStores(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host := uuid.New(), uuid.New()
	identity := access.New(store)
	account := func(name string, role access.Role, bootstrap bool) (uuid.UUID, *http.Cookie) {
		t.Helper()
		password := uuid.NewString()
		id, err := identity.CreateUser(ctx, site, name, password, role, "", bootstrap)
		must(err)
		login, err := identity.SignIn(ctx, site, name, password)
		must(err)
		return id, &http.Cookie{Name: "__Host-pressprout", Value: login.Token}
	}
	_, owner := account("field-admin", access.Admin, true)
	for _, area := range []string{"settings", "users"} {
		_, err := store.SetSiteRole(ctx, site, "custom:"+area, "Manage "+area, []string{area}, 0)
		must(err)
	}
	_, settings := account("field-settings", "custom:settings", false)
	_, users := account("field-users", "custom:users", false)
	member, session := account("member", access.Editor, false)
	_, other := account("another-member", access.Editor, false)
	install := storage.InstalledSite{SiteID: site, HostID: host}
	first := networkProvisionFixtureHTTP(t, store, install, "user-fields")
	second := networkProvisionFixtureHTTP(t, peer, install, "user-fields")
	dir := t.TempDir()
	dbFile, definition := filepath.Join(dir, "database"), filepath.Join(dir, "fields.json")
	must(os.WriteFile(dbFile, []byte(dsn), 0600))
	field := storage.FieldDefinition{ID: uuid.New(), Key: "desk_name", Kind: "text"}
	raw, err := json.Marshal(optionPageInput{Title: "Byline", Fields: []storage.FieldDefinition{field}})
	must(err)
	must(os.WriteFile(definition, raw, 0600))
	cli := func(cmd string, args ...string) []byte {
		t.Helper()
		base := []string{"pressprout", "--engine", string(engine), "--dsn-file", dbFile, "user", "fields", cmd, "--site-id", site.String()}
		var out bytes.Buffer
		must(Run(ctx, append(base, args...), &out))
		return out.Bytes()
	}
	for _, group := range []string{"byline", "reading", "unassigned"} {
		cli("define", "--key", group, "--file", definition, "--expected-version", "0")
	}
	const export = "/api/v1/session/export/fields"
	staff := "/api/v1/users/" + member.String() + "/fields/"
	first.do(t, session, "GET", staff+"byline", nil, 0, 403, nil)
	first.do(t, nil, "GET", export, nil, 0, 401, nil)
	val := "A private editorial byline"
	value := storage.FieldValue{ID: uuid.New(), FieldID: field.ID, Kind: "text", State: "scalar", Text: &val}
	raw, err = json.Marshal(map[string][]storage.FieldValue{"values": {value}})
	must(err)
	putFieldValues(t, first, owner, staff+"byline", `"1.0"`, raw, 200)
	t.Run("private editions require user management", func(t *testing.T) {
		first.do(t, settings, "GET", "/api/v1/user-field-groups", nil, 0, 200, nil)
		first.do(t, settings, "GET", staff+"byline", nil, 0, 403, nil)
		first.do(t, settings, "HEAD", staff+"byline", nil, 0, 403, nil)
		putFieldValues(t, first, settings, staff+"byline", `"1.1"`, raw, 403)
		first.do(t, users, "GET", "/api/v1/user-field-groups", nil, 0, 200, nil)
		first.do(t, users, "GET", staff+"byline", nil, 0, 200, nil)
	})
	putFieldValues(t, second, owner, staff+"byline", `"1.0"`, raw, 409)
	putFieldValues(t, second, owner, staff+"reading", `"1.0"`, []byte(`{"values":[]}`), 200)
	putFieldValues(t, second, session, staff+"byline", `"1.1"`, raw, 403)
	show := cli("show", "--key", "byline", "--user-id", member.String())
	var got storage.UserFieldEdition
	must(json.Unmarshal(show, &got))
	if got.UserID != member || len(got.Values) != 1 || got.Values[0].ID != value.ID {
		t.Fatal("profile field identities changed between HTTP and CLI")
	}
	for _, tc := range []struct{ path, want, absent string }{
		{export + "?limit=1", `"next":"byline"`, "reading"},
		{export + "?after=byline", "reading", "unassigned"},
	} {
		page := first.do(t, session, "GET", tc.path, nil, 0, 200, nil).Body.String()
		if !strings.Contains(page, tc.want) || strings.Contains(page, tc.absent) || strings.Contains(page, val) {
			t.Fatalf("unexpected own export catalog: %s", page)
		}
	}
	first.do(t, session, "GET", export+"?user_id="+member.String(), nil, 0, 400, nil)
	second.do(t, other, "GET", export+"/byline", nil, 0, 404, nil)
	second.do(t, session, "GET", export+"/unassigned", nil, 0, 404, nil)
	attachment := second.do(t, session, "GET", export+"/byline", nil, 0, 200, nil)
	if !strings.Contains(attachment.Header().Get("Cache-Control"), "no-store") ||
		attachment.Header().Get("Content-Disposition") != `attachment; filename="pressprout-profile-byline.json"` ||
		attachment.Header().Get("Content-Type") == "" {
		t.Fatal("profile export is missing its private download headers")
	}
	// Compare decoded editions so formatting differences cannot mask a changed row or field ID.
	var downloaded storage.UserFieldEdition
	must(json.Unmarshal(attachment.Body.Bytes(), &downloaded))
	if !reflect.DeepEqual(downloaded, got) || downloaded.Values[0].Text == nil || *downloaded.Values[0].Text != val {
		t.Fatal("profile export differs from the edition read through the CLI")
	}
	_, err = store.EraseSiteAccount(ctx, site, member)
	must(err)
	first.do(t, owner, "GET", staff+"byline", nil, 0, 404, nil)
	second.do(t, session, "GET", export+"/byline", nil, 0, 401, nil)
}
