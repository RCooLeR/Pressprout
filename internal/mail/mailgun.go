package mail

import (
	"context"
	"time"

	kitmailgun "github.com/RCooLeR/kit/mailgun"

	"github.com/RCooLeR/Pressprout/internal/mail/templates"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type mailgunTransport struct {
	client       *kitmailgun.Client
	region, from string
	recoveryKey  *RecoveryKey
}

func (c connectionSettings) mailgun(src routeSource, key *RecoveryKey) (*mailgunTransport, error) {
	if c.Region == nil || c.Domain == nil || c.TokenFile == nil || c.MessageStream != nil ||
		c.EventServerID != nil || c.ConfigurationSet != nil || c.Address != "" || c.Mode != nil ||
		c.Username != "" || c.PasswordFile != "" || c.AllowLocalPlaintext || c.MatchReturnPath {
		return nil, errInvalidRoutes
	}
	token, err := src.secret(*c.TokenFile, "Mailgun token file")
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
	client, err := kitmailgun.New(kitmailgun.Options{
		Region: *c.Region, Domain: *c.Domain, APIKey: token, Timeout: 20 * time.Second,
	})
	if err != nil {
		return nil, errInvalidRoutes
	}
	return &mailgunTransport{client: client, region: *c.Region, from: from, recoveryKey: key}, nil
}

func (s *mailgunTransport) send(ctx context.Context, claim storage.MailClaim, beforeSubmit func(context.Context) error) (outcome, error) {
	body, result := deliveryBody(claim.Intent, s.recoveryKey)
	if result.state != "" {
		return result, nil
	}
	from := s.from
	if from == "" {
		from = claim.Intent.From
	}
	sent, err := s.client.Send(ctx, kitmailgun.Message{
		From: from, To: claim.Intent.To, Subject: claim.Intent.Subject, Text: body, HTML: templates.HTML(body, claim.Intent.Locale),
	}, beforeSubmit)
	if err != nil {
		return outcome{}, err
	}
	switch sent.State {
	case kitmailgun.Accepted:
		return outcome{state: "accepted", code: "mailgun_accepted", receipt: storage.MailReceipt{Provider: "mailgun", ID: sent.MessageID}}, nil
	case kitmailgun.Rejected:
		return outcome{state: "failed", code: "mailgun_rejected"}, nil
	case kitmailgun.Throttled:
		return outcome{state: "transient", code: "mailgun_rate_limit"}, nil
	case kitmailgun.NotSubmitted:
		return outcome{state: "transient", code: "mailgun_prepare"}, nil
	default:
		return outcome{state: "unknown", code: "mailgun_unconfirmed"}, nil
	}
}
