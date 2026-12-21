package mail

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestDescribeReportsTransportWithoutSecrets(t *testing.T) {
	if got := Describe(nil, false); got.Configuration != "none" || got.Connections == nil || len(got.Connections) != 0 {
		t.Fatalf("no transport: %+v", got)
	}
	single, err := NewSMTP(SMTPConfig{Address: "smtp.example.test:587", Mode: "starttls", Username: "notices", Password: "single-secret"})
	if err != nil {
		t.Fatal(err)
	}
	report := Describe(single, true)
	if report.Configuration != "smtp" || !report.FailureAlerts || report.RecoveryKey || len(report.Connections) != 1 ||
		report.Connections[0] != (ConnectionReport{Transport: "smtp", Address: "smtp.example.test:587", Security: "starttls", Authentication: true}) {
		t.Fatalf("single SMTP: %+v", report)
	}

	dir := t.TempDir()
	for name, contents := range map[string]string{"smtp-password": "route-secret\n", "postmark-token": "postmark-secret-token\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	routesFile := filepath.Join(dir, "routes.json")
	if err := os.WriteFile(routesFile, []byte(`{"version":1,"default":"transactional","fallback":"backup",
		"connections":{
			"transactional":{"address":"smtp.example.test:587","username":"notices","password_file":"smtp-password"},
			"backup":{"address":"standby.example.test:465","mode":"implicit","from_address":"notices@example.test","match_return_path":true},
			"postmark":{"transport":"postmark","token_file":"postmark-token","message_stream":"outbound","from_address":"notices@example.test"}
		},
		"senders":{"news@example.test":"postmark"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	routes, err := LoadRoutes(routesFile)
	if err != nil {
		t.Fatal(err)
	}
	report = Describe(routes, false)
	want := []ConnectionReport{
		{Key: "backup", Transport: "smtp", Address: "standby.example.test:465", Security: "implicit", FromAddress: "notices@example.test", MatchReturnPath: true},
		{Key: "postmark", Transport: "postmark", Security: "https", Authentication: true, FromAddress: "notices@example.test", MessageStream: "outbound"},
		{Key: "transactional", Transport: "smtp", Address: "smtp.example.test:587", Security: "starttls", Authentication: true, Fallback: "backup"},
	}
	if report.Configuration != "routes" || report.Default != "transactional" || report.Fallback != "backup" || report.SenderRoutes != 1 ||
		len(report.Connections) != len(want) {
		t.Fatalf("routes: %+v", report)
	}
	for i := range want {
		if report.Connections[i] != want[i] {
			t.Fatalf("connection %d: %+v, want %+v", i, report.Connections[i], want[i])
		}
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"route-secret", "postmark-secret-token", "notices\"", "smtp-password", "postmark-token", dir} {
		if bytes.Contains(encoded, []byte(secret)) {
			t.Fatalf("report leaks %q: %s", secret, encoded)
		}
	}
}

func TestWriteMessageKeepsTextAndHTMLPartsTogether(t *testing.T) {
	var out bytes.Buffer
	claim := storage.MailClaim{MailStatus: storage.MailStatus{ID: uuid.New(), CreatedAt: time.Now().UTC()},
		Intent: storage.MailIntent{From: "sender@example.test", To: "recipient@example.test", Subject: "Відновлення", Locale: "uk",
			Body: "Привіт <b>&\n\nhttps://desk.example/admin/#reset-password=abc"}}
	rendered, result := deliveryParts(claim.Intent, nil)
	if result.state != "" {
		t.Fatal(result)
	}
	if err := writeMessage(&out, claim, claim.Intent.From, rendered); err != nil {
		t.Fatal(err)
	}
	message, err := mail.ReadMessage(&out)
	if err != nil {
		t.Fatal(err)
	}
	media, params, err := mime.ParseMediaType(message.Header.Get("Content-Type"))
	if err != nil || media != "multipart/alternative" {
		t.Fatalf("content type %q: %v", media, err)
	}
	reader := multipart.NewReader(message.Body, params["boundary"])
	parts := map[string]string{}
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(part) // multipart decodes quoted-printable
		if err != nil {
			t.Fatal(err)
		}
		parts[strings.SplitN(part.Header.Get("Content-Type"), ";", 2)[0]] = string(body)
	}
	if strings.ReplaceAll(parts["text/plain"], "\r\n", "\n") != claim.Intent.Body { // SMTP lines end in CRLF
		t.Fatalf("text part %q", parts["text/plain"])
	}
	html := parts["text/html"]
	if !strings.Contains(html, `lang="uk"`) || !strings.Contains(html, "Привіт &lt;b&gt;&amp;</p>") ||
		!strings.Contains(html, `<a href="https://desk.example/admin/#reset-password=abc"`) {
		t.Fatalf("HTML part does not match the text: %s", html)
	}
}
