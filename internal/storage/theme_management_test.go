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

	// The history lists every generation newest first, with the desk actor's
	// name and the time schema 228 records.
	history, err := s.ThemeActivations(ctx, site, 0, 10)
	if err != nil || len(history) != 2 || history[0].Generation != 2 || history[0].Release == nil || *history[0].Release != *child ||
		history[0].ActorID == nil || *history[0].ActorID != designer || history[0].Actor != "designer" ||
		history[0].ActivatedAt == nil || !history[0].ActivatedAt.Equal(now.Add(-time.Minute)) ||
		history[1].Generation != 1 || history[1].Release == nil || *history[1].Release != *parent || history[1].ActorID != nil ||
		history[1].Actor != "" || history[1].ActivatedAt == nil {
		t.Fatalf("activation history: %+v, %v", history, err)
	}
	if older, err := s.ThemeActivations(ctx, site, 2, 10); err != nil || len(older) != 1 || older[0].Generation != 1 {
		t.Fatalf("history before generation 2: %+v, %v", older, err)
	}
	if first, err := s.ThemeActivations(ctx, site, 0, 1); err != nil || len(first) != 1 || first[0].Generation != 2 {
		t.Fatalf("one history row: %+v, %v", first, err)
	}
	for _, args := range [][2]int{{-1, 10}, {0, 0}, {0, MaxThemeActivationPage + 2}} {
		if _, err := s.ThemeActivations(ctx, site, int64(args[0]), args[1]); !errors.Is(err, ErrInvalid) {
			t.Fatalf("history arguments %v: %v", args, err)
		}
	}
	// Rows recorded before schema 228 have no time.
	if _, err := s.db.ExecContext(ctx, s.bind("UPDATE theme_activations SET activated_at=NULL WHERE site_id=? AND generation=1"), s.id(site)); err != nil {
		t.Fatal(err)
	}
	if history, err = s.ThemeActivations(ctx, site, 0, 10); err != nil || len(history) != 2 || history[1].ActivatedAt != nil || history[0].ActivatedAt == nil {
		t.Fatalf("history with an earlier row: %+v, %v", history, err)
	}
	run := func(read func(uint) (io.ReadCloser, string, error)) error {
		t.Helper()
		body, _, err := read(228)
		if err != nil {
			t.Fatal(err)
		}
		defer body.Close()
		statement, err := io.ReadAll(body)
		if err != nil {
			t.Fatal(err)
		}
		// The MySQL family's guarded scripts need the migration driver's directive handling;
		// a plain ALTER runs as it is.
		if engine != PostgreSQL && strings.HasPrefix(string(statement), "-- require") {
			return (mysqlMigrationDriver{db: s.db, ctx: ctx}).Run(strings.NewReader(string(statement)))
		}
		_, err = s.db.ExecContext(ctx, string(statement))
		return err
	}
	if err := run(source.ReadDown); err == nil || !strings.Contains(err.Error(), "retained theme activation times") {
		t.Fatalf("downgrade with recorded activation times: %v", err)
	}
	if history, err = s.ThemeActivations(ctx, site, 0, 1); err != nil || len(history) != 1 || history[0].ActivatedAt == nil {
		t.Fatalf("activation time after refused downgrade: %+v, %v", history, err)
	}
	// Without recorded times the downgrade drops the column and the upgrade adds it back.
	if _, err := s.db.ExecContext(ctx, s.bind("UPDATE theme_activations SET activated_at=NULL WHERE site_id=?"), s.id(site)); err != nil {
		t.Fatal(err)
	}
	if err := run(source.ReadDown); err != nil {
		t.Fatalf("downgrade without activation times: %v", err)
	}
	if _, err := s.ThemeActivations(ctx, site, 0, 1); err == nil {
		t.Fatal("the history still read activation times after the downgrade")
	}
	if err := run(source.ReadUp); err != nil {
		t.Fatalf("upgrade after the downgrade: %v", err)
	}
	if history, err = s.ThemeActivations(ctx, site, 0, 10); err != nil || len(history) != 2 || history[0].ActivatedAt != nil {
		t.Fatalf("history after the round trip: %+v, %v", history, err)
	}
}
