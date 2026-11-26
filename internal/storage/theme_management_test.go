package storage

import (
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestManagedThemeActivationContract(t *testing.T) {
	ctx, s, engine, _ := contractStore(t, false)
	site := uuid.New()
	now := time.Now().UTC().Truncate(time.Microsecond)
	s.now = func() time.Time { return now }
	const role = "custom:designer"
	bits := []string{"content.read_draft", "site.manage_themes"}
	if _, err := s.SetSiteRole(ctx, site, role, "Designer", bits, 0); err != nil {
		t.Fatal(err)
	}
	admin, err := s.CreateSiteUser(ctx, site, "owner", "fixture-verifier", UserGrant{Role: "admin"}, true)
	if err != nil {
		t.Fatal(err)
	}
	designer, err := s.CreateSiteUser(ctx, site, "designer", "fixture-verifier", UserGrant{Role: role}, false)
	if err != nil {
		t.Fatal(err)
	}
	digest := [32]byte{1}
	if err := s.CreateUserSession(ctx, site, designer, 1, digest, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	parent := &ThemeReference{ID: "demo.parent", Version: "1.0.0", Digest: strings.Repeat("a", 64)}
	child := &ThemeReference{ID: "demo.child", Version: "1.0.0", Digest: strings.Repeat("b", 64)}
	if state, err := s.SetTheme(ctx, site, 0, parent); err != nil || state.ActorID != nil {
		t.Fatalf("CLI selection: %+v, %v", state, err)
	}
	if _, err := s.SetThemeForUser(ctx, site, admin, digest, 1, child); !errors.Is(err, ErrForbidden) {
		t.Fatalf("session belonging to a different actor: %v", err)
	}

	// Both callers have the same displayed generation. Only one may advance it.
	start := make(chan struct{})
	results := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			_, err := s.SetThemeForUser(ctx, site, designer, digest, 1, child)
			results <- err
		}()
	}
	close(start)
	first, second := <-results, <-results
	if !((first == nil && errors.Is(second, ErrConflict)) || (second == nil && errors.Is(first, ErrConflict))) {
		t.Fatalf("competing selections: %v, %v", first, second)
	}
	state, err := s.ThemeStatus(ctx, site)
	if err != nil || state.Generation != 2 || state.Active == nil || *state.Active != *child ||
		state.Previous == nil || *state.Previous != *parent || state.ActorID == nil || *state.ActorID != designer {
		t.Fatalf("winning activation: %+v, %v", state, err)
	}
	if same, err := s.SetTheme(ctx, site, 2, child); err != nil || same.Generation != 2 || same.ActorID == nil || *same.ActorID != designer {
		t.Fatalf("no-op lost activation attribution: %+v, %v", same, err)
	}
	if err := s.RevokeUserSession(ctx, site, digest); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetThemeForUser(ctx, site, designer, digest, 2, parent); !errors.Is(err, ErrForbidden) {
		t.Fatalf("signed-out actor changed the selection: %v", err)
	}
	if err := s.CreateUserSession(ctx, site, designer, 1, digest, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	if _, err := s.SetThemeForUser(ctx, site, designer, digest, 2, parent); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expired session changed the selection: %v", err)
	}
	if _, err := s.SetSiteRole(ctx, site, role, "Designer", []string{"content.read_draft"}, 1); err != nil {
		t.Fatal(err)
	}
	credential, err := s.SiteUserCredential(ctx, site, "designer")
	if err != nil {
		t.Fatal(err)
	}
	fresh := [32]byte{2}
	if err := s.CreateUserSession(ctx, site, designer, credential.Version, fresh, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetThemeForUser(ctx, site, designer, fresh, 2, parent); !errors.Is(err, ErrForbidden) {
		t.Fatalf("fresh session with withdrawn capability: %v", err)
	}
	if state, err := s.ThemeStatus(ctx, site); err != nil || state.Generation != 2 {
		t.Fatalf("denied writes advanced state: %+v, %v", state, err)
	}

	// Exercise the downgrade outside the journal. Refusing it must leave the
	// recorded actor available to the running installation.
	source, err := newCoreMigrationSource(engine)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	down, _, err := source.ReadDown(161)
	if err != nil {
		t.Fatal(err)
	}
	defer down.Close()
	if engine == PostgreSQL {
		statement, readErr := io.ReadAll(down)
		if readErr != nil {
			t.Fatal(readErr)
		}
		_, err = s.db.ExecContext(ctx, string(statement))
	} else {
		err = (mysqlMigrationDriver{db: s.db, ctx: ctx}).Run(down)
	}
	if err == nil || !strings.Contains(err.Error(), "retained theme activation attribution") {
		t.Fatalf("downgrade with a recorded actor: %v", err)
	}
	if state, err := s.ThemeStatus(ctx, site); err != nil || state.ActorID == nil || *state.ActorID != designer {
		t.Fatalf("activation attribution after refused downgrade: %+v, %v", state, err)
	}
}
