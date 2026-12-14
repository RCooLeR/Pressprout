// Package recaptcha verifies Google reCAPTCHA v2 checkbox tokens for public forms.
//
// Pressprout uses the v2 checkbox rather than v3 scores: a visitor whose check is
// doubtful gets a challenge instead of a silent refusal, the widget loads only
// when the visitor asks for it (so it can wait for consent), and the server needs
// no per-site score threshold. Verification fails closed: a missing secret, a
// network error or an unexpected answer refuses the submission.
package recaptcha

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/RCooLeR/Pressprout/internal/outboundhttp"
)

const (
	// VerifyURL is Google's siteverify endpoint.
	VerifyURL = "https://www.google.com/recaptcha/api/siteverify"
	// TestSiteKey and testSecret are Google's published test pair: every check passes and the
	// widget shows a warning. They are for local development only.
	TestSiteKey = "6LeIxAcTAAAAAJcZVRqyHh71UMIEGNQ_MXjiZKhI"
	testSecret  = "6LeIxAcTAAAAAGG-vFI1TnRWxMZNFuojJ4WifJWe"

	// MaxTokenBytes bounds a token before any network call. Google's tokens are a few
	// hundred to about two thousand characters.
	MaxTokenBytes = 4096
	// Timeout bounds one verification, connection included.
	Timeout          = 5 * time.Second
	maxResponseBytes = 16 << 10
	maxSecretBytes   = 256
)

var (
	// ErrRejected means Google did not confirm this token: the visitor must complete the
	// check again. A token is valid for two minutes and can be verified only once.
	ErrRejected = errors.New("recaptcha token rejected")
	// ErrUnavailable means the token could not be checked: no secret is configured, Google
	// could not be reached in time, or its answer was unusable. The submission is refused.
	ErrUnavailable = errors.New("recaptcha verification unavailable")

	tokenPattern  = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	secretPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{20,256}$`)
)

// ValidToken reports whether a submitted value has the shape of a widget token. It keeps
// empty and malformed values away from the network.
func ValidToken(token string) bool {
	return len(token) <= MaxTokenBytes && tokenPattern.MatchString(token)
}

// ReadSecretFile reads a secret key file. Surrounding whitespace, such as a trailing
// newline, is ignored. The error never contains the file's content.
func ReadSecretFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", errors.New("cannot open the reCAPTCHA secret file")
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxSecretBytes+64))
	if err != nil {
		return "", errors.New("cannot read the reCAPTCHA secret file")
	}
	secret := strings.TrimSpace(string(raw))
	if !secretPattern.MatchString(secret) {
		return "", errors.New("the reCAPTCHA secret file must hold one secret key of letters, digits, hyphens or underscores")
	}
	return secret, nil
}

// Verifier checks tokens with Google's siteverify API. The zero value and a nil
// *Verifier have no secret and report every token as unavailable.
type Verifier struct {
	secret   string
	endpoint string
	client   *http.Client
}

// New returns a verifier for a secret key. The HTTP client connects only to public
// addresses and follows no redirects.
func New(secret string) *Verifier {
	return &Verifier{secret: secret, endpoint: VerifyURL, client: outboundhttp.NewPublicClient(Timeout)}
}

// NewWithClient returns a verifier that sends requests to endpoint with client. Tests use
// it with a local server.
func NewWithClient(secret, endpoint string, client *http.Client) *Verifier {
	return &Verifier{secret: secret, endpoint: endpoint, client: client}
}

// Configured reports whether a secret key is available.
func (v *Verifier) Configured() bool { return v != nil && v.secret != "" }

type answer struct {
	Success    bool     `json:"success"`
	Hostname   string   `json:"hostname"`
	ErrorCodes []string `json:"error-codes"`
}

// Verify checks a token once. hosts lists the hostnames a token may have been solved on,
// compared without case and port. The visitor's IP address is not sent to Google. Tokens
// never appear in errors or logs.
func (v *Verifier) Verify(ctx context.Context, token string, hosts []string) error {
	if !ValidToken(token) {
		return ErrRejected
	}
	if !v.Configured() {
		return ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	form := url.Values{"secret": {v.secret}, "response": {token}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, v.endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return ErrUnavailable
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	res, err := v.client.Do(req)
	if err != nil {
		return ErrUnavailable
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return ErrUnavailable
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if err != nil || len(raw) > maxResponseBytes {
		return ErrUnavailable
	}
	var got answer
	if err := json.Unmarshal(raw, &got); err != nil {
		return ErrUnavailable
	}
	if !got.Success {
		for _, code := range got.ErrorCodes {
			switch code {
			case "missing-input-secret", "invalid-input-secret", "bad-request":
				// The site's own configuration or request is wrong: no visitor can pass.
				return ErrUnavailable
			}
		}
		return ErrRejected
	}
	// Google's test secret passes every token on any host by design.
	if v.secret == testSecret {
		return nil
	}
	hostname := strings.ToLower(strings.TrimSuffix(got.Hostname, "."))
	if hostname == "" || !slices.ContainsFunc(hosts, func(host string) bool { return strings.EqualFold(host, hostname) }) {
		return ErrRejected
	}
	return nil
}

// Hosts returns the hostnames of origins, such as the public origin and the allowed
// public form origins, for Verify.
func Hosts(origins ...string) []string {
	hosts := make([]string, 0, len(origins))
	for _, origin := range origins {
		parsed, err := url.Parse(origin)
		if err != nil || parsed.Hostname() == "" {
			continue
		}
		host := strings.ToLower(parsed.Hostname())
		if !slices.Contains(hosts, host) {
			hosts = append(hosts, host)
		}
	}
	return hosts
}
