package mail

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/kit/awsses"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/google/uuid"
)

type sesCredentials struct{}

func (sesCredentials) Retrieve(context.Context) (aws.Credentials, error) {
	return aws.Credentials{AccessKeyID: "fixture", SecretAccessKey: "fixture"}, nil
}

type sesRoundTrip func(*http.Request) (*http.Response, error)

func (f sesRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSESRoutesAndSubmission(t *testing.T) {
	document := []byte(`{"version":1,"default":"ses","connections":{"ses":{"transport":"ses","region":"us-east-1","configuration_set":"mail","from_address":"verified@example.test"}}}`)
	routes, err := LoadSiteRoutes(document, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	transport := routes.connections["ses"].transport.(*sesTransport)
	before := false
	calls := 0
	client, err := awsses.New(awsses.Options{Config: aws.Config{Region: "us-east-1", Credentials: sesCredentials{}}, Timeout: time.Second, Transport: sesRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if !before {
			t.Error("send before durable boundary")
		}
		var message map[string]any
		if err := json.NewDecoder(r.Body).Decode(&message); err != nil {
			t.Fatal(err)
		}
		if message["FromEmailAddress"] != "verified@example.test" || message["ConfigurationSetName"] != "mail" {
			t.Errorf("unexpected provider payload: %v", message)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"MessageId":"ses-receipt"}`)), Request: r}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	transport.client = client
	claim := storage.MailClaim{Intent: storage.MailIntent{SiteID: uuid.New(), From: "original@example.test", To: "recipient@example.test", Subject: "subject", Body: "text"}}
	result, err := transport.send(t.Context(), claim, func(context.Context) error { before = true; return nil })
	if err != nil || result != (outcome{state: "accepted", code: "ses_accepted", receipt: storage.MailReceipt{Provider: "ses", ID: "ses-receipt"}}) || calls != 1 {
		t.Fatalf("result=%+v err=%v calls=%d", result, err, calls)
	}
	report := Describe(routes, false)
	if len(report.Connections) != 1 || report.Connections[0].CredentialSource != "deployment" || report.Connections[0].Authentication {
		t.Fatalf("report=%+v", report)
	}
}

func TestSESInvalidRoutesAndCredentialFailure(t *testing.T) {
	for _, document := range []string{
		`{"version":1,"default":"ses","connections":{"ses":{"transport":"ses"}}}`,
		`{"version":1,"default":"ses","connections":{"ses":{"transport":"ses","region":"bad/path"}}}`,
		`{"version":1,"default":"ses","connections":{"ses":{"transport":"ses","region":"us-east-1","token_file":"/secret"}}}`,
		`{"version":1,"default":"ses","connections":{"ses":{"transport":"ses","region":"us-east-1","configuration_set":"bad space"}}}`,
	} {
		if ValidateRoutesDocument([]byte(document), "") == nil {
			t.Fatalf("accepted invalid SES document: %s", document)
		}
	}
	transport := &sesTransport{region: "us-east-1", load: func(context.Context, string) (aws.Config, error) {
		return aws.Config{}, errors.New("private credential data")
	}}
	result, err := transport.send(t.Context(), storage.MailClaim{Intent: storage.MailIntent{From: "from@example.test", To: "to@example.test", Subject: "subject", Body: "body"}}, func(context.Context) error { t.Fatal("submitted with invalid config"); return nil })
	if err != nil || result != (outcome{state: "transient", code: "ses_configuration"}) {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}
