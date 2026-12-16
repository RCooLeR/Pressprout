package mail

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/Pressprout/internal/storage"
	kitsendgrid "github.com/RCooLeR/kit/sendgrid"
	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func TestSendGridRoutesAndBoundary(t *testing.T) {
	document := []byte(`{"version":1,"default":"primary","connections":{"primary":{"transport":"sendgrid","region":"eu","token_file":"/secret","from_address":"override@example.test"}}}`)
	routes, err := buildRoutes(document, routeSource{dir: "."}, nil)
	if err != nil {
		t.Fatal(err)
	}
	transport := routes.connections["primary"].transport.(*sendgridTransport)
	calls, before := 0, false
	transport.client, err = kitsendgrid.New(kitsendgrid.Options{Region: "eu", APIKey: "fixture", Timeout: time.Second,
		Transport: postmarkRoundTrip(func(r *http.Request) (*http.Response, error) {
			calls++
			if !before {
				t.Fatal("submission before boundary")
			}
			var data map[string]any
			if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
				t.Fatal(err)
			}
			if data["from"].(map[string]any)["email"] != "override@example.test" {
				t.Fatal("sender override missing")
			}
			return &http.Response{StatusCode: http.StatusAccepted, Header: http.Header{"X-Message-Id": {"receipt"}},
				Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
		})})
	if err != nil {
		t.Fatal(err)
	}
	claim := storage.MailClaim{Intent: storage.MailIntent{From: "original@example.test", To: "recipient@example.test", Subject: "subject", Body: "body"}}
	result, err := transport.send(t.Context(), claim, func(context.Context) error { before = true; return nil })
	if err != nil || calls != 1 || result.state != "accepted" || result.receipt.Provider != "sendgrid" || result.receipt.ID != "receipt" {
		t.Fatal("incorrect receipt")
	}
	report := Describe(routes, false)
	if len(report.Connections) != 1 || report.Connections[0].Transport != "sendgrid" || !report.Connections[0].Authentication {
		t.Fatal("incorrect report")
	}
}

func TestSendGridInvalidRoutes(t *testing.T) {
	for _, doc := range []string{`{"version":1,"default":"x","connections":{"x":{"transport":"sendgrid"}}}`, `{"version":1,"default":"x","connections":{"x":{"transport":"sendgrid","region":"other","token_file":"/secret"}}}`, `{"version":1,"default":"x","connections":{"x":{"transport":"sendgrid","region":"us","domain":"bad","token_file":"/secret"}}}`, `{"version":1,"default":"x","connections":{"x":{"transport":"sendgrid","region":"us","message_stream":"bad","token_file":"/secret"}}}`} {
		if _, err := buildRoutes([]byte(doc), routeSource{dir: "."}, nil); err == nil {
			t.Fatal("invalid route accepted")
		}
	}
}

func TestSendGridWorkerContract(t *testing.T) {
	dsn, name := os.Getenv("PRESSPROUT_TEST_DSN"), os.Getenv("PRESSPROUT_TEST_DATABASE")
	engine := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE"))
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || dsn == "" {
		t.Skip("requires disposable database")
	}
	if !regexp.MustCompile("^ps_[a-f0-9]{32}$").MatchString(name) {
		t.Fatal("invalid disposable database")
	}
	switch engine {
	case storage.PostgreSQL:
		cfg, err := pgx.ParseConfig(dsn)
		if err != nil || cfg.Database != name || cfg.Host != "127.0.0.1" || cfg.Port != 5432 || len(cfg.Fallbacks) != 0 {
			t.Fatal("not a local disposable PostgreSQL database")
		}
	case storage.MySQL, storage.MariaDB:
		cfg, err := mysql.ParseDSN(dsn)
		if err != nil || cfg.DBName != name || cfg.Net != "tcp" || cfg.Addr != "127.0.0.1:3306" {
			t.Fatal("not a local disposable MySQL database")
		}
	default:
		t.Fatal("unsupported test database")
	}
	ctx := t.Context()
	if err := storage.Migrate(ctx, engine, dsn); err != nil {
		t.Fatal(err)
	}
	store, err := storage.Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	calls := 0
	client, err := kitsendgrid.New(kitsendgrid.Options{Region: "us", APIKey: "fixture", Timeout: time.Second,
		Transport: postmarkRoundTrip(func(r *http.Request) (*http.Response, error) {
			calls++
			var data struct {
				Subject string `json:"subject"`
			}
			if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
				t.Fatal(err)
			}
			header := http.Header{"X-Message-Id": {"private-id"}}
			switch data.Subject {
			case "missing":
				header = http.Header{}
			case "duplicate":
				header = http.Header{"X-Message-Id": {"one", "two"}}
			case "oversized":
				header = http.Header{"X-Message-Id": {strings.Repeat("x", 257)}}
			case "lost":
				return nil, errors.New("private provider detail")
			}
			return &http.Response{StatusCode: http.StatusAccepted, Header: header, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
		})})
	if err != nil {
		t.Fatal(err)
	}
	routes := &Routes{defaultKey: "primary", connections: map[string]namedConnection{
		"primary": {transport: &sendgridTransport{client: client}, fallback: "backup"},
		"backup":  {transport: &sendgridTransport{client: client}},
	}}
	site := uuid.New()
	for _, subject := range []string{"receipt", "missing", "duplicate", "oversized", "lost"} {
		queued, err := store.EnqueueMail(ctx, storage.MailIntent{SiteID: site, Key: subject, From: "from@example.test", To: "to@example.test", Subject: subject, Body: "body", Locale: "en", Template: "1", Action: "fixture"})
		if err != nil {
			t.Fatal(err)
		}
		got, err := routes.RunNext(ctx, store, site, queued.ID)
		if err != nil {
			t.Fatal(err)
		}
		detail, err := store.MailDetail(ctx, site, queued.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(detail.History) != 1 {
			t.Fatal("unexpected attempts")
		}
		switch subject {
		case "receipt":
			if got.State != "accepted" || !detail.History[0].ReceiptAvailable || detail.History[0].Provider != "sendgrid" {
				t.Fatal("receipt unavailable")
			}
		case "lost":
			if got.State != "unknown" || got.Code != "sendgrid_unconfirmed" || detail.History[0].ReceiptAvailable {
				t.Fatal("lost response not held")
			}
		default:
			if got.State != "accepted" || detail.History[0].ReceiptAvailable || detail.History[0].Provider != "" {
				t.Fatal("202 must accept without invalid receipt")
			}
		}
		if _, err = routes.RunNext(ctx, store, site, queued.ID); !errors.Is(err, storage.ErrNotFound) {
			t.Fatal("terminal send was retried")
		}
	}
	if calls != 5 {
		t.Fatal("unexpected provider submission or fallback")
	}
}
