package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/mail/templates"
)

func TestMailDesignPreview(t *testing.T) {
	api := &API{}
	operator := access.Principal{SiteID: uuid.New(), UserID: uuid.New(), Role: access.Admin}
	preview := func(blocks string) (string, string, []templates.Problem) {
		t.Helper()
		data, err := json.Marshal(templates.Text{Subject: "Reset", Body: templates.MJMLPrefix +
			"<mjml><mj-body><mj-section><mj-column>" + blocks + "</mj-column></mj-section></mj-body></mjml>"})
		if err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest("POST", "/", bytes.NewReader(data))
		request.Header.Set("Content-Type", "application/json")
		request.SetPathValue("notification", templates.PasswordReset)
		request.SetPathValue("locale", "en")
		reply := httptest.NewRecorder()
		api.previewMailTemplate(reply, request, operator)
		var result struct {
			Text, HTML string
			Problems   []templates.Problem
		}
		if reply.Code != 200 || json.Unmarshal(reply.Body.Bytes(), &result) != nil {
			t.Fatalf("preview failed: %d", reply.Code)
		}
		return result.Text, result.HTML, result.Problems
	}
	text, html, problems := preview(`<mj-button href="{{reset_link}}">Reset now</mj-button>`)
	if len(problems) != 0 || !strings.Contains(text, "Reset now") || !strings.Contains(text, "sample-link-for-preview") ||
		!strings.Contains(html, "<table") || !strings.Contains(html, "sample-link-for-preview") || strings.Contains(text, "<mj-") {
		t.Fatalf("incorrect design preview: %q %v", text, problems)
	}
	text, html, problems = preview(`<mj-text>{{reset_link}}</mj-text><mj-raw>untrusted</mj-raw>`)
	if len(problems) != 1 || problems[0].Code != "invalid-mjml" || text != "" || html != "" {
		t.Fatal("invalid designs must not become preview markup")
	}
	_, html, problems = preview(`<mj-text>Reset</mj-text><mj-image src="{{reset_link}}"/>`)
	if len(problems) == 0 || html != "" {
		t.Fatal("forbidden image variable produced a preview")
	}
}
