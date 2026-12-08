package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func prepareUserFieldsBackup(t *testing.T, ctx context.Context, source *storage.Store, site, operator uuid.UUID) func(*storage.Store) {
	t.Helper()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const key = "account-reference"
	const liveName = "restored-profile-member"
	preserved, err := source.CreateSiteUser(ctx, site, liveName, "fixture-verifier", storage.UserGrant{Role: "editor"}, false)
	check(err)
	erased, err := source.CreateSiteUser(ctx, site, "erased-profile-member", "fixture-verifier", storage.UserGrant{Role: "editor"}, false)
	check(err)
	createSession := func(database *storage.Store, user uuid.UUID, version int64) [32]byte {
		t.Helper()
		digest := sha256.Sum256([]byte(uuid.NewString()))
		check(database.CreateUserSession(ctx, site, user, version, digest, time.Now().Add(time.Hour)))
		return digest
	}
	operatorSession := createSession(source, operator, 1)
	memberSession := createSession(source, preserved, 1)
	field := uuid.New()
	group, err := source.DefineUserFieldGroup(ctx, site, 0, storage.UserFieldGroupDefinition{
		UserFieldGroupSummary: storage.UserFieldGroupSummary{Key: key, Title: "Administrative reference"},
		Fields:                []storage.FieldDefinition{{ID: field, Key: "number", Kind: "integer"}},
	})
	check(err)
	save := func(user uuid.UUID, number int64) storage.UserFieldEdition {
		t.Helper()
		edition, err := source.SaveUserFieldEdition(ctx, site, operator, operatorSession, user, key, 0, group.Version,
			[]storage.FieldValue{{ID: uuid.New(), FieldID: field, State: "scalar", Kind: "integer", Integer: &number}})
		check(err)
		return edition
	}
	edition := save(preserved, 9007199254740997)
	save(erased, 9007199254740998)
	_, err = source.EraseSiteAccount(ctx, site, erased)
	check(err)
	return func(restored *storage.Store) {
		t.Helper()
		check(restored.VerifyUserFields(ctx))
		if _, err := restored.UserFieldEdition(ctx, site, erased, key); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("restored erased account has a readable field edition: %v", err)
		}
		if _, err := restored.AccountFieldEdition(ctx, site, memberSession, key); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("snapshot session could export restored personal data: %v", err)
		}
		actual, err := restored.UserFieldEdition(ctx, site, preserved, key)
		check(err)
		if !reflect.DeepEqual(actual, edition) {
			t.Fatal("restored operator edition differs from the retained personal record")
		}
		credential, err := restored.SiteUserCredential(ctx, site, liveName)
		check(err)
		freshSession := createSession(restored, preserved, credential.Version)
		export, err := restored.AccountFieldEdition(ctx, site, freshSession, key)
		check(err)
		if !reflect.DeepEqual(export, edition) {
			t.Fatal("restored self export changed a field identity or exact integer")
		}
	}
}
