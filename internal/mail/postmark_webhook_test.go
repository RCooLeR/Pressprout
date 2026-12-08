package mail

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestPostmarkWebhookRejectsUnsafeRequests(t *testing.T) {
	password := strings.Repeat("a", 64)
	file := filepath.Join(t.TempDir(), "webhook-password")
	if err := os.WriteFile(file, []byte(password), 0600); err != nil {
		t.Fatal(err)
	}
	handler := &PostmarkEventHandler{Store: &storage.Store{}, SiteID: uuid.New(), Username: "postmark", PasswordFile: file, Key: storage.NewPostmarkEventKey([32]byte{1})}
	tests := []struct {
		name, body, user, password string
		duplicateAuth              bool
		want                       int
	}{
		{name: "bad credentials", body: `{}`, user: "postmark", password: "wrong", want: http.StatusUnauthorized},
		{name: "duplicate credentials", body: `{}`, user: "postmark", password: password, duplicateAuth: true, want: http.StatusUnauthorized},
		{name: "malformed body", body: `{`, user: "postmark", password: password, want: http.StatusBadRequest},
		{name: "duplicate JSON field", body: `{"RecordType":"Delivery","RecordType":"Bounce"}`, user: "postmark", password: password, want: http.StatusBadRequest},
		{name: "unknown event", body: `{"RecordType":"Other","MessageID":"d6eedb38-ee64-43c5-86c0-e6a604b3bcb2"}`, user: "postmark", password: password, want: http.StatusUnprocessableEntity},
		{name: "too large", body: strings.Repeat("x", maxPostmarkEventBody+1), user: "postmark", password: password, want: http.StatusRequestEntityTooLarge},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "https://example.test/hooks/postmark/1", strings.NewReader(tc.body))
			r.SetPathValue("generation", "1")
			r.SetBasicAuth(tc.user, tc.password)
			if tc.duplicateAuth {
				r.Header.Add("Authorization", "Basic invalid")
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("status=%d want=%d", w.Code, tc.want)
			}
			if strings.Contains(w.Body.String(), password) || strings.Contains(w.Body.String(), tc.body) && len(tc.body) > 4 {
				t.Fatal("webhook response exposed request data")
			}
		})
	}
}
