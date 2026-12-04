package remotemcp

import (
	"github.com/google/uuid"
	"testing"
)

func TestAccountAuditArguments(t *testing.T) {
	id := uuid.NewString()
	for _, raw := range []string{`{}`, `{"user_id":"bad"}`, `{"user_id":null}`, `{"user_id":"` + id + `","admin_email":"x"}`, `{"user_id":"` + id + `","before":"0"}`} {
		if _, _, err := parseAccountAudit("listManagedUserGrantHistory", []byte(raw)); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	if got, _, err := parseAccountAudit("listManagedUserGrantHistory", []byte(`{"user_id":"`+id+`","before":"3"}`)); err != nil || got.String() != id {
		t.Fatal(got, err)
	}
	for _, raw := range []string{`{"before":"bad"}`, `{"limit":101}`, `{"user_id":"` + id + `","role_id":"custom:one"}`, `{"kind":"private"}`, `{"admin_email":"x"}`} {
		if _, _, err := parseAccountAudit("listAccountActivity", []byte(raw)); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
}
