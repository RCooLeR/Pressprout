package mail

import (
	"context"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"net/http/httptrace"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type postmarkRoundTrip func(*http.Request) (*http.Response, error)

func (f postmarkRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPostmarkSharedClientPreservesOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name         string
		status       int
		connected    bool
		transportErr error
		body         string
		want         outcome
	}{
		{name: "oversized success", status: 200, body: strings.Repeat("x", maxPostmarkReply+1), want: outcome{state: "unknown", code: "postmark_unconfirmed"}},
		{name: "oversized refusal", status: 422, body: strings.Repeat("x", maxPostmarkReply+1), want: outcome{state: "failed", code: "postmark_422"}},
		{name: "oversized rate limit", status: 429, body: strings.Repeat("x", maxPostmarkReply+1), want: outcome{state: "transient", code: "postmark_429"}},
		{name: "lost acknowledgement", connected: true, transportErr: errors.New("private transport detail"), want: outcome{state: "unknown", code: "postmark_ack_lost"}},
		{name: "certificate", transportErr: x509.UnknownAuthorityError{}, want: outcome{state: "failed", code: "postmark_certificate"}},
		{name: "connect", transportErr: errors.New("private transport detail"), want: outcome{state: "transient", code: "postmark_connect"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider, err := newPostmarkTransport("token", "outbound", "", nil)
			if err != nil {
				t.Fatal(err)
			}
			submitted := false
			calls := 0
			provider.transport = postmarkRoundTrip(func(r *http.Request) (*http.Response, error) {
				calls++
				if !submitted {
					t.Error("request before durable submission boundary")
				}
				if r.GetBody != nil {
					t.Error("request body permits replay")
				}
				if tc.connected {
					httptrace.ContextClientTrace(r.Context()).GotConn(httptrace.GotConnInfo{})
				}
				if tc.transportErr != nil {
					return nil, tc.transportErr
				}
				return &http.Response{StatusCode: tc.status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})
			claim := storage.MailClaim{MailStatus: storage.MailStatus{ID: uuid.New()}, Intent: storage.MailIntent{From: "a@example.test", To: "b@example.test", Subject: "subject", Body: "body", Action: "operator"}}
			got, err := provider.send(t.Context(), claim, func(context.Context) error { submitted = true; return nil })
			if err != nil || got != tc.want || calls != 1 {
				t.Fatalf("got %+v, %v, calls %d; want %+v", got, err, calls, tc.want)
			}
		})
	}
}

func TestPostmarkMaximumBodyFitsRequestLimit(t *testing.T) {
	provider, err := newPostmarkTransport("token", "outbound", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	provider.transport = postmarkRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 429, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	body := strings.Repeat("a\n\n", storage.MaxMailBodyBytes/3)
	claim := storage.MailClaim{MailStatus: storage.MailStatus{ID: uuid.New()}, Intent: storage.MailIntent{From: "a@example.test", To: "b@example.test", Subject: "subject", Body: body, Action: "operator"}}
	got, err := provider.send(t.Context(), claim, func(context.Context) error { return nil })
	if err != nil || got != (outcome{state: "transient", code: "postmark_429"}) || calls != 1 {
		t.Fatalf("got %+v, %v, calls %d", got, err, calls)
	}
}
