package resourcetools

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

func upgradeRegistries(t *testing.T, version string) (previous, current, collision *extension.Registry) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// The 1.1.0 release introduced owned projections and shipped no block.
	const predecessor = `{
		"id":"library.resource-tools",
		"version":"1.1.0",
		"extension_api":"^1.0.0",
		"kind":"trusted-go",
		"dependencies":{"core.content":"^1.0.0"},
		"capabilities":["content.read-published","audit.record","module.storage"],
		"actions":[{"id":"library.resource-tools.reading-time","permission":"site.operate","content_type":"resource"}],
		"consumers":[{"id":"library.resource-tools.project","events":["content.published","content.unpublished"],
			"version":1,"content_type":"resource","projection_version":1,"projection_storage":"owned"}],
		"migrations":["001-create-projection","002-import-legacy-projection"]
	}`
	previousFiles := fstest.MapFS{"module.json": {Data: []byte(predecessor)}}
	must(fs.WalkDir(files, "migrations", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		raw, err := files.ReadFile(path)
		if err == nil {
			previousFiles[path] = &fstest.MapFile{Data: raw}
		}
		return err
	}))
	previousHandlers := extension.Handlers{
		Actions:   map[string]extension.Action{ReadingTime: readingTime},
		Consumers: map[string]extension.Consumer{Projection: projectPublished},
	}
	// The 1.2.0 release added the summary block without changing migrations.
	var predecessorDigest string
	switch version {
	case "1.1.0":
		predecessorDigest = "21c452d42ac3503099266372d4b547f158ea4fd4068be7024199ba668aabc3b8"
	case "1.2.0":
		predecessorDigest = "29f9e5ed3bd3f7121ad9bb74a42e5bfe6321389c21fc58f07881bc166d9cc3ab"
		manifest := strings.Replace(predecessor, "1.1.0", version, 1)
		manifest = strings.TrimSuffix(manifest, "}") + `,"blocks":[{"id":"library.resource-summary","version":1,"target_type":"resource"}]}`
		previousFiles["module.json"] = &fstest.MapFile{Data: []byte(manifest)}
		previousHandlers.Renderers = map[string]extension.BlockRenderer{Summary: renderSummary}
	default:
		t.Fatalf("unknown Resource Tools predecessor %q", version)
	}
	build := func(packageFiles fs.FS, handlers extension.Handlers) *extension.Registry {
		t.Helper()
		builder := extension.NewBuilder()
		must(builder.ModuleWithHandlers(packageFiles, handlers))
		registry, err := builder.Build()
		must(err)
		return registry
	}
	previous = build(previousFiles, previousHandlers)
	builder := extension.NewBuilder()
	must(Register(builder))
	current, err := builder.Build()
	must(err)
	oldPkg, newPkg := previous.Packages()[1], current.Packages()[1]
	// Pin the accepted predecessor identity. Deriving both releases from the
	// same migration files alone would hide accidental edits to a shipped step.
	const owner = "library.resource-tools"
	if oldPkg.ID != owner || newPkg.ID != owner || oldPkg.Version != version || newPkg.Version != "1.3.0" ||
		oldPkg.Digest != predecessorDigest || oldPkg.Digest == newPkg.Digest || !reflect.DeepEqual(previous.MigrationPlans(), current.MigrationPlans()) {
		t.Fatalf("expected distinct sample releases with identical owned migration plans, got %+v and %+v", oldPkg, newPkg)
	}
	sameVersionManifest, err := files.ReadFile("module.json")
	must(err)
	previousFiles["module.json"] = &fstest.MapFile{Data: bytes.Replace(sameVersionManifest, []byte(newPkg.Version), []byte(oldPkg.Version), 1)}
	previousHandlers.Renderers = map[string]extension.BlockRenderer{Summary: renderSummary}
	collision = build(previousFiles, previousHandlers)
	if collision.Packages()[1].Version != oldPkg.Version || collision.Packages()[1].Digest == oldPkg.Digest {
		t.Fatal("expected the new manifest with the predecessor version to have a different digest")
	}
	return previous, current, collision
}

func TestResourceToolsHistoricPackages(t *testing.T) {
	for _, version := range []string{"1.1.0", "1.2.0"} {
		t.Run(version, func(t *testing.T) {
			previous, current, _ := upgradeRegistries(t, version)
			if len(previous.ProjectionFields()) != 0 {
				t.Fatal("predecessor exposed theme projection fields")
			}
			fields := current.ProjectionFields()
			want := extension.ProjectionFieldBinding{
				Field:   extension.ProjectionFieldSpec{ID: "library.reading-time", Property: "minutes", Label: "Reading time (minutes)"},
				Package: current.Packages()[1], ConsumerID: Projection, ContentType: "resource", ProjectionVersion: 1, Owned: true,
			}
			if len(fields) != 1 || fields[0] != want {
				t.Fatalf("unexpected theme projection field bindings %+v", fields)
			}
		})
	}
}

func TestResourceToolsPackageUpgrade(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	activation := os.Getenv("PRESSPROUT_TEST_RESOURCE_TOOLS_UPGRADE")
	if engine == "" || dsn == "" || os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" ||
		(activation != "enabled" && activation != "disabled") {
		t.Skip("requires a fresh disposable database and enabled or disabled predecessor state")
	}
	version := os.Getenv("PRESSPROUT_TEST_RESOURCE_TOOLS_PREDECESSOR")
	if version == "" {
		version = "1.1.0"
	}
	previous, current, collision := upgradeRegistries(t, version)
	oldPkg, newPkg := previous.Packages()[1], current.Packages()[1]
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const owner = "library.resource-tools"
	must(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer store.Close()
	must(store.MigrateModuleRegistry(ctx, previous))
	dependencies := []string{"core.content"}
	must(store.SetModulePackageEnabled(ctx, oldPkg, true, dependencies, nil))
	site, host, kind, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "library", Key: "resource", Label: "Resource"}))
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en",
		Title: "Resource", Slug: "resource", Body: []byte(`[{"type":"paragraph","text":"Two words"}]`),
	})
	must(err)
	_, err = store.Publish(ctx, storage.PublishInput{
		PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version},
		HostID:            host, Revision: draft.Revision, Path: "/en/resource", Visibility: "public",
	})
	must(err)
	publication, err := store.CurrentOwnedModulePublication(ctx, owner, site, draft.ContentID, "resource")
	must(err)
	data, err := projectPublished(ctx, extension.Publication{Public: true, Text: "Two words"})
	must(err)
	must(store.RebuildOwnedModuleProjection(ctx, owner, true, Projection, "resource", 1, publication, data))
	readProjection := func() (storage.ModuleProjection, error) {
		return store.ReadOwnedModuleProjection(ctx, owner, true, site, draft.ContentID, Projection, "resource", 1)
	}
	original, err := readProjection()
	must(err)
	enabled := activation == "enabled"
	if !enabled {
		must(store.SetModulePackageEnabled(ctx, oldPkg, false, dependencies, nil))
	}
	readState := func() storage.InstalledModuleState {
		t.Helper()
		states, err := store.InstalledModuleStates(ctx)
		must(err)
		for _, state := range states {
			if state.ID == owner {
				return state
			}
		}
		t.Fatal("sample module absent")
		return storage.InstalledModuleState{}
	}
	before := readState()
	if before.ModulePackage != oldPkg || before.Enabled != enabled {
		t.Fatalf("unexpected predecessor state %+v", before)
	}
	if err := store.MigrateModuleRegistry(ctx, collision); !errors.Is(err, storage.ErrModulePackageMismatch) {
		t.Fatalf("same-version digest change returned %v", err)
	}
	if rejected := readState(); !reflect.DeepEqual(rejected, before) {
		t.Fatalf("rejected release changed predecessor state to %+v", rejected)
	}
	must(store.MigrateModuleRegistry(ctx, current))
	must(store.CheckModuleMigrations(ctx, current.MigrationPlans()))
	upgraded := readState()
	if upgraded.ModulePackage != newPkg || upgraded.Enabled != enabled || upgraded.Generation != before.Generation+1 ||
		!reflect.DeepEqual(upgraded.Dependencies, before.Dependencies) {
		t.Fatalf("unexpected upgraded state %+v", upgraded)
	}
	must(store.MigrateModuleRegistry(ctx, current))
	if repeated := readState(); !reflect.DeepEqual(repeated, upgraded) {
		t.Fatalf("repeated migration changed upgraded state to %+v", repeated)
	}
	if !enabled {
		if _, err := readProjection(); !errors.Is(err, storage.ErrModuleDisabled) {
			t.Fatalf("disabled projection returned %v", err)
		}
		must(store.ActivateMigratedModule(ctx, newPkg, dependencies, nil, current.MigrationPlans()))
	}
	retained, err := readProjection()
	must(err)
	if !reflect.DeepEqual(retained, original) || !json.Valid(retained.Data) {
		t.Fatalf("owned projection changed from %+v to %+v", original, retained)
	}
	t.Logf("%s predecessor upgraded %s (%s) to %s (%s) with both migrations and owned data retained",
		activation, oldPkg.Version, oldPkg.Digest, newPkg.Version, newPkg.Digest)
}
