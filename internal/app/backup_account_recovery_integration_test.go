package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/mail"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func preparePasswordRecoveryBackup(t *testing.T, ctx context.Context, source *storage.Store, key *mail.RecoveryKey,
	site uuid.UUID, username, email string) func(*storage.Store) {
	t.Helper()
	const from = "recovery@example.test"
	var secret [32]byte
	rand.Read(secret[:])
	digest := sha256.Sum256(secret[:])
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	before, err := source.ListMail(ctx, site, "queued", uuid.Nil, 10)
	check(err)
	check(source.SetRecoveryEmail(ctx, site, username, email))
	check(source.RequestPasswordReset(ctx, site, username, digest, func(recipient string) (storage.MailIntent, error) {
		link := "https://desk.example/admin/#reset-password=" + base64.RawURLEncoding.EncodeToString(secret[:])
		body, err := key.Seal(site, from, recipient, link)
		return storage.MailIntent{SiteID: site, Key: uuid.NewString(), From: from, To: recipient, Subject: "Backup recovery fixture",
			Body: body, Locale: "en", Template: "1", Action: mail.RecoveryAction}, err
	}))
	valid, err := source.PasswordResetValid(ctx, site, digest)
	check(err)
	if !valid {
		t.Fatal("source fixture did not retain a usable reset challenge")
	}
	after, err := source.ListMail(ctx, site, "queued", uuid.Nil, 10)
	check(err)
	if len(after.Items) != len(before.Items)+1 {
		t.Fatal("source fixture did not enqueue exactly one recovery message")
	}
	known := make(map[uuid.UUID]bool, len(before.Items))
	for _, item := range before.Items {
		known[item.ID] = true
	}
	var mailID uuid.UUID
	for _, item := range after.Items {
		if !known[item.ID] {
			mailID = item.ID
		}
	}
	if mailID == uuid.Nil {
		t.Fatal("could not identify the queued recovery message")
	}
	return func(restored *storage.Store) {
		t.Helper()
		valid, err := restored.PasswordResetValid(ctx, site, digest)
		check(err)
		if valid {
			t.Fatal("native restore revived a snapshot reset challenge")
		}
		unexpected := errors.New("native restore retained a recovery mailbox")
		check(restored.RequestPasswordReset(ctx, site, username, digest, func(string) (storage.MailIntent, error) {
			return storage.MailIntent{}, unexpected
		}))
		message, err := restored.MailDetail(ctx, site, mailID)
		check(err)
		if message.State != "unknown" || message.Code != "restore_snapshot" || message.Attempts != 0 {
			t.Fatal("native restore did not retain and quarantine the snapshot recovery mail")
		}
		if _, err := restored.ClaimMail(ctx, site, mailID); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("native restore made snapshot recovery mail available for delivery: %v", err)
		}
	}
}
