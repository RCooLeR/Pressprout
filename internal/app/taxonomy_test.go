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
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/httpapi"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestTaxonomyAliasCLIArguments(t *testing.T) {
	for _, tc := range []struct {
		command string
		flags   []string
	}{
		{"aliases", []string{"--term-id", "--after", "--limit"}},
		{"release-alias", []string{"--term-id", "--slug"}},
	} {
		var output bytes.Buffer
		if err := Run(t.Context(), []string{"pressprout", "taxonomy", tc.command, "--help"}, &output); err != nil {
			t.Fatal(err)
		}
		for _, flag := range tc.flags {
			if !strings.Contains(output.String(), flag) {
				t.Fatalf("%s help is missing %s", tc.command, flag)
			}
		}
	}
	for _, tc := range [][]string{
		{"aliases", "--after", ""},
		{"aliases", "--after", "mis%zz"},
		{"aliases", "--limit", "0"},
		{"aliases", "--limit", "101"},
		{"release-alias", "--slug", "%2F"},
	} {
		args := []string{"pressprout", "taxonomy", tc[0], "--site-id", uuid.NewString(), "--term-id", uuid.NewString(), "--locale", "en"}
		var output bytes.Buffer
		if err := Run(t.Context(), append(args, tc[1:]...), &output); !errors.Is(err, storage.ErrInvalid) || output.Len() != 0 {
			t.Fatalf("invalid %s argument %q returned %q, %v", tc[0], tc[1], &output, err)
		}
	}
}

func TestTaxonomyAliasOperatorContract(t *testing.T) {
	ctx, store, _ := restoreDB(t, true)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, otherSite := uuid.New(), uuid.New()
	register := func(site, id uuid.UUID, slug string) storage.TaxonomyTerm {
		t.Helper()
		term, err := store.RegisterTaxonomyTerm(ctx, storage.TaxonomyTermInput{
			SiteID: site, TermID: id, Kind: "category", Locale: "en", Label: "Alias fixture", Slug: slug,
		})
		check(err)
		return term
	}
	term := register(site, uuid.Nil, "alpha")
	register(site, term.ID, "café")
	register(site, term.ID, "current")
	otherTerm := register(otherSite, uuid.Nil, "foreign")
	adminOrigin, _ := url.Parse("https://desk.example")
	publicOrigin, _ := url.Parse("https://public.example")
	handler, err := httpapi.New(httpapi.Config{SiteID: site, HostID: uuid.New(), Store: store, AdminOrigin: adminOrigin, PublicOrigin: publicOrigin})
	check(err)
	identity := access.New(store)
	session := func(name string, role access.Role, locale string) *http.Cookie {
		t.Helper()
		password := uuid.NewString()
		_, err := identity.CreateUser(ctx, site, name, password, role, locale, false)
		check(err)
		loggedIn, err := identity.SignIn(ctx, site, name, password)
		check(err)
		return &http.Cookie{Name: "__Host-pressprout", Value: loggedIn.Token}
	}
	operator := session("alias-operator", access.Admin, "")
	scoped := session("alias-scoped", access.Editor, "en")
	request := func(method string, termID uuid.UUID, query string, cookie *http.Cookie, origin bool, want int) []byte {
		t.Helper()
		target := adminOrigin.String() + "/api/v1/taxonomy/terms/" + termID.String() + "/aliases?" + query
		req := httptest.NewRequestWithContext(ctx, method, target, nil)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if origin {
			req.Header.Set("Origin", adminOrigin.String())
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s returned %d, want %d: %s", method, rec.Code, want, rec.Body)
		}
		return rec.Body.Bytes()
	}
	checkPage := func(raw []byte, next string, items ...string) {
		t.Helper()
		var page struct {
			Items []string `json:"items"`
			Next  string   `json:"next"`
		}
		check(json.Unmarshal(raw, &page))
		if page.Items == nil || !slices.Equal(page.Items, items) || page.Next != next {
			t.Fatalf("unexpected alias page: %s", raw)
		}
	}
	request(http.MethodGet, term.ID, "locale=en", nil, false, 401)
	request(http.MethodGet, term.ID, "locale=en", scoped, false, 403)
	request(http.MethodDelete, term.ID, "locale=en&slug=alpha", scoped, true, 403)
	request(http.MethodDelete, term.ID, "locale=en&slug=alpha", operator, false, 403)
	request(http.MethodGet, otherTerm.ID, "locale=en", operator, false, 404)
	request(http.MethodDelete, otherTerm.ID, "locale=en&slug=alpha", operator, true, 404)
	checkPage(request(http.MethodGet, term.ID, "locale=EN&limit=1", operator, false, 200), "alpha", "alpha")
	checkPage(request(http.MethodGet, term.ID, "locale=en&after=alpha", operator, false, 200), "", "café")
	request(http.MethodDelete, term.ID, "locale=en&slug=current", operator, true, 409)
	request(http.MethodDelete, term.ID, "locale=en&slug="+url.QueryEscape("café"), operator, true, 204)
	request(http.MethodDelete, term.ID, "locale=en&slug="+url.QueryEscape("café"), operator, true, 404)

	dsnFile := filepath.Join(t.TempDir(), "database.dsn")
	check(os.WriteFile(dsnFile, []byte(os.Getenv("PRESSPROUT_TEST_DSN")), 0600))
	run := func(command string, args ...string) ([]byte, error) {
		base := []string{"pressprout", "--engine", os.Getenv("PRESSPROUT_TEST_ENGINE"), "--dsn-file", dsnFile, "taxonomy", command,
			"--site-id", site.String(), "--term-id", term.ID.String(), "--locale", "en"}
		var output bytes.Buffer
		err := Run(ctx, append(base, args...), &output)
		return output.Bytes(), err
	}
	raw, err := run("aliases", "--limit", "1")
	check(err)
	checkPage(raw, "", "alpha")
	if raw, err = run("release-alias", "--slug", "current"); !errors.Is(err, storage.ErrConflict) || len(raw) != 0 {
		t.Fatalf("canonical alias release returned %s, %v", raw, err)
	}
	raw, err = run("release-alias", "--slug", "alpha")
	check(err)
	if len(raw) != 0 {
		t.Fatalf("alias release produced unexpected output: %s", raw)
	}
	raw, err = run("aliases")
	check(err)
	checkPage(raw, "")
	checkPage(request(http.MethodGet, term.ID, "locale=en", operator, false, 200), "")
}
