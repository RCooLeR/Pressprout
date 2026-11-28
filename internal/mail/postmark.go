package mail

import (
	"bytes"
	"context"
	"crypto/tls"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/mail/templates"
	"pressprout/internal/storage"
)

const (
	postmarkEndpoint = "https://api.postmarkapp.com/email"
	postmarkTimeout  = 20 * time.Second
	maxPostmarkReply = 16 << 10
)

var postmarkStream = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,79}$`)

type postmarkTransport struct {
	token, stream, from string
	recoveryKey         *RecoveryKey
	client              *http.Client
}

func newPostmarkTransport(token, stream, from string, key *RecoveryKey) (*postmarkTransport, error) {
	if len(token) == 0 || len(token) > 1024 || strings.ContainsFunc(token, func(r rune) bool { return r < 0x21 || r > 0x7e }) {
		return nil, errors.New("Postmark requires a server token file")
	}
	if !postmarkStream.MatchString(stream) {
		return nil, errors.New("configure a valid Postmark message stream ID")
	}
	return &postmarkTransport{token: token, stream: stream, from: from, recoveryKey: key, client: &http.Client{
		Timeout: postmarkTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}, nil
}

type postmarkMessage struct {
	From          string
	To            string
	Subject       string
	TextBody      string
	HtmlBody      string
	MessageStream string
	TrackLinks    string
	TrackOpens    bool
	Headers       []postmarkHeader
}

type postmarkHeader struct{ Name, Value string }

func (p *postmarkTransport) send(ctx context.Context, claim storage.MailClaim, beforeSubmit func(context.Context) error) (outcome, error) {
	body, result := deliveryBody(claim.Intent, p.recoveryKey)
	if result.state != "" {
		return result, nil
	}
	from := p.from
	if from == "" {
		from = claim.Intent.From
	}
	raw, err := json.Marshal(postmarkMessage{
		From: from, To: claim.Intent.To, Subject: claim.Intent.Subject, TextBody: body, HtmlBody: templates.HTML(body, claim.Intent.Locale),
		MessageStream: p.stream, TrackLinks: "None",
		Headers: []postmarkHeader{{Name: "Message-ID", Value: deliveryMessageID(claim)}},
	})
	if err != nil {
		return outcome{"failed", "postmark_encoding"}, nil
	}
	var connected atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { connected.Store(true) },
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, postmarkEndpoint, bytes.NewReader(raw))
	if err != nil {
		return outcome{"failed", "postmark_request"}, nil
	}
	req.GetBody = nil
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Postmark-Server-Token", p.token)
	// HTTP can submit as soon as a connection is available. Record the
	// durable boundary before the request leaves the worker.
	if err := beforeSubmit(ctx); err != nil {
		return outcome{}, err
	}
	reply, err := p.client.Do(req)
	if err != nil {
		if connected.Load() {
			return outcome{"unknown", "postmark_ack_lost"}, nil
		}
		var certificateError *tls.CertificateVerificationError
		if errors.As(err, &certificateError) {
			return outcome{"failed", "postmark_certificate"}, nil
		}
		return outcome{"transient", "postmark_connect"}, nil
	}
	defer reply.Body.Close()
	return postmarkResult(reply), nil
}

func postmarkResult(response *http.Response) outcome {
	if response.StatusCode == http.StatusTooManyRequests {
		return outcome{"transient", "postmark_429"}
	}
	switch response.StatusCode {
	case http.StatusOK, http.StatusServiceUnavailable, http.StatusUnprocessableEntity:
		var reply struct {
			MessageID string
			ErrorCode *int
		}
		data, err := io.ReadAll(io.LimitReader(response.Body, maxPostmarkReply+1))
		if err == nil && len(data) <= maxPostmarkReply && json.Unmarshal(data, &reply) == nil && reply.ErrorCode != nil {
			switch response.StatusCode {
			case http.StatusOK:
				if id, err := uuid.Parse(reply.MessageID); err == nil && id != uuid.Nil && *reply.ErrorCode == 0 {
					return outcome{"accepted", "postmark_200"}
				}
			case http.StatusServiceUnavailable:
				if *reply.ErrorCode == 100 {
					return outcome{"transient", "postmark_maintenance"}
				}
			case http.StatusUnprocessableEntity:
				if *reply.ErrorCode > 0 && *reply.ErrorCode <= 9999 {
					return outcome{"failed", fmt.Sprintf("postmark_api_%d", *reply.ErrorCode)}
				}
			}
		}
	}
	switch response.StatusCode {
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound,
		http.StatusMethodNotAllowed, http.StatusRequestEntityTooLarge, http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity:
		return outcome{"failed", fmt.Sprintf("postmark_%d", response.StatusCode)}
	default:
		// An unrecognized response may come from an intermediary after
		// Postmark accepted the message. Leave it for reconciliation.
		return outcome{"unknown", "postmark_unconfirmed"}
	}
}
