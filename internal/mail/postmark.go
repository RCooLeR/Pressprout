package mail

import (
	"bytes"
	"context"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/RCooLeR/kit/httpclient"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/mail/templates"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const (
	postmarkEndpoint   = "https://api.postmarkapp.com/email"
	postmarkTimeout    = 20 * time.Second
	maxPostmarkReply   = 16 << 10
	maxPostmarkRequest = 2 << 20
)

var postmarkStream = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,79}$`)

type postmarkTransport struct {
	token, stream, from string
	eventServerID       int64
	recoveryKey         *RecoveryKey
	transport           http.RoundTripper
}

func newPostmarkTransport(token, stream, from string, key *RecoveryKey) (*postmarkTransport, error) {
	if len(token) == 0 || len(token) > 1024 || strings.ContainsFunc(token, func(r rune) bool { return r < 0x21 || r > 0x7e }) {
		return nil, errors.New("Postmark requires a server token file")
	}
	if !postmarkStream.MatchString(stream) {
		return nil, errors.New("configure a valid Postmark message stream ID")
	}
	return &postmarkTransport{token: token, stream: stream, from: from, recoveryKey: key}, nil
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
		return outcome{state: "failed", code: "postmark_encoding"}, nil
	}
	var connected atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { connected.Store(true) },
	})
	client, err := httpclient.New(httpclient.Options{
		Transport: p.transport, Timeout: postmarkTimeout, MaxRequestBytes: maxPostmarkRequest, MaxResponseBytes: maxPostmarkReply,
		Destination: func(target *url.URL) bool { return target.Scheme == "https" && target.Host == "api.postmarkapp.com" },
	})
	if err != nil || len(raw) > maxPostmarkRequest {
		return outcome{state: "failed", code: "postmark_request"}, nil
	}
	header := make(http.Header)
	header.Set("Accept", "application/json")
	header.Set("Content-Type", "application/json")
	header.Set("X-Postmark-Server-Token", p.token)
	// Record the durable boundary before any network submission.
	if err := beforeSubmit(ctx); err != nil {
		return outcome{}, err
	}
	reply, err := client.Do(ctx, httpclient.Request{Method: http.MethodPost, URL: postmarkEndpoint, Header: header, Body: raw})
	if reply.StatusCode != 0 {
		// A response was received. A missing or oversized body must retain the
		// same provider-specific status classification as before.
		response := &http.Response{StatusCode: reply.StatusCode, Body: io.NopCloser(bytes.NewReader(reply.Body))}
		return postmarkResult(response), nil
	}
	if err != nil {
		if connected.Load() {
			return outcome{state: "unknown", code: "postmark_ack_lost"}, nil
		}
		if errors.Is(err, httpclient.ErrCertificate) {
			return outcome{state: "failed", code: "postmark_certificate"}, nil
		}
		return outcome{state: "transient", code: "postmark_connect"}, nil
	}
	return outcome{state: "unknown", code: "postmark_unconfirmed"}, nil
}

func postmarkResult(response *http.Response) outcome {
	if response.StatusCode == http.StatusTooManyRequests {
		return outcome{state: "transient", code: "postmark_429"}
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
					return outcome{state: "accepted", code: "postmark_200", receipt: storage.MailReceipt{Provider: "postmark", ID: id.String()}}
				}
			case http.StatusServiceUnavailable:
				if *reply.ErrorCode == 100 {
					return outcome{state: "transient", code: "postmark_maintenance"}
				}
			case http.StatusUnprocessableEntity:
				if *reply.ErrorCode > 0 && *reply.ErrorCode <= 9999 {
					return outcome{state: "failed", code: fmt.Sprintf("postmark_api_%d", *reply.ErrorCode)}
				}
			}
		}
	}
	switch response.StatusCode {
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound,
		http.StatusMethodNotAllowed, http.StatusRequestEntityTooLarge, http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity:
		return outcome{state: "failed", code: fmt.Sprintf("postmark_%d", response.StatusCode)}
	default:
		// An unrecognized response may come from an intermediary after
		// Postmark accepted the message. Leave it for reconciliation.
		return outcome{state: "unknown", code: "postmark_unconfirmed"}
	}
}
