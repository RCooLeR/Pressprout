package mail

import (
	"bytes"
	"context"
	"strings"

	"github.com/RCooLeR/kit/directmail"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// directTransport supplies the site's existing queue, recovery envelope and MIME
// contracts to the bounded outbound sender. It opens no listening socket.
type directTransport struct {
	recoveryKey *RecoveryKey
	options     directmail.Options
}

func (d *directTransport) send(ctx context.Context, claim storage.MailClaim, beforeSubmit func(context.Context) error) (outcome, error) {
	body, result := deliveryBody(claim.Intent, d.recoveryKey)
	if result.state != "" {
		return result, nil
	}
	claim.Intent.Body = body
	var message bytes.Buffer
	if err := writeMessage(&message, claim, claim.Intent.From); err != nil || message.Len() > directmail.MaxMessageBytes {
		return outcome{state: "failed", code: "direct_message"}, nil
	}
	options := d.options
	options.HelloName = claim.Intent.From[strings.LastIndexByte(claim.Intent.From, '@')+1:]
	client, err := directmail.New(options)
	if err != nil {
		return outcome{state: "failed", code: "direct_sender"}, nil
	}
	delivery, err := client.Send(ctx, directmail.Message{From: claim.Intent.From, To: claim.Intent.To, Data: message.Bytes()}, beforeSubmit)
	if err != nil {
		return outcome{}, err
	}
	state := "failed"
	switch delivery.State {
	case directmail.Accepted:
		state = "accepted"
	case directmail.Transient:
		state = "transient"
	case directmail.Unknown:
		state = "unknown"
	}
	return outcome{state: state, code: delivery.Code}, nil
}
