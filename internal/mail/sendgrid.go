package mail

import (
	"context"
	"time"

	kitsendgrid "github.com/RCooLeR/kit/sendgrid"

	"github.com/RCooLeR/Pressprout/internal/mail/templates"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type sendgridTransport struct {
	client       *kitsendgrid.Client
	region, from string
	recoveryKey  *RecoveryKey
}

func (c connectionSettings) sendgrid(src routeSource, key *RecoveryKey) (*sendgridTransport, error) {
	if c.Region == nil || c.Domain != nil || c.TokenFile == nil || c.MessageStream != nil ||
		c.EventServerID != nil || c.ConfigurationSet != nil || c.Address != "" || c.Mode != nil ||
		c.Username != "" || c.PasswordFile != "" || c.AllowLocalPlaintext || c.MatchReturnPath {
		return nil, errInvalidRoutes
	}
	token, err := src.secret(*c.TokenFile, "SendGrid token file")
	if err != nil {
		return nil, err
	}
	from := ""
	if c.FromAddress != nil {
		from = *c.FromAddress
		if !storage.ValidMailAddress(from) {
			return nil, errInvalidRoutes
		}
	}
	client, err := kitsendgrid.New(kitsendgrid.Options{
		Region: *c.Region, APIKey: token, Timeout: 20 * time.Second,
	})
	if err != nil {
		return nil, errInvalidRoutes
	}
	return &sendgridTransport{client: client, region: *c.Region, from: from, recoveryKey: key}, nil
}

func (s *sendgridTransport) send(ctx context.Context, claim storage.MailClaim, beforeSubmit func(context.Context) error) (outcome, error) {
	body, result := deliveryBody(claim.Intent, s.recoveryKey)
	if result.state != "" {
		return result, nil
	}
	from := s.from
	if from == "" {
		from = claim.Intent.From
	}
	sent, err := s.client.Send(ctx, kitsendgrid.Message{
		From: from, To: claim.Intent.To, Subject: claim.Intent.Subject, Text: body, HTML: templates.HTML(body, claim.Intent.Locale),
	}, beforeSubmit)
	if err != nil {
		return outcome{}, err
	}
	switch sent.State {
	case kitsendgrid.Accepted:
		receipt := storage.MailReceipt{}
		if sent.MessageID != "" {
			receipt = storage.MailReceipt{Provider: "sendgrid", ID: sent.MessageID}
		}
		return outcome{state: "accepted", code: "sendgrid_accepted", receipt: receipt}, nil
	case kitsendgrid.Rejected:
		return outcome{state: "failed", code: "sendgrid_rejected"}, nil
	case kitsendgrid.Throttled:
		return outcome{state: "transient", code: "sendgrid_rate_limit"}, nil
	case kitsendgrid.NotSubmitted:
		return outcome{state: "transient", code: "sendgrid_prepare"}, nil
	default:
		return outcome{state: "unknown", code: "sendgrid_unconfirmed"}, nil
	}
}
