package remotemcp

import "testing"

func TestRoleDiscoveryArguments(t *testing.T) {
	for _, raw := range []string{`{"after":"bad"}`, `{"after":null}`, `{"limit":0}`, `{"limit":101}`, `{"limit":1,"limit":2}`, `{"admin_email":"x"}`} {
		if _, err := parseRoleDiscovery("listManagedUserRoles", []byte(raw)); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	if _, err := parseRoleDiscovery("listManagedUserRoles", []byte(`{"after":"custom:alpha","limit":1}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := parseRoleDiscovery("listGrantCapabilities", []byte(`{"after":"custom:alpha"}`)); err == nil {
		t.Fatal("matrix accepted cursor")
	}
}
