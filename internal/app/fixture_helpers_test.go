package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func networkProvisionFixtureDSN(t *testing.T, engine storage.Engine, dsn string) (string, string, func(string) string) {
	t.Helper()
	fixtureName := regexp.MustCompile(`^ps_[a-f0-9]{32}$`)
	if engine == storage.PostgreSQL {
		config, err := pgx.ParseConfig(dsn)
		if err != nil || config.Host != "127.0.0.1" || config.Port != 5432 || len(config.Fallbacks) != 0 || !fixtureName.MatchString(config.Database) {
			t.Fatal("invalid disposable PostgreSQL database settings")
		}
		return "pgx", config.Database, func(name string) string {
			return strings.Replace(dsn, "/"+config.Database, "/"+name, 1)
		}
	}
	config, err := mysql.ParseDSN(dsn)
	if (engine != storage.MySQL && engine != storage.MariaDB) || err != nil ||
		config.Net != "tcp" || config.Addr != "127.0.0.1:3306" || !fixtureName.MatchString(config.DBName) {
		t.Fatal("invalid disposable MySQL-family database settings")
	}
	return "mysql", config.DBName, func(name string) string {
		copy := config.Clone()
		copy.DBName = name
		return copy.FormatDSN()
	}
}

type provisionHTTP struct {
	handler      http.Handler
	desk, public string
}

func networkProvisionFixtureHTTP(t *testing.T, store *storage.Store, install storage.InstalledSite, host string) provisionHTTP {
	t.Helper()
	public, desk := "https://"+host+".example", "https://desk."+host+".example"
	handler, err := siteHandler(t.Context(), install.SiteID, install.HostID, store,
		siteConfig{public: public, admin: desk, themesDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	return provisionHTTP{handler, desk, public}
}

func (server provisionHTTP) do(t *testing.T, cookie *http.Cookie, method, path string, input any, version int64, status int, output any) *httptest.ResponseRecorder {
	t.Helper()
	var raw []byte
	if input != nil {
		var err error
		raw, err = json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
	}
	origin := server.public
	if strings.HasPrefix(path, "/api/") {
		origin = server.desk
	}
	req := httptest.NewRequestWithContext(t.Context(), method, origin+path, bytes.NewReader(raw))
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", origin)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if version != 0 {
		req.Header.Set("If-Match", strconv.Quote(strconv.FormatInt(version, 10)))
	}
	response := httptest.NewRecorder()
	server.handler.ServeHTTP(response, req)
	if response.Code != status {
		t.Fatalf("%s %s returned %d, expected %d: %s", method, path, response.Code, status, response.Body)
	}
	if output != nil {
		if err := json.Unmarshal(response.Body.Bytes(), output); err != nil {
			t.Fatal(err)
		}
	}
	return response
}

func (server provisionHTTP) login(t *testing.T, username, password string) *http.Cookie {
	t.Helper()
	response := server.do(t, nil, http.MethodPost, "/api/v1/session", map[string]string{"username": username, "password": password}, 0, http.StatusOK, nil)
	if cookies := response.Result().Cookies(); len(cookies) != 0 {
		return cookies[0]
	}
	t.Fatal("successful login returned no session cookie")
	return nil
}

func (server provisionHTTP) publish(t *testing.T, cookie *http.Cookie, kind uuid.UUID, title, slug string) {
	t.Helper()
	var draft storage.ContentStatus
	server.do(t, cookie, http.MethodPost, "/api/v1/content", map[string]any{
		"type_id": kind, "locale": "en", "title": title, "slug": slug, "body": []any{}, "values": []any{},
	}, 0, http.StatusCreated, &draft)
	server.do(t, cookie, http.MethodPost, "/api/v1/content/"+draft.ContentID.String()+"/publication", map[string]any{
		"revision": draft.DraftRevision, "path": "/en/" + slug, "visibility": "public",
	}, draft.Version, http.StatusOK, nil)
}
