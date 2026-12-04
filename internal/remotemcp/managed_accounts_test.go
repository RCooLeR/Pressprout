package remotemcp

import (
	"github.com/google/uuid"
	"testing"
)

func TestManagedAccountArguments(t *testing.T) {
	id := uuid.NewString()
	for _, raw := range []string{`{}`, `{"user_id":"bad"}`, `{"user_id":null}`, `{"user_id":"` + id + `","admin_email":"x"}`, `{"user_id":"` + id + `","user_id":"` + id + `"}`} {
		if _, _, err := parseManagedAccount("getManagedUser", []byte(raw)); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	if got, _, err := parseManagedAccount("getManagedUser", []byte(`{"user_id":"`+id+`"}`)); err != nil || got.String() != id {
		t.Fatal(got, err)
	}
	for _, raw := range []string{`{"limit":0}`, `{"limit":101}`, `{"after":"UPPER"}`, `{"role":"site.operate"}`, `{"admin_email":"x"}`} {
		if _, _, err := parseManagedAccount("listManagedUsers", []byte(raw)); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	if _, _, err := parseManagedAccount("countManagedUsers", []byte(`{"limit":1}`)); err == nil {
		t.Fatal("count accepted unused selector")
	}
}
