package mail

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/Pressprout/internal/storage"
	kitmailgun "github.com/RCooLeR/kit/mailgun"
	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func TestMailgunRoutesAndSubmission(t *testing.T) {
	document := []byte(`{"version":1,"default":"primary","connections":{"primary":{"transport":"mailgun","region":"eu","domain":"example.test","token_file":"/secret","from_address":"override@example.test"}}}`)
	routes, err := buildRoutes(document, routeSource{dir: "."}, nil)
	if err != nil {
		t.Fatal(err)
	}
	transport := routes.connections["primary"].transport.(*mailgunTransport)
	calls, before := 0, false
	transport.client, err = kitmailgun.New(kitmailgun.Options{
		Region: "eu", Domain: "example.test", APIKey: "fixture", Timeout: time.Second,
		Transport: postmarkRoundTrip(func(r *http.Request) (*http.Response, error) {
			calls++
			if !before {
				t.Fatal("submission preceded durable boundary")
			}
			if err := r.ParseMultipartForm(2 << 20); err != nil {
				t.Fatal(err)
			}
			if r.FormValue("from") != "override@example.test" || r.FormValue("to") != "recipient@example.test" ||
				r.FormValue("text") != "body" || r.FormValue("html") == "" {
				t.Fatal("unexpected message")
			}
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{},
				Body: io.NopCloser(strings.NewReader(`{"id":"<receipt@example.test>","message":"queued"}`)), Request: r}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	claim := storage.MailClaim{Intent: storage.MailIntent{From: "original@example.test", To: "recipient@example.test", Subject: "subject", Body: "body"}}
	result, err := transport.send(t.Context(), claim, func(context.Context) error { before = true; return nil })
	if err != nil || calls != 1 || result.state != "accepted" || result.receipt.Provider != "mailgun" ||
		result.receipt.ID != "<receipt@example.test>" {
		t.Fatalf("unexpected result: %+v, %v", result, err)
	}
	report := Describe(routes, false)
	if len(report.Connections) != 1 || report.Connections[0].Transport != "mailgun" ||
		!report.Connections[0].Authentication {
		t.Fatal("missing redacted report")
	}
}

func TestMailgunInvalidRoutesAndBoundary(t *testing.T) {
	for _, doc := range []string{`{"version":1,"default":"x","connections":{"x":{"transport":"mailgun"}}}`, `{"version":1,"default":"x","connections":{"x":{"transport":"mailgun","region":"elsewhere","domain":"example.test","token_file":"/secret"}}}`, `{"version":1,"default":"x","connections":{"x":{"transport":"mailgun","region":"us","domain":"x/path","token_file":"/secret"}}}`, `{"version":1,"default":"x","connections":{"x":{"transport":"mailgun","region":"us","domain":"example.test","token_file":"/secret","message_stream":"bad"}}}`} {
		if _, err := buildRoutes([]byte(doc), routeSource{dir: "."}, nil); err == nil {
			t.Fatal("accepted invalid route")
		}
	}
	document := []byte(`{"version":1,"default":"primary","connections":{"primary":{"transport":"mailgun","region":"eu","domain":"example.test","token_file":"/secret","from_address":"override@example.test"}}}`)
	routes, err := buildRoutes(document, routeSource{dir: "."}, nil)
	if err != nil {
		t.Fatal(err)
	}
	transport := routes.connections["primary"].transport.(*mailgunTransport)
	calls := 0
	transport.client, err = kitmailgun.New(kitmailgun.Options{Region: "us", Domain: "example.test", APIKey: "fixture", Timeout: time.Second,
		Transport: postmarkRoundTrip(func(*http.Request) (*http.Response, error) { calls++; return nil, errors.New("private") })})
	if err != nil {
		t.Fatal(err)
	}
	sentinel := errors.New("boundary refused")
	_, err = transport.send(t.Context(), storage.MailClaim{Intent: storage.MailIntent{From: "from@example.test", To: "to@example.test", Subject: "test", Body: "body"}},
		func(context.Context) error { return sentinel })
	if !errors.Is(err, sentinel) || calls != 0 {
		t.Fatal("boundary failure submitted")
	}
}

func TestMailgunUnconfirmedReceiptNeedsReview(t *testing.T) {
	for _, reply := range []string{`{"message":"queued"}`, `{"id":"` + strings.Repeat("x", 257) + `"}`} {
		calls := 0
		client, err := kitmailgun.New(kitmailgun.Options{Region: "us", Domain: "example.test", APIKey: "fixture", Timeout: time.Second,
			Transport: postmarkRoundTrip(func(r *http.Request) (*http.Response, error) {
				calls++
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(reply)), Request: r}, nil
			})})
		if err != nil {
			t.Fatal(err)
		}
		provider := &mailgunTransport{client: client}
		claim := storage.MailClaim{Intent: storage.MailIntent{From: "from@example.test", To: "to@example.test", Subject: "subject", Body: "body"}}
		before := false
		result, err := provider.send(t.Context(), claim, func(context.Context) error { before = true; return nil })
		if err != nil || !before || calls != 1 || result.state != "unknown" ||
			result.code != "mailgun_unconfirmed" || result.receipt != (storage.MailReceipt{}) {
			t.Fatal("unconfirmed acknowledgement must remain unknown without a retained receipt")
		}
	}
}

func TestMailgunWorkerContract(t *testing.T) {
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
	client, err := kitmailgun.New(kitmailgun.Options{Region: "us", Domain: "example.test", APIKey: "fixture", Timeout: time.Second,
		Transport: postmarkRoundTrip(func(r *http.Request) (*http.Response, error) {
			calls++
			if err := r.ParseMultipartForm(2 << 20); err != nil {
				t.Fatal(err)
			}
			reply := `{"id":"<private@example.test>"}`
			switch r.FormValue("subject") {
			case "missing":
				reply = `{"message":"queued"}`
			case "oversized":
				reply = `{"id":"` + strings.Repeat("x", 257) + `"}`
			}
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(reply)), Request: r}, nil
		})})
	if err != nil {
		t.Fatal(err)
	}
	routes := &Routes{defaultKey: "primary", connections: map[string]namedConnection{
		"primary": {transport: &mailgunTransport{client: client}, fallback: "backup"},
		"backup":  {transport: &mailgunTransport{client: client}},
	}}
	site := uuid.New()
	for _, subject := range []string{"accepted", "missing", "oversized"} {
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
		if subject == "accepted" {
			if got.State != "accepted" || len(detail.History) != 1 || detail.History[0].Provider != "mailgun" || !detail.History[0].ReceiptAvailable {
				t.Fatal("accepted receipt unavailable")
			}
		} else {
			if got.State != "unknown" || got.Code != "mailgun_unconfirmed" || len(detail.History) != 1 || detail.History[0].ReceiptAvailable {
				t.Fatal("unconfirmed acknowledgement misclassified")
			}
			if _, err = routes.RunNext(ctx, store, site, queued.ID); !errors.Is(err, storage.ErrNotFound) {
				t.Fatal("unknown submission was retried")
			}
		}
	}
	if calls != 3 {
		t.Fatal("unexpected provider submission or fallback")
	}
}
