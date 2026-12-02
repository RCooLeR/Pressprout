package app

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/storage"
)

type personalKeyBackupCheck func(*storage.Store, string)

// Populate real native identities on both the installed and an explicitly
// retained secondary site. Repeat seeding uses the restored source's fresh epoch.
func preparePersonalKeyBackup(t *testing.T, ctx context.Context, source *storage.Store, engine storage.Engine, site, kind, actor, content uuid.UUID) (personalKeyBackupCheck, func(*storage.Store) personalKeyBackupCheck) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	secondarySite, secondaryType := uuid.New(), uuid.New()
	secondaryActor, err := source.CreateSiteUser(ctx, secondarySite, "key-backup-secondary", "fixture-verifier", storage.UserGrant{Role: "admin"}, true)
	must(err)
	must(source.ProvisionType(ctx, storage.TypeDefinition{SiteID: secondarySite, TypeID: secondaryType, Namespace: "keybackup", Key: "article", Label: "Retained secondary"}))
	secondary, err := source.CreateDraft(ctx, storage.CreateDraftInput{SiteID: secondarySite, TypeID: secondaryType, OwnerID: secondaryActor, EditorID: secondaryActor, Locale: "uk", Title: "Secondary key backup", Body: []byte("[]")})
	must(err)
	type identity struct {
		site, actor, typ, content uuid.UUID
		locale, username          string
	}
	identities := []identity{{site, actor, kind, content, "en", "restored-grant-operator"}, {secondarySite, secondaryActor, secondaryType, secondary.ContentID, "uk", "key-backup-secondary"}}
	sequence := 0
	seed := func(current *storage.Store) personalKeyBackupCheck {
		t.Helper()
		sequence++
		epoch, err := current.RuntimeEpoch(ctx)
		must(err)
		type retained struct {
			identity identity
			issued   storage.IssuedPersonalKey
			session  storage.EditorialAuthority
			digest   [32]byte
		}
		held := make([]retained, 0, 4)
		for _, owner := range identities {
			for _, operations := range [][]string{{storage.PersonalKeyArticle}, {storage.PersonalKeyArticle, storage.PersonalKeyHistory}} {
				credential, err := current.SiteUserCredential(ctx, owner.site, owner.username)
				must(err)
				if credential.UserID != owner.actor {
					t.Fatal("backup owner identity changed")
				}
				sessionDigest := sha256.Sum256([]byte(uuid.NewString()))
				must(current.CreateUserSession(ctx, owner.site, owner.actor, credential.Version, sessionDigest, time.Now().Add(time.Hour)))
				authority := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: owner.site, ActorID: owner.actor, SessionDigest: sessionDigest, ExpectedEpoch: epoch}
				policy := storage.PersonalKeyPolicy{Operations: operations, Scope: storage.PersonalKeyScope{Locale: owner.locale, TypeID: &owner.typ, ContentID: &owner.content}, ExpiresAt: time.Now().UTC().Add(time.Hour)}
				name := "source backup key"
				if sequence > 1 {
					name = "restored source backup key"
				}
				issued, err := current.CreatePersonalKey(ctx, authority, name, policy)
				must(err)
				must(current.FencePersonalKeyRelease(ctx, issued.Release))
				_, digest, err := storage.ParsePersonalKeyCredential(issued.Credential)
				must(err)
				key := storage.EditorialAuthority{Kind: storage.EditorialPersonalKey, SiteID: owner.site, ActorID: owner.actor, ExpectedEpoch: epoch, KeyID: issued.Key.ID, KeyDigest: digest, KeyVersion: issued.Key.Version, Operation: storage.PersonalKeyArticle}
				read, err := current.ReadEditorialDraft(ctx, key, owner.content)
				must(err)
				must(current.FenceEditorialDraftRelease(ctx, read.Release))
				key.Operation = storage.PersonalKeyHistory
				history, err := current.ReadEditorialRevision(ctx, key, owner.content, read.Snapshot.Revision)
				if slices.Contains(operations, storage.PersonalKeyHistory) {
					must(err)
					must(current.FenceEditorialDraftRelease(ctx, history.Release))
				} else if !errors.Is(err, storage.ErrEditorialCredentials) {
					t.Fatal("original backup key gained history")
				}
				held = append(held, retained{owner, issued, authority, digest})
			}
		}
		must(current.VerifyPersonalKeys(ctx))
		return func(restored *storage.Store, dsn string) {
			t.Helper()
			must(restored.VerifyPersonalKeys(ctx))
			restoredEpoch, err := restored.RuntimeEpoch(ctx)
			must(err)
			if restoredEpoch == uuid.Nil || restoredEpoch == epoch {
				t.Fatal("key backup restore did not create a fresh epoch")
			}
			driver := "mysql"
			if engine == storage.PostgreSQL {
				driver = "pgx"
			}
			db, err := sql.Open(driver, dsn)
			must(err)
			defer db.Close()
			var verifiers int
			must(db.QueryRowContext(ctx, "SELECT COUNT(*) FROM site_api_keys WHERE secret_digest IS NOT NULL").Scan(&verifiers))
			if verifiers != 0 {
				t.Fatal("backup command restore retained copied key verifiers")
			}
			var historyEvents int
			must(db.QueryRowContext(ctx, "SELECT COUNT(*) FROM site_api_key_events WHERE operation_id='history'").Scan(&historyEvents))
			if historyEvents < len(held) {
				t.Fatal("backup command restore lost history audit rows")
			}
			for _, copy := range held {
				owner := copy.identity
				lookup, err := restored.LookupPersonalKey(ctx, owner.site, copy.issued.Key.ID)
				must(err)
				// Even rebinding a stolen old secret to the newly restored epoch/revision
				// cannot revive the verifier explicitly cleared by the command flow.
				key := storage.EditorialAuthority{Kind: storage.EditorialPersonalKey, SiteID: owner.site, ActorID: owner.actor, ExpectedEpoch: restoredEpoch, KeyID: copy.issued.Key.ID, KeyDigest: copy.digest, KeyVersion: lookup.Version, Operation: storage.PersonalKeyArticle}
				if _, err := restored.ReadEditorialDraft(ctx, key, owner.content); !errors.Is(err, storage.ErrEditorialCredentials) {
					t.Fatal("backup command revived a copied key", err)
				}
				key.Operation = storage.PersonalKeyHistory
				if _, err := restored.ReadEditorialRevision(ctx, key, owner.content, 1); !errors.Is(err, storage.ErrEditorialCredentials) {
					t.Fatal("backup command revived copied history key")
				}
				copiedSession := copy.session
				copiedSession.ExpectedEpoch = restoredEpoch
				if _, err := restored.ReadEditorialDraft(ctx, copiedSession, owner.content); !errors.Is(err, storage.ErrEditorialCredentials) {
					t.Fatal("backup command revived issuing session", err)
				}
				credential, err := restored.SiteUserCredential(ctx, owner.site, owner.username)
				must(err)
				fresh := copy.session
				fresh.ExpectedEpoch = restoredEpoch
				fresh.SessionDigest = sha256.Sum256([]byte(uuid.NewString()))
				must(restored.CreateUserSession(ctx, owner.site, owner.actor, credential.Version, fresh.SessionDigest, time.Now().Add(time.Hour)))
				page, err := restored.ListOwnPersonalKeys(ctx, fresh, uuid.Nil, 25)
				must(err)
				must(restored.FencePersonalKeyRelease(ctx, page.Release))
				found := false
				for _, item := range page.Items {
					if item.ID == copy.issued.Key.ID {
						found = true
						if item.Status != "restore_disarmed" || item.Name != copy.issued.Key.Name || item.Version != copy.issued.Key.Version+1 || item.Policy.Scope.Locale != owner.locale || !slices.Equal(item.Policy.Operations, copy.issued.Key.Policy.Operations) {
							t.Fatal("restored bounded key metadata changed")
						}
					}
				}
				if !found {
					t.Fatal("restore discarded key tombstone identity")
				}
			}
		}
	}
	return seed(source), seed
}
