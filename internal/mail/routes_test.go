package mail

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadRoutes(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "relay-password"), []byte("local-fixture\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "routes.json")
	config := `{
		"version": 1,
		"default": "primary",
		"fallback": "backup",
		"connections": {
			"primary": {"address": "mail.example.org:587", "username": "tester", "password_file": "relay-password"},
			"backup": {"address": "127.0.0.1:2525", "mode": "plain", "allow_local_plaintext": true},
			"bulk": {"address": "bulk.example.org:465", "mode": "implicit"}
		},
		"senders": {"Newsletter@Example.Org": "bulk", "newsletter@example.org": "primary"}
	}`
	if err := os.WriteFile(path, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	recoveryKey := fixtureRecoveryKey(t, "a5")
	routes, err := LoadRoutesWithRecoveryKey(path, recoveryKey)
	if err != nil {
		t.Fatal(err)
	}
	for name, connection := range routes.connections {
		if connection.transport.(*SMTP).config.RecoveryKey != recoveryKey {
			t.Fatalf("SMTP relay %q lacks the recovery key", name)
		}
	}
	primaryConfig := routes.connections["primary"].transport.(*SMTP).config
	if primaryConfig.Mode != "starttls" || primaryConfig.Password != "local-fixture" {
		t.Fatal("invalid default mode or password file contents")
	}
	for _, test := range []struct {
		sender, primary, fallback string
	}{
		{"Newsletter@EXAMPLE.ORG", "bulk", ""},
		{"newsletter@example.org", "primary", "backup"},
		{"other@example.org", "primary", "backup"},
		{"Display <other@example.org>", "", ""},
	} {
		t.Run(test.sender, func(t *testing.T) {
			primary, fallback := routes.Route(test.sender)
			if primary != test.primary || fallback != test.fallback {
				t.Fatalf("Route = (%q, %q), want (%q, %q)", primary, fallback, test.primary, test.fallback)
			}
			if first := routes.connectionKey(test.sender, 1); first != test.primary {
				t.Fatalf("first attempt = %q, want %q", first, test.primary)
			}
			retry := test.primary
			if test.fallback != "" {
				retry = test.fallback
			}
			if got := routes.connectionKey(test.sender, 2); got != retry {
				t.Fatalf("retry = %q, want %q", got, retry)
			}
		})
	}
}

func TestInvalidSMTPRoutes(t *testing.T) {
	const valid = `{"version":1,"default":"primary","connections":{"primary":{"address":"smtp.example.org:587"}},"senders":{"a@example.org":"primary"}}`
	tests := []struct {
		name, old, replacement string
	}{
		{"version", `"version":1`, `"version":2`},
		{"duplicate top-level member", `"version":1`, `"version":1,"version":1`},
		{"duplicate connection key", `"primary":{"address":"smtp.example.org:587"}`, `"primary":{"address":"smtp.example.org:587"},"primary":{"address":"smtp.example.org:587"}`},
		{"duplicate connection field", `"address":"smtp.example.org:587"`, `"address":"smtp.example.org:587","address":"smtp.example.org:587"`},
		{"duplicate sender key", `"a@example.org":"primary"`, `"a@example.org":"primary","a@example.org":"primary"`},
		{"normalized duplicate sender", `"a@example.org":"primary"`, `"a@example.org":"primary","a@EXAMPLE.ORG":"primary"`},
		{"invalid sender", `a@example.org`, `A <a@example.org>`},
		{"invalid connection key", `"primary"`, `"primary key"`},
		{"unknown sender reference", `"a@example.org":"primary"`, `"a@example.org":"missing"`},
		{"sender override requires bare mailbox", `"address":"smtp.example.org:587"`, `"address":"smtp.example.org:587","from_address":"Name <sender@example.org>"`},
		{"empty sender override", `"address":"smtp.example.org:587"`, `"address":"smtp.example.org:587","from_address":""`},
		{"return path requires sender override", `"address":"smtp.example.org:587"`, `"address":"smtp.example.org:587","match_return_path":true`},
		{"opted in without fallback", `"address":"smtp.example.org:587"`, `"address":"smtp.example.org:587","use_fallback":true`},
		{"unknown default", `"default":"primary"`, `"default":"missing"`},
		{"unknown fallback", `"default":"primary"`, `"default":"primary","fallback":"missing"`},
		{"fallback equals default", `"default":"primary"`, `"default":"primary","fallback":"primary"`},
		{"unknown top-level field", `"version":1`, `"version":1,"Default":"primary"`},
		{"inline password", `"address":"smtp.example.org:587"`, `"address":"smtp.example.org:587","password":"fixture"`},
		{"missing password file", `"address":"smtp.example.org:587"`, `"address":"smtp.example.org:587","username":"tester","password_file":"missing-fixture"`},
		{"invalid host", `smtp.example.org:587`, `invalid hostname:587`},
		{"non-loopback plaintext", `"address":"smtp.example.org:587"`, `"address":"smtp.example.org:587","mode":"plain","allow_local_plaintext":true`},
		{"explicit null", `"version":1`, `"version":1,"fallback":null`},
		{"trailing data", valid, valid + " {}"},
		{"size limit", valid, valid + strings.Repeat(" ", maxRoutesBytes)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "routes.json")
			data := strings.ReplaceAll(valid, test.old, test.replacement)
			if err := os.WriteFile(path, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			if routes, err := LoadRoutes(path); err == nil || routes != nil {
				t.Fatal("accepted invalid routes configuration")
			} else if strings.Contains(err.Error(), "fixture") || strings.Contains(err.Error(), path) {
				t.Fatal("configuration error exposed input")
			}
		})
	}
}
