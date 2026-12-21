package remotemcp

import (
	"context"
	"net/url"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/mail"
	"github.com/RCooLeR/Pressprout/internal/mail/templates"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (s *Server) registerMailTests(server toolRegistrar, c caller, grant callerGrant) {
	schema := objectSchema(map[string]any{
		"notification": map[string]any{"type": "string", "description": "Key from list_mail_templates."},
		"locale":       map[string]any{"type": "string"},
		"subject":      map[string]any{"type": "string", "description": "Send with body to test unsaved changes. Omit both to use the effective template."},
		"body":         map[string]any{"type": "string"},
	}, "notification", "locale")
	server.AddTool(&mcp.Tool{
		Name: "preview_mail_template", Description: "Render the effective or supplied notification with sample values. Returns validation problems, subject, text and HTML without saving or sending.",
		InputSchema: schema, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)},
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return s.renderMailTest(ctx, c, req.Params.Arguments, false)
	})
	if grant.CanMutatePublic() {
		server.AddTool(&mcp.Tool{
			Name: "send_test_email", Description: "Queue a sample of a notification to the connected operator's own recovery mailbox. Requires a configured sender. Follow mail_id in list_mail_queue to check worker delivery.",
			InputSchema: schema, Annotations: &mcp.ToolAnnotations{OpenWorldHint: new(true)},
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return s.renderMailTest(ctx, c, req.Params.Arguments, true)
		})
	}
}

func (s *Server) renderMailTest(ctx context.Context, c caller, raw []byte, send bool) (*mcp.CallToolResult, error) {
	in, ok := decodeTool[struct {
		Notification string  `json:"notification"`
		Locale       string  `json:"locale"`
		Subject      *string `json:"subject"`
		Body         *string `json:"body"`
	}](raw, 64<<10)
	if !ok || (in.Body == nil) != (in.Subject == nil) {
		return toolFailure("Provide notification and locale. Include both subject and body to try unsaved changes."), nil
	}
	n, found := templates.Lookup(in.Notification)
	if !found {
		return toolFailure("Choose a notification key from list_mail_templates."), nil
	}
	locale, err := storage.CanonicalLocale(in.Locale)
	if err != nil || locale == "und" {
		return toolFailure("Use a valid BCP 47 locale."), nil
	}
	live, err := s.readCallerGrant(ctx, c)
	if err != nil || !live.SiteWide("settings") || (send && !live.CanMutatePublic()) {
		return toolFailure("Mail previews require site-wide settings access and test sends require OAuth."), nil
	}
	var text templates.Text
	if in.Subject != nil {
		text = templates.Text{Subject: *in.Subject, Body: templates.NormalizeBody(*in.Body)}
	} else {
		stored, err := s.Store.MailTemplatesFor(ctx, s.Site, n.Key, templates.Candidates(locale))
		if err != nil {
			return toolFailure("Could not load the mail template."), nil
		}
		text = n.Resolve(locale, stored).Text
	}
	origin, _ := url.Parse(s.Origin)
	problems := n.Validate(text)
	subject, body := n.Render(text, mail.SampleValues(n, origin))
	if !send {
		return jsonResult(map[string]any{"subject": subject, "text": body, "html": templates.HTML(body, locale), "problems": append([]templates.Problem{}, problems...)})
	}
	if len(problems) > 0 {
		return toolFailure("Fix validation problems from preview_mail_template before sending."), nil
	}
	from := s.MailFrom
	if from == "" {
		settings, err := s.Store.MailSettings(ctx, s.Site)
		if err != nil || settings.NotificationSender == "" {
			return toolFailure("Configure the notification sender or --mail-from first."), nil
		}
		from = settings.NotificationSender
	}
	to, err := s.Store.OperatorMailbox(ctx, s.Site, live.ActorID)
	if err != nil {
		return toolFailure("A recovery address on your account is needed for a test send."), nil
	}
	status, err := s.Store.EnqueueMail(ctx, storage.MailIntent{SiteID: s.Site, Key: "mail-test:" + uuid.NewString(), From: from, To: to,
		Subject: templates.TestSubject(locale, subject), Body: body, Locale: locale, Template: templates.TestVersion(n.Key), Action: templates.TestAction})
	if err != nil {
		return toolFailure("Could not confirm the test email. Check list_mail_queue before retrying."), nil
	}
	return jsonResult(status)
}
