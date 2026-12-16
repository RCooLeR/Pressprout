package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/mail"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func smtpFlags() []cli.Flag {
	return []cli.Flag{
		&cli.StringFlag{Name: "smtp-routes-file", Usage: "JSON file defining SMTP and Postmark connections, sender routes and fallback",
			Sources: cli.EnvVars("PRESSPROUT_SMTP_ROUTES_FILE")},
		&cli.StringFlag{Name: "smtp-addr", Usage: "SMTP host and port", Sources: cli.EnvVars("PRESSPROUT_SMTP_ADDR")},
		&cli.StringFlag{Name: "smtp-mode", Usage: "starttls, implicit or plain", Value: "starttls", Sources: cli.EnvVars("PRESSPROUT_SMTP_MODE")},
		&cli.StringFlag{Name: "smtp-username", Usage: "Optional SMTP account name", Sources: cli.EnvVars("PRESSPROUT_SMTP_USERNAME")},
		&cli.StringFlag{Name: "smtp-password-file", Usage: "Optional SMTP password file", Sources: cli.EnvVars("PRESSPROUT_SMTP_PASSWORD_FILE")},
		&cli.BoolFlag{Name: "smtp-allow-local-plaintext", Usage: "Allow unauthenticated plaintext SMTP to a literal loopback sink",
			Sources: cli.EnvVars("PRESSPROUT_SMTP_ALLOW_LOCAL_PLAINTEXT")},
		accountRecoveryKeyFlag(),
	}
}

func mailSecretsDirFlag() cli.Flag {
	return &cli.StringFlag{Name: "mail-secrets-dir", Usage: "Absolute private directory for site-managed mail credentials on the server and worker",
		Sources: cli.EnvVars("PRESSPROUT_MAIL_SECRETS_DIR")}
}

func accountRecoveryKeyFlag() cli.Flag {
	return &cli.StringFlag{Name: "account-recovery-key-file", Usage: "File containing the account recovery mail encryption key",
		Sources: cli.EnvVars("PRESSPROUT_ACCOUNT_RECOVERY_KEY_FILE")}
}

// mailSearchKeyFlag names the key of recipient digests. Every process that
// queues mail (serve, worker, the mail and account commands) should use the
// same key so the desk can find any message by address.
func mailSearchKeyFlag() cli.Flag {
	return &cli.StringFlag{Name: "mail-search-key-file", Usage: "File with the key (64 hexadecimal characters) that makes mail searchable by recipient address",
		Sources: cli.EnvVars("PRESSPROUT_MAIL_SEARCH_KEY_FILE")}
}

func useMailSearchKey(c *cli.Command, store *storage.Store) error {
	path := c.String("mail-search-key-file")
	if path == "" {
		return nil
	}
	key, err := mail.LoadMailSearchKey(path)
	if err != nil {
		return err
	}
	store.UseMailSearchKey(key)
	return nil
}

func accountRecoveryKey(c *cli.Command) (*mail.RecoveryKey, error) {
	if !c.IsSet("account-recovery-key-file") {
		return nil, nil
	}
	return mail.LoadRecoveryKey(c.String("account-recovery-key-file"))
}

// Reject mixed configuration before claiming a message. A worker should not
// silently send through a different relay because an old environment variable remains.
func smtpRoutes(c *cli.Command, recoveryKey *mail.RecoveryKey) (*mail.Routes, error) {
	for _, name := range []string{"smtp-addr", "smtp-mode", "smtp-username", "smtp-password-file", "smtp-allow-local-plaintext"} {
		if c.IsSet(name) {
			return nil, errors.New("configure either a mail routes file or individual SMTP settings")
		}
	}
	return mail.LoadRoutesWithRecoveryKey(c.String("smtp-routes-file"), recoveryKey)
}

func smtpTransport(c *cli.Command) (mail.Delivery, error) {
	recoveryKey, err := accountRecoveryKey(c)
	if err != nil {
		return nil, err
	}
	if c.IsSet("smtp-routes-file") {
		return smtpRoutes(c, recoveryKey)
	}
	var password string
	if file := c.String("smtp-password-file"); file != "" {
		contents, err := readBoundedTextFile(file, 1026)
		if err != nil {
			return nil, errors.New("read SMTP password file")
		}
		password = strings.TrimSuffix(strings.TrimSuffix(contents, "\n"), "\r")
		if password == "" {
			return nil, errors.New("SMTP password file is empty")
		}
	}
	return mail.NewSMTP(mail.SMTPConfig{Address: c.String("smtp-addr"), Mode: c.String("smtp-mode"),
		Username: c.String("smtp-username"), Password: password, AllowLocalPlaintext: c.Bool("smtp-allow-local-plaintext"),
		RecoveryKey: recoveryKey})
}

func mailCommand(output io.Writer) *cli.Command {
	command := &cli.Command{Name: "mail", Usage: "Queue and inspect transactional messages"}
	for _, sub := range []struct {
		name, usage string
	}{
		{"enqueue", "Queue an idempotent mail intent"},
		{"list", "List redacted mail outcomes for a site"},
		{"status", "Show a message's redacted outcome and attempt history"},
		{"test", "Simulate or deliver a synthetic message to an explicit recipient"},
		{"drain", "Attempt a bounded batch of due messages"},
		{"notify", "Send a bounded batch of terminal failure alerts to the site's webhook"},
		{"reconcile", "Resolve a message with unknown transport acceptance"},
	} {
		flags := []cli.Flag{&cli.StringFlag{Name: "site-id", Usage: "Site UUID", Required: true, Sources: cli.EnvVars("PRESSPROUT_SITE_ID")}}
		switch sub.name {
		case "list":
			flags = append(flags,
				&cli.StringFlag{Name: "state", Usage: "Filter by queued, leased, accepted, failed or unknown"},
				&cli.StringFlag{Name: "after", Usage: "Cursor from the previous page"},
				&cli.IntFlag{Name: "limit", Value: 50, Usage: "Page size from 1 to 100"})
		case "enqueue", "test":
			flags = append(flags,
				&cli.StringFlag{Name: "idempotency-key", Usage: "Unique key for this intent", Required: true},
				&cli.StringFlag{Name: "from", Usage: "Explicit sender mailbox", Required: true},
				&cli.StringFlag{Name: "to", Usage: "Explicit recipient mailbox", Required: true},
				&cli.StringFlag{Name: "locale", Usage: "Message locale", Value: "en"})
		case "status", "reconcile":
			flags = append(flags, &cli.StringFlag{Name: "mail-id", Usage: "Mail intent UUID", Required: true})
		}
		switch sub.name {
		case "enqueue":
			flags = append(flags,
				&cli.StringFlag{Name: "subject", Usage: "Message subject", Required: true},
				&cli.StringFlag{Name: "body-file", Usage: "File containing the UTF-8 plain-text message", Required: true},
				&cli.StringFlag{Name: "template-version", Usage: "Template or composition version", Required: true},
				&cli.StringFlag{Name: "action", Usage: "Initiating action name", Value: "operator"})
		case "test":
			flags = append(flags,
				&cli.BoolFlag{Name: "simulate", Usage: "Validate intent without persistence or delivery"},
				&cli.BoolFlag{Name: "require-accepted", Usage: "Exit nonzero after printing the result unless the transport accepted the message"})
			flags = append(flags, smtpFlags()...)
		case "drain":
			flags = append(flags, &cli.IntFlag{Name: "limit", Value: 20, Usage: "Maximum claim count, from 1 to 100"})
			flags = append(flags, smtpFlags()...)
		case "notify":
			flags = append(flags, mailAlertsConfigFlag(), &cli.IntFlag{Name: "limit", Value: 20, Usage: "Maximum due notices, from 1 to 100"})
		case "reconcile":
			flags = append(flags, &cli.StringFlag{Name: "outcome", Usage: "accepted, failed or resend", Required: true},
				&cli.IntFlag{Name: "expected-attempt", Usage: "Apply only to the reviewed attempt count"},
				&cli.BoolFlag{Name: "accept-duplicate", Usage: "Acknowledge that resending can send a duplicate"})
		}
		command.Commands = append(command.Commands, &cli.Command{Name: sub.name, Usage: sub.usage, Flags: flags,
			Action: func(ctx context.Context, c *cli.Command) error { return runMailCommand(ctx, c, output) }})
	}
	return command
}

func runMailCommand(ctx context.Context, c *cli.Command, output io.Writer) error {
	siteID, err := scheduleUUID(c, "site-id")
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(output)
	var intent storage.MailIntent
	if c.Name == "enqueue" || c.Name == "test" {
		intent, err = cliMailIntent(c, siteID)
		if err != nil {
			return err
		}
		if c.Name == "test" && c.Bool("simulate") {
			if c.Bool("require-accepted") {
				return errors.New("--require-accepted cannot be used with --simulate")
			}
			result := map[string]string{"state": "simulated"}
			if c.IsSet("smtp-routes-file") {
				routes, err := smtpRoutes(c, nil)
				if err != nil {
					return err
				}
				primary, fallback := routes.Route(intent.From)
				result["connection_key"] = primary
				if fallback != "" {
					result["fallback_connection_key"] = fallback
				}
			}
			return encoder.Encode(result)
		}
	}
	var transport mail.Delivery
	if c.Name == "test" || c.Name == "drain" {
		transport, err = smtpTransport(c)
		if err != nil {
			return err
		}
	}
	alerts, err := configuredMailAlerts(c, siteID)
	if err != nil {
		return err
	}
	store, err := scheduleStore(ctx, c)
	if err != nil {
		return err
	}
	defer store.Close()
	// During recovery the operator can inspect and reconcile deliveries while
	// the worker and direct SMTP commands remain offline.
	if transport != nil || alerts != nil {
		if _, err = store.RuntimeEpoch(ctx); err != nil {
			return err
		}
	}
	switch c.Name {
	case "notify":
		return deliverMailAlerts(ctx, store, alerts, c.Int("limit"), encoder)
	case "list":
		var after uuid.UUID
		if c.IsSet("after") {
			after, err = scheduleUUID(c, "after")
			if err != nil {
				return err
			}
		}
		page, err := store.ListMail(ctx, siteID, c.String("state"), after, c.Int("limit"))
		if err != nil {
			return err
		}
		return encoder.Encode(page)
	case "enqueue", "test":
		status, err := store.EnqueueMail(ctx, intent)
		if err == nil && c.Name == "test" && status.State == "queued" {
			status, err = runMailAttempt(ctx, store, transport, siteID, status.ID)
		}
		if err != nil {
			return err
		}
		if err := encoder.Encode(status); err != nil {
			return err
		}
		if c.Name == "test" && c.Bool("require-accepted") && status.State != "accepted" {
			return fmt.Errorf("mail test requires acceptance, got state %s", status.State)
		}
		return nil
	case "drain":
		limit := c.Int("limit")
		if limit < 1 || limit > 100 {
			return storage.ErrInvalid
		}
		for range limit {
			status, err := runMailAttempt(ctx, store, transport, siteID, uuid.Nil)
			if errors.Is(err, storage.ErrNotFound) {
				return nil
			}
			if err != nil {
				return err
			}
			if err = encoder.Encode(status); err != nil {
				return err
			}
		}
		return nil
	default:
		id, err := scheduleUUID(c, "mail-id")
		if err != nil {
			return err
		}
		if c.Name == "reconcile" {
			var status storage.MailStatus
			if c.IsSet("expected-attempt") {
				status, err = store.ReconcileMailAttempt(ctx, siteID, id, c.Int("expected-attempt"), c.String("outcome"), c.Bool("accept-duplicate"))
			} else {
				status, err = store.ReconcileMail(ctx, siteID, id, c.String("outcome"), c.Bool("accept-duplicate"))
			}
			if err != nil {
				return err
			}
			return encoder.Encode(status)
		}
		detail, err := store.MailDetail(ctx, siteID, id)
		if err != nil {
			return err
		}
		return encoder.Encode(detail)
	}
}

func cliMailIntent(c *cli.Command, siteID uuid.UUID) (storage.MailIntent, error) {
	intent := storage.MailIntent{SiteID: siteID, Key: c.String("idempotency-key"),
		From: c.String("from"), To: c.String("to"), Locale: c.String("locale")}
	if c.Name == "test" {
		intent.Subject, intent.Body = "Pressprout SMTP test", "This is a synthetic Pressprout SMTP test."
		intent.Template, intent.Action = "1", "mail.test"
	} else {
		var err error
		intent.Subject, intent.Template, intent.Action = c.String("subject"), c.String("template-version"), c.String("action")
		if intent.Action == mail.RecoveryAction {
			return storage.MailIntent{}, errors.New("password recovery mail requires an account recovery request")
		}
		if intent.Action == mail.RecoveryEmailAction {
			return storage.MailIntent{}, errors.New("recovery address confirmation mail requires a request from the account holder")
		}
		intent.Body, err = readBoundedTextFile(c.String("body-file"), storage.MaxMailBodyBytes)
		if err != nil {
			return storage.MailIntent{}, fmt.Errorf("read message body file: %w", err)
		}
	}
	return intent, storage.ValidateMailIntent(intent)
}

func readBoundedTextFile(path string, limit int) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", errors.New("open file")
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, int64(limit+1)))
	if err != nil {
		return "", errors.New("read file")
	}
	if len(data) > limit {
		return "", errors.New("file exceeds the size limit")
	}
	return string(data), nil
}

func runMailAttempt(ctx context.Context, store *storage.Store, transport mail.Delivery, siteID, mailID uuid.UUID) (storage.MailStatus, error) {
	work, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	status, err := transport.RunNext(work, store, siteID, mailID)
	if mailID != uuid.Nil && errors.Is(err, storage.ErrNotFound) {
		// A worker may have claimed or completed this test since enqueue.
		status, _, err = store.MailStatus(ctx, siteID, mailID)
	}
	return status, err
}
