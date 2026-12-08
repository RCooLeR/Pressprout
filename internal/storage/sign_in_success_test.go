package storage_test

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/password"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Successful desk sign-ins do not use up the attempt limit; failed ones still
// lock the account name after the configured number.
func TestSignInCountsOnlyFailuresContract(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || engine == "" || dsn == "" {
		t.Skip("sign-in limit contract requires a disposable SQL database")
	}
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer store.Close()
	site := uuid.New()
	const secret = "correct horse battery staple"
	verifier, err := password.NewVerifier(secret)
	must(err)
	_, err = store.CreateSiteUser(ctx, site, "frequent", verifier, storage.UserGrant{Role: "admin"}, true)
	must(err)
	service := access.New(store)
	const client = "203.0.113.7:51000"
	limit := storage.SignInLimits.AccountAttempts
	for i := range limit + 5 {
		if _, err := service.SignIn(ctx, site, "frequent", secret, client); err != nil {
			t.Fatalf("successful sign-in %d refused: %v", i+1, err)
		}
	}
	for i := range limit {
		if _, err := service.SignIn(ctx, site, "Frequent", "wrong password", client); !errors.Is(err, access.ErrCredentials) {
			t.Fatalf("failed sign-in %d: %v", i+1, err)
		}
	}
	var limited *access.RateLimitError
	if _, err := service.SignIn(ctx, site, "frequent", secret, client); !errors.As(err, &limited) || limited.RetryAfter <= 0 {
		t.Fatalf("the account name was not locked after %d failures: %v", limit, err)
	}
	// A refund never goes below zero or outlives the window.
	bucket := storage.NewSignInBucket(site, "account", "nobody", limit)
	must(store.RefundSignIn(ctx, site, time.Now(), bucket))
}
