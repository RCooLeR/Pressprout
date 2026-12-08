package mail

import (
	"context"
	"errors"
	"regexp"
	"sync"
	"time"

	"github.com/RCooLeR/kit/awsses"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/aws-sdk-go-v2/service/sesv2/types"

	"github.com/RCooLeR/Pressprout/internal/mail/templates"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

var sesRegion = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)+$`)
var sesConfigurationSet = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

type sesTransport struct {
	region, configurationSet, from string
	recoveryKey                    *RecoveryKey
	mu                             sync.Mutex
	client                         *awsses.Client
	load                           func(context.Context, string) (aws.Config, error)
}

func (c connectionSettings) ses(key *RecoveryKey) (*sesTransport, error) {
	if c.Domain != nil || c.Region == nil || len(*c.Region) > 64 || !sesRegion.MatchString(*c.Region) || c.TokenFile != nil ||
		c.MessageStream != nil || c.EventServerID != nil || c.Address != "" || c.Mode != nil || c.Username != "" || c.PasswordFile != "" ||
		c.AllowLocalPlaintext || c.MatchReturnPath {
		return nil, errInvalidRoutes
	}
	set, from := "", ""
	if c.ConfigurationSet != nil {
		set = *c.ConfigurationSet
		if !sesConfigurationSet.MatchString(set) {
			return nil, errInvalidRoutes
		}
	}
	if c.FromAddress != nil {
		from = *c.FromAddress
		if !storage.ValidMailAddress(from) {
			return nil, errInvalidRoutes
		}
	}
	return &sesTransport{region: *c.Region, configurationSet: set, from: from, recoveryKey: key}, nil
}

func (s *sesTransport) sesClient(ctx context.Context) (*awsses.Client, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client != nil {
		return s.client, nil
	}
	load := s.load
	if load == nil {
		load = func(ctx context.Context, region string) (aws.Config, error) {
			return config.LoadDefaultConfig(ctx, config.WithRegion(region))
		}
	}
	cfg, err := load(ctx, s.region)
	if err != nil {
		return nil, errors.New("load SES configuration")
	}
	client, err := awsses.New(awsses.Options{Config: cfg, Timeout: 20 * time.Second})
	if err != nil {
		return nil, errors.New("invalid SES configuration")
	}
	s.client = client
	return client, nil
}

func (s *sesTransport) send(ctx context.Context, claim storage.MailClaim, beforeSubmit func(context.Context) error) (outcome, error) {
	body, result := deliveryBody(claim.Intent, s.recoveryKey)
	if result.state != "" {
		return result, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	client, err := s.sesClient(ctx)
	if err != nil {
		return outcome{state: "transient", code: "ses_configuration"}, nil
	}
	from := s.from
	if from == "" {
		from = claim.Intent.From
	}
	input := &sesv2.SendEmailInput{FromEmailAddress: aws.String(from), Destination: &types.Destination{ToAddresses: []string{claim.Intent.To}},
		Content: &types.EmailContent{Simple: &types.Message{Subject: &types.Content{Charset: aws.String("UTF-8"), Data: aws.String(claim.Intent.Subject)},
			Body: &types.Body{Text: &types.Content{Charset: aws.String("UTF-8"), Data: aws.String(body)}, Html: &types.Content{Charset: aws.String("UTF-8"), Data: aws.String(templates.HTML(body, claim.Intent.Locale))}}}}}
	if s.configurationSet != "" {
		input.ConfigurationSetName = aws.String(s.configurationSet)
	}
	sent, err := client.Send(ctx, input, beforeSubmit)
	if err != nil {
		return outcome{}, err
	}
	switch sent.State {
	case awsses.Accepted:
		return outcome{state: "accepted", code: "ses_accepted", receipt: storage.MailReceipt{Provider: "ses", ID: sent.MessageID}}, nil
	case awsses.Rejected:
		return outcome{state: "failed", code: "ses_rejected"}, nil
	case awsses.Throttled:
		return outcome{state: "transient", code: "ses_429"}, nil
	case awsses.NotSubmitted:
		return outcome{state: "transient", code: "ses_prepare"}, nil
	default:
		return outcome{state: "unknown", code: "ses_unconfirmed"}, nil
	}
}
