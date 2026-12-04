package remotemcp

import "testing"

func TestRoleWriteArguments(t *testing.T) {
	for _, raw := range []string{`{"id":"admin","label":"Bad"}`, `{"id":"custom:ok","label":"Ok","admin_email":"hidden"}`, `{"id":"custom:ok","label":null}`, `{"id":"custom:ok","label":"Ok","label":"Again"}`, `{"id":"custom:ok","label":"Ok","if_match":"1"}`} {
		if _, _, err := parseRoleWrite([]byte(raw), "createManagedUserRole"); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	for _, raw := range []string{`{"id":"custom:ok","label":"Ok","if_match":"1"}`, `{"id":"custom:ok","label":"Ok","if_match":"W/\"1\""}`, `{"id":"custom:ok","label":"Ok","if_match":"\"0\""}`} {
		if _, _, err := parseRoleWrite([]byte(raw), "updateManagedUserRole"); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	if _, version, err := parseRoleWrite([]byte(`{"id":"custom:ok","label":"Ok","capabilities":[],"if_match":"\"3\""}`), "updateManagedUserRole"); err != nil || version != 3 {
		t.Fatal(version, err)
	}
}
