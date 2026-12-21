// Package mail validates mail intents and delivers them through configured transports.
package mail

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/netip"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/mail/templates"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func oneLine(value string, limit int) bool {
	return len(value) > 0 && len(value) <= limit && utf8.ValidString(value) && strings.IndexFunc(value, unicode.IsControl) == -1
}

// SMTPConfig selects one configured transport. Plaintext is only allowed for
// a literal local test sink, without authentication.
type SMTPConfig struct {
	Address, Mode, Username, Password string
	AllowLocalPlaintext               bool
	FromAddress                       string
	MatchReturnPath                   bool
	RecoveryKey                       *RecoveryKey
}

// SMTP sends one message per bounded connection.
type SMTP struct {
	config SMTPConfig
	host   string
}

// NewSMTP validates the transport without dialing or exposing its credentials.
func NewSMTP(config SMTPConfig) (*SMTP, error) {
	host, port, err := net.SplitHostPort(config.Address)
	number, intErr := strconv.ParseUint(port, 10, 16)
	if err != nil || intErr != nil || number == 0 || !oneLine(host, 253) {
		return nil, errors.New("configure an SMTP host and port")
	}
	if (config.FromAddress != "" && !storage.ValidMailAddress(config.FromAddress)) || (config.MatchReturnPath && config.FromAddress == "") {
		return nil, errors.New("configure a valid SMTP sender override for the connection")
	}
	if (config.Username == "") != (config.Password == "") ||
		(config.Username != "" && !oneLine(config.Username, 254)) ||
		(config.Password != "" && !oneLine(config.Password, 1024)) {
		return nil, errors.New("SMTP authentication requires a username and password file")
	}
	switch config.Mode {
	case "starttls", "implicit":
	case "plain":
		addr, err := netip.ParseAddr(host)
		if err != nil || !addr.Unmap().IsLoopback() || !config.AllowLocalPlaintext || config.Username != "" {
			return nil, errors.New("plaintext SMTP requires an opted-in loopback sink without authentication")
		}
	default:
		return nil, errors.New("SMTP mode must be starttls, implicit or plain")
	}
	return &SMTP{config: config, host: host}, nil
}

type outcome struct {
	state, code string
	receipt     storage.MailReceipt
}

// Delivery runs one durable delivery attempt.
type Delivery interface {
	RunNext(context.Context, *storage.Store, uuid.UUID, uuid.UUID) (storage.MailStatus, error)
}

// RunNext delivers a leased intent or records the state of an expired lease.
// With a nonzero mailID it only attempts that intent.
func RunNext(ctx context.Context, store *storage.Store, transport *SMTP, siteID, mailID uuid.UUID) (storage.MailStatus, error) {
	return transport.RunNext(ctx, store, siteID, mailID)
}

// RunNext delivers an intent through the configured SMTP connection.
func (s *SMTP) RunNext(ctx context.Context, store *storage.Store, siteID, mailID uuid.UUID) (storage.MailStatus, error) {
	claim, err := store.ClaimMail(ctx, siteID, mailID)
	if err != nil || claim.State != "leased" {
		return claim.MailStatus, err
	}
	return s.deliverClaim(ctx, store, claim)
}

func (s *SMTP) deliverClaim(ctx context.Context, store *storage.Store, claim storage.MailClaim) (storage.MailStatus, error) {
	return deliverMail(ctx, store, claim, s.send, s)
}

func deliverMail(ctx context.Context, store *storage.Store, claim storage.MailClaim,
	send func(context.Context, storage.MailClaim, func(context.Context) error) (outcome, error),
	transport claimTransport,
) (storage.MailStatus, error) {
	// A sealed link is delivered only while it can still be used: a newer
	// request, a credential change or expiry makes the queued message obsolete.
	var mailCurrent func(context.Context, uuid.UUID, uuid.UUID) (bool, error)
	switch claim.Intent.Action {
	case RecoveryAction:
		mailCurrent = store.PasswordResetMailCurrent
	case RecoveryEmailAction:
		mailCurrent = store.RecoveryEmailMailCurrent
	}
	isRecovery := mailCurrent != nil
	if isRecovery {
		current, err := mailCurrent(ctx, claim.Intent.SiteID, claim.ID)
		if err != nil {
			return storage.MailStatus{}, err
		}
		if !current {
			return store.FinishMail(ctx, claim, "failed", "recovery_inactive")
		}
	}
	result, err := send(ctx, claim, func(ctx context.Context) error {
		if isRecovery {
			current, err := mailCurrent(ctx, claim.Intent.SiteID, claim.ID)
			if err != nil {
				return err
			}
			if !current {
				return errRecoveryInactive
			}
		}
		if postmark, ok := transport.(*postmarkTransport); ok {
			return store.BeginPostmarkSubmission(ctx, claim, postmark.eventServerID, postmark.stream)
		}
		return store.BeginMailSubmission(ctx, claim)
	})
	if errors.Is(err, errRecoveryInactive) {
		return store.FinishMail(ctx, claim, "failed", "recovery_inactive")
	}
	if err != nil {
		return storage.MailStatus{}, err
	}
	return store.FinishMailWithReceipt(ctx, claim, result.state, result.code, result.receipt)
}

var errRecoveryInactive = errors.New("password recovery mail is no longer active")

func (s *SMTP) send(ctx context.Context, claim storage.MailClaim, beforeSubmit func(context.Context) error) (outcome, error) {
	body, result := deliveryParts(claim.Intent, s.config.RecoveryKey)
	if result.state != "" {
		return result, nil
	}
	const smtpTimeout = 20 * time.Second
	ctx, cancel := context.WithTimeout(ctx, smtpTimeout)
	defer cancel()
	tlsConfig := &tls.Config{ServerName: s.host, MinVersion: tls.VersionTLS12}
	dialer := &net.Dialer{}
	var conn net.Conn
	var err error
	if s.config.Mode == "implicit" {
		conn, err = (&tls.Dialer{NetDialer: dialer, Config: tlsConfig}).DialContext(ctx, "tcp", s.config.Address)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", s.config.Address)
	}
	if err != nil {
		return smtpFailure(err, "smtp_connect", false), nil
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if deadline, ok := ctx.Deadline(); ok {
		if err = conn.SetDeadline(deadline); err != nil {
			return outcome{state: "transient", code: "smtp_connect"}, nil
		}
	}
	client, err := smtp.NewClient(conn, s.host)
	if err != nil {
		return smtpFailure(err, "smtp_greeting", false), nil
	}
	if s.config.Mode == "starttls" {
		if supported, _ := client.Extension("STARTTLS"); !supported {
			return outcome{state: "failed", code: "smtp_tls_required"}, nil
		}
		if err = client.StartTLS(tlsConfig); err != nil {
			return smtpFailure(err, "smtp_tls", false), nil
		}
	}
	if s.config.Username != "" {
		if _, tlsActive := client.TLSConnectionState(); !tlsActive {
			return outcome{state: "failed", code: "smtp_tls_required"}, nil
		}
		if err = client.Auth(smtp.PlainAuth("", s.config.Username, s.config.Password, s.host)); err != nil {
			return smtpFailure(err, "smtp_auth", false), nil
		}
	}
	// The header is visible to readers. The envelope determines the bounce
	// destination. Only align them when requested for this relay.
	headerFrom, envelopeFrom := claim.Intent.From, claim.Intent.From
	if s.config.FromAddress != "" {
		headerFrom = s.config.FromAddress
		if s.config.MatchReturnPath {
			envelopeFrom = headerFrom
		}
	}
	if err = client.Mail(envelopeFrom); err != nil {
		return smtpFailure(err, "smtp_sender", false), nil
	}
	if err = client.Rcpt(claim.Intent.To); err != nil {
		return smtpFailure(err, "smtp_recipient", false), nil
	}
	data, err := client.Data()
	if err != nil {
		return smtpFailure(err, "smtp_data", false), nil
	}
	if err = writeMessage(data, claim, headerFrom, body); err != nil {
		return outcome{state: "transient", code: "smtp_write"}, nil
	}
	// Closing DATA emits the terminating dot. Persist the boundary first so a
	// timeout, database disconnect or crash can never trigger an unsafe retry.
	if err = beforeSubmit(ctx); err != nil {
		return outcome{}, err
	}
	if err = data.Close(); err != nil {
		return smtpFailure(err, "smtp_ack_lost", true), nil
	}
	return outcome{state: "accepted", code: "smtp_250"}, nil
}

func smtpFailure(err error, fallback string, submitted bool) outcome {
	var certificateError *tls.CertificateVerificationError
	if errors.As(err, &certificateError) {
		return outcome{state: "failed", code: "smtp_certificate"}
	}
	var response *textproto.Error
	if errors.As(err, &response) {
		switch response.Code / 100 {
		case 4:
			return outcome{state: "transient", code: fmt.Sprintf("smtp_%d", response.Code)}
		case 5:
			return outcome{state: "failed", code: fmt.Sprintf("smtp_%d", response.Code)}
		}
	}
	if submitted {
		// A missing or malformed final reply cannot confirm either receipt
		// or rejection, even when the socket reports a write failure.
		return outcome{state: "unknown", code: fallback}
	}
	return outcome{state: "transient", code: fallback}
}

// writeMessage sends both alternatives of the same rendered message.
func writeMessage(w io.Writer, claim storage.MailClaim, headerFrom string, body templates.Parts) error {
	in := claim.Intent
	parts := multipart.NewWriter(w)
	if _, err := fmt.Fprintf(w, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: %s\r\n"+
		"MIME-Version: 1.0\r\nContent-Type: multipart/alternative; boundary=%q\r\n\r\n",
		headerFrom, in.To, mime.QEncoding.Encode("UTF-8", in.Subject), claim.CreatedAt.Format(time.RFC1123Z), deliveryMessageID(claim),
		parts.Boundary()); err != nil {
		return err
	}
	for _, part := range []struct{ kind, content string }{
		{"text/plain", body.Text}, {"text/html", body.HTML},
	} {
		header := textproto.MIMEHeader{}
		header.Set("Content-Type", part.kind+"; charset=utf-8")
		header.Set("Content-Transfer-Encoding", "quoted-printable")
		target, err := parts.CreatePart(header)
		if err != nil {
			return err
		}
		body := quotedprintable.NewWriter(target)
		if _, err = io.WriteString(body, part.content); err != nil {
			return err
		}
		if err = body.Close(); err != nil {
			return err
		}
	}
	return parts.Close()
}

// Keep the original Message-ID across transport changes and operator resends.
func deliveryMessageID(claim storage.MailClaim) string {
	domain := claim.Intent.From[strings.LastIndexByte(claim.Intent.From, '@')+1:]
	return fmt.Sprintf("<%s@%s>", claim.ID, domain)
}

func deliveryParts(intent storage.MailIntent, key *RecoveryKey) (templates.Parts, outcome) {
	body, result := deliveryBody(intent, key)
	if result.state != "" {
		return templates.Parts{}, result
	}
	parts, err := templates.MessageParts(body, intent.Locale)
	if err != nil {
		return templates.Parts{}, outcome{state: "failed", code: "mail_template_invalid"}
	}
	return parts, outcome{}
}

func deliveryBody(intent storage.MailIntent, key *RecoveryKey) (string, outcome) {
	if sealedAction(intent.Action) {
		body, err := key.open(intent)
		if err != nil {
			return "", outcome{state: "transient", code: "recovery_key_unavailable"}
		}
		return body, outcome{}
	}
	if strings.HasPrefix(intent.Body, recoveryEnvelope) {
		return "", outcome{state: "failed", code: "recovery_envelope_mismatch"}
	}
	return intent.Body, outcome{}
}
