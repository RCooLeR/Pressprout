package mail

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestRoutesReferenceFile(t *testing.T) {
	document := []byte(`{"version":1,"default":"primary","fallback":"backup","connections":{
		"primary":{"address":"smtp.example.org:587","username":"mailer","password_file":"/files/primary"},
		"backup":{"transport":"postmark","token_file":"/files/./backup"}}}`)
	for key, want := range map[string]bool{"primary": true, "backup": true, "other": false} {
		if got, err := RoutesReferenceFile(document, filepath.Join("/files", key)); err != nil || got != want {
			t.Fatalf("%s: got %v, %v", key, got, err)
		}
	}
}

func TestValidateRoutesDocumentReadsNoFiles(t *testing.T) {
	valid := `{"version":1,"default":"primary","fallback":"backup","connections":{
		"primary":{"address":"smtp.example.org:587","username":"mailer","password_file":"/run/secrets/smtp-password"},
		"backup":{"transport":"postmark","token_file":"C:\\secrets\\postmark-token","message_stream":"outbound"}},
		"senders":{"news@example.org":"backup"}}`
	if err := ValidateRoutesDocument([]byte(valid)); err != nil {
		t.Fatalf("valid document refused: %v", err)
	}
	for name, document := range map[string]string{
		"relative password file": `{"version":1,"default":"p","connections":{"p":{"address":"smtp.example.org:587","username":"u","password_file":"secret"}}}`,
		"secret value":           `{"version":1,"default":"p","connections":{"p":{"address":"smtp.example.org:587","username":"u","password":"hunter2"}}}`,
		"null credential":        `{"version":1,"default":"p","connections":{"p":{"address":"smtp.example.org:587","username":"u","password_file":null}}}`,
		"unknown default":        `{"version":1,"default":"x","connections":{"p":{"address":"smtp.example.org:587"}}}`,
		"wrong version":          `{"version":2,"default":"p","connections":{"p":{"address":"smtp.example.org:587"}}}`,
		"not an object":          `[]`,
	} {
		err := ValidateRoutesDocument([]byte(document))
		if err == nil {
			t.Fatalf("%s accepted", name)
		}
		if strings.Contains(err.Error(), "hunter2") || strings.Contains(err.Error(), "smtp.example.org") {
			t.Fatalf("%s: error reveals settings: %v", name, err)
		}
	}
	if !absoluteReference("/run/secrets/x") || !absoluteReference(`D:\secrets\x`) || !absoluteReference(`\\host\share\x`) ||
		absoluteReference("secrets/x") || absoluteReference("C:x") {
		t.Fatal("absolute reference rules")
	}
}

func TestLoadSiteRoutesReadsCredentialFilesOnTheWorkerHost(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(dir, "smtp-password")
	if err := os.WriteFile(secret, []byte("worker-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	reference, _ := json.Marshal(secret)
	document := `{"version":1,"default":"primary","connections":{"primary":{"address":"smtp.example.org:587","username":"mailer","password_file":` +
		string(reference) + `}}}`
	routes, err := LoadSiteRoutes([]byte(document), nil)
	if err != nil {
		t.Fatal(err)
	}
	if routes.connections["primary"].transport.(*SMTP).config.Password != "worker-secret" {
		t.Fatal("password file not read")
	}
	report := Describe(routes, false)
	raw, _ := json.Marshal(report)
	if report.Configuration != "site" || !report.Connections[0].Authentication || strings.Contains(string(raw), "worker-secret") ||
		strings.Contains(string(raw), "smtp-password") || strings.Contains(string(raw), "mailer") {
		t.Fatalf("site routes report: %s", raw)
	}
	missing := strings.Replace(document, "smtp-password", "missing-password", 1)
	if _, err := LoadSiteRoutes([]byte(missing), nil); err == nil || strings.Contains(err.Error(), dir) {
		t.Fatalf("missing credential file: %v", err)
	}
	empty := NewSiteRoutes(nil, uuid.New(), nil)
	if report := Describe(empty, false); report.Configuration != "site" || report.Generation != 0 || len(report.Connections) != 0 {
		t.Fatalf("site routes before loading: %+v", report)
	}
}

func TestLoadMailSearchKey(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "search.key")
	if err := os.WriteFile(path, []byte(strings.Repeat("ab", 32)+"\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	key, err := LoadMailSearchKey(path)
	if err != nil {
		t.Fatal(err)
	}
	site := uuid.New()
	digest := key.Digest(site, " Reader@Example.ORG ")
	if digest != key.Digest(site, "reader@example.org") || digest == key.Digest(uuid.New(), "reader@example.org") || len(digest) != 64 {
		t.Fatal("digest normalization or site binding")
	}
	other := storage.NewMailSearchKey([32]byte{1})
	if other.Digest(site, "reader@example.org") == digest {
		t.Fatal("digest does not depend on the key")
	}
	if err := os.WriteFile(path, []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadMailSearchKey(path); err == nil {
		t.Fatal("short key accepted")
	}
}
