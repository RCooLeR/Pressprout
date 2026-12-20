package storage

import (
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

// Built-in modules share module_states with compiled modules: their state is
// installation-wide, dependencies and the active theme's requirements are
// checked on every change, and compiled-module reads never see their rows.
func TestBuiltinModuleContract(t *testing.T) {
	ctx, s, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	required := func(err error, module, by string) {
		t.Helper()
		var refused *ModuleRequiredError
		if !errors.As(err, &refused) || refused.Module != module || refused.By != by {
			t.Fatalf("expected %s to need %s, got %v", by, module, err)
		}
	}
	// Migration 334 predates announcements. Missing switches use their default.
	initial, err := s.ReadModules(ctx)
	must(err)
	if want := builtinmodules.Everything().With(builtinmodules.HeadlessAPI, false).With(builtinmodules.Sections, false).With(builtinmodules.Announcements, false); initial != want {
		t.Fatalf("migrated module state %v, want %v", initial, want)
	}
	states, err := s.BuiltinModuleStates(ctx)
	must(err)
	if len(states) != len(builtinmodules.All()) || states[0].ID != builtinmodules.Forms || states[0].Generation != 1 {
		t.Fatalf("module states %+v", states)
	}

	// Dependencies: agents needs api-keys, in both directions.
	_, err = s.SetModule(ctx, builtinmodules.APIKeys, false)
	required(err, builtinmodules.APIKeys, builtinmodules.Agents)
	_, err = s.SetModule(ctx, builtinmodules.Agents, false)
	must(err)
	set, err := s.SetModule(ctx, builtinmodules.APIKeys, false)
	must(err)
	if set.On(builtinmodules.APIKeys) || set.On(builtinmodules.Agents) || !s.ModuleOn(ctx, builtinmodules.Forms) {
		t.Fatalf("module state after changes %v", set)
	}
	_, err = s.SetModule(ctx, builtinmodules.Agents, true)
	required(err, builtinmodules.APIKeys, builtinmodules.Agents)
	if _, err := s.SetModule(ctx, "blog", true); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown module: %v", err)
	}
	if _, err := s.SetModule(ctx, hostModule, false); !errors.Is(err, ErrInvalid) {
		t.Fatalf("the host module changed: %v", err)
	}
	// Turning a module on or off again is idempotent and keeps its generation.
	_, err = s.SetModule(ctx, builtinmodules.Forms, false)
	must(err)
	_, err = s.SetModule(ctx, builtinmodules.Forms, false)
	must(err)
	states, err = s.BuiltinModuleStates(ctx)
	must(err)
	if states[0].On || states[0].Generation != 2 {
		t.Fatalf("forms after turning it off twice: %+v", states[0])
	}

	// Another process sees the change on its next read.
	peer, err := Open(ctx, engine, dsn)
	must(err)
	defer peer.Close()
	if peer.ModuleOn(ctx, builtinmodules.Forms) || peer.ModuleOn(ctx, builtinmodules.APIKeys) || !peer.ModuleOn(ctx, builtinmodules.Analytics) {
		t.Fatal("a second store read a different module state")
	}

	// A theme that requires a module can be activated only while it is on,
	// and the module cannot be turned off while that theme is active.
	ref := &ThemeReference{ID: "forms-theme", Version: "1.0.0", Digest: strings.Repeat("a", 64)}
	s.UseThemeModules(func(theme ThemeReference) ([]string, error) {
		if theme.ID == ref.ID {
			return []string{builtinmodules.Forms}, nil
		}
		return nil, nil
	})
	_, err = s.SetTheme(ctx, contractSite, 0, ref)
	var refused *ModuleRequiredError
	if !errors.As(err, &refused) || refused.Module != builtinmodules.Forms || refused.Theme == nil || refused.Theme.ID != ref.ID {
		t.Fatalf("activated a theme while its module was off: %v", err)
	}
	_, err = s.SetModule(ctx, builtinmodules.Forms, true)
	must(err)
	state, err := s.SetTheme(ctx, contractSite, 0, ref)
	must(err)
	_, err = s.SetModule(ctx, builtinmodules.Forms, false)
	if !errors.As(err, &refused) || refused.Theme == nil || refused.Theme.ID != ref.ID {
		t.Fatalf("turned off a module the active theme requires: %v", err)
	}
	_, err = s.SetTheme(ctx, contractSite, state.Generation, nil)
	must(err)
	_, err = s.SetModule(ctx, builtinmodules.Forms, false)
	must(err)

	// Compiled-module reads never see built-in rows.
	installed, err := s.InstalledModuleStates(ctx)
	must(err)
	for _, state := range installed {
		if builtinmodules.Known(state.ID) {
			t.Fatalf("compiled module states list built-in module %s", state.ID)
		}
	}
	enabled, err := s.EnabledModules(ctx)
	must(err)
	if slices.ContainsFunc(enabled, builtinmodules.Known) {
		t.Fatalf("enabled compiled modules list a built-in module: %v", enabled)
	}

	// A module this binary does not know keeps its row; a missing row has the
	// module's default.
	_, err = s.db.ExecContext(ctx, "INSERT INTO module_states (module_id,enabled) VALUES ('retired',TRUE)")
	must(err)
	_, err = s.db.ExecContext(ctx, "DELETE FROM module_states WHERE module_id='collaboration'")
	must(err)
	set, err = s.ReadModules(ctx)
	must(err)
	if !set.On(builtinmodules.Collaboration) || set.On(builtinmodules.Forms) {
		t.Fatalf("defaults for missing rows: %v", set)
	}
	if _, err := s.InstalledModuleStates(ctx); err != nil {
		t.Fatalf("an unknown one-segment row broke compiled module reads: %v", err)
	}
}

// Migrations 334-337 move the analytics, consent and agents switches into
// module state. A downgrade refuses while a module holds a value the restored
// column would lose.
func TestBuiltinModuleMigrationContract(t *testing.T) {
	ctx, store, engine, _ := contractStore(t, false)
	source, err := newCoreMigrationSource(engine)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	run := func(version uint, read func(uint) (io.ReadCloser, string, error)) error {
		t.Helper()
		body, _, err := read(version)
		if err != nil {
			t.Fatal(err)
		}
		defer body.Close()
		statement, err := io.ReadAll(body)
		if err != nil {
			t.Fatal(err)
		}
		if engine != PostgreSQL && strings.HasPrefix(string(statement), "-- require") {
			return (mysqlMigrationDriver{db: store.db, ctx: ctx}).Run(strings.NewReader(string(statement)))
		}
		_, err = store.db.ExecContext(ctx, string(statement))
		return err
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	set := func(id string, on bool) {
		t.Helper()
		_, err := store.SetModule(ctx, id, on)
		must(err)
	}
	store.now = func() time.Time { return time.Date(2026, 10, 3, 14, 59, 0, 0, time.UTC) }
	admin := agentContractSession(t, store, "announcements-admin", UserGrant{Role: "admin"}, true)
	items := []Announcement{{Message: "Вітаємо!", Placement: "card"}}
	if _, err := store.SaveAnnouncements(ctx, admin, 0, items); !errors.Is(err, ErrModuleDisabled) {
		t.Fatalf("save while disabled: %v", err)
	}
	set(builtinmodules.Announcements, true)
	created, err := store.SaveAnnouncements(ctx, admin, 0, items)
	must(err)
	set(builtinmodules.Announcements, false)
	must(store.VerifyAnnouncements(ctx))
	if err := run(383, source.ReadDown); err == nil {
		t.Fatal("downgrade discarded an announcement draft")
	}
	set(builtinmodules.Announcements, true)
	saved, err := store.ReadAnnouncements(ctx, contractSite)
	must(err)
	if saved.Version != 1 || !slices.Equal(saved.Items, created.Items) {
		t.Fatalf("retained announcements: %+v", saved)
	}
	version := checkAnnouncementStatistics(t, ctx, store, admin, saved)
	if err := run(385, source.ReadDown); err == nil {
		t.Fatal("downgrade discarded daily announcement statistics")
	}
	if err := run(384, source.ReadDown); err == nil {
		t.Fatal("downgrade discarded announcement statistics")
	}
	_, err = store.SaveAnnouncements(ctx, admin, version, []Announcement{})
	must(err)
	if counts, err := store.AnnouncementStatistics(ctx, contractSite); err != nil || len(counts) != 0 {
		t.Fatalf("removed announcement retained statistics: %+v, %v", counts, err)
	}
	must(run(385, source.ReadDown))
	must(run(384, source.ReadDown))
	must(run(383, source.ReadDown))
	must(run(383, source.ReadUp))
	must(run(384, source.ReadUp))
	must(run(385, source.ReadUp))
	set(builtinmodules.Analytics, false)
	// The agents module is on after the migration; connections_enabled would come back off.
	if err := run(337, source.ReadDown); err == nil {
		t.Fatal("downgraded below schema 337 while the agents module is on")
	}
	set(builtinmodules.Agents, false)
	must(run(337, source.ReadDown))
	if err := run(336, source.ReadDown); err == nil {
		t.Fatal("downgraded below schema 336 while the consent module is on")
	}
	set(builtinmodules.Consent, false)
	must(run(336, source.ReadDown))
	if err := run(335, source.ReadDown); err == nil {
		t.Fatal("downgraded below schema 335 while the analytics module is off")
	}
	set(builtinmodules.Analytics, true)
	must(run(335, source.ReadDown))
	must(run(334, source.ReadDown))
	var rows int
	must(store.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM module_states WHERE "+builtinModuleRows).Scan(&rows))
	if rows != 0 {
		t.Fatalf("schema 333 kept %d built-in module rows", rows)
	}
	// The old switches, as an older binary would have saved them.
	_, err = store.db.ExecContext(ctx, store.bind("UPDATE consent_settings SET enabled=TRUE WHERE site_id=?"), store.id(contractSite))
	must(err)
	_, err = store.db.ExecContext(ctx, store.bind("INSERT INTO analytics_settings(site_id,enabled,not_found_monitor,settings_version,updated_at) VALUES (?,FALSE,TRUE,1,?)"),
		store.id(contractSite), store.now().UTC())
	must(err)
	for _, version := range []uint{334, 335, 336, 337} {
		must(run(version, source.ReadUp))
	}
	modules, err := store.ReadModules(ctx)
	must(err)
	if modules.On(builtinmodules.Analytics) || !modules.On(builtinmodules.Consent) || !modules.On(builtinmodules.Agents) || modules.On(builtinmodules.HeadlessAPI) {
		t.Fatalf("upgraded module state %v", modules)
	}
	setting, err := store.GetAnalyticsSetting(ctx, contractSite)
	must(err)
	if !setting.NotFoundMonitor || setting.Version != 1 {
		t.Fatalf("analytics setting after the upgrade %+v", setting)
	}
}
