package storage

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/modules/resourcetools"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

func TestManagementPublicLockOrderContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const owner = "test.public-dependencies"
	left, right := owner+".left", owner+".right"
	m := extension.Manifest{ID: owner, Version: "1.0.0", ExtensionAPI: "^1.3.0", Kind: "trusted-go", Dependencies: map[string]string{"core.content": "^1.0.0"}, Capabilities: []string{extension.ModuleStorage, extension.ModuleManagement}, Migrations: []string{"001-left", "002-left-receipts", "003-right", "004-right-receipts"}, Aggregates: []extension.AggregateSpec{{ID: left, Version: 1, Table: "left_records", Receipts: "left_receipts"}, {ID: right, Version: 1, Table: "right_records", Receipts: "right_receipts"}}, Management: []extension.ManagementSpec{{ID: owner + ".seed-left", Version: 1, Aggregate: left, Permission: extension.Operate}, {ID: owner + ".seed-right", Version: 1, Aggregate: right, Permission: extension.Operate}, {ID: owner + ".write-left", Version: 1, Aggregate: left, Permission: extension.Operate, ReadPublicAggregates: []string{right}, ProposalLifetimeSeconds: 900}, {ID: owner + ".write-right", Version: 1, Aggregate: right, Permission: extension.Operate, ReadPublicAggregates: []string{left}, ProposalLifetimeSeconds: 900}}}
	raw, _ := json.Marshal(m)
	files := fstest.MapFS{"module.json": {Data: raw}}
	for _, family := range []string{"postgres", "mysql"} {
		idType, dataType, options := "UUID", "TEXT", ""
		if family == "mysql" {
			idType, dataType, options = "BINARY(16)", "MEDIUMTEXT", " ENGINE=InnoDB DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_bin"
		}
		for index, aggregate := range m.Aggregates {
			offset := index * 2
			files["migrations/"+m.Migrations[offset]+"/"+family+".sql"] = &fstest.MapFile{Data: []byte("CREATE TABLE IF NOT EXISTS {{prefix}}" + aggregate.Table + " (site_id " + idType + " NOT NULL,record_id " + idType + " NOT NULL,version BIGINT NOT NULL,last_request_id " + idType + " NOT NULL,private_data " + dataType + ",public_data " + dataType + ",purged BOOLEAN NOT NULL,PRIMARY KEY (site_id,record_id))" + options + ";")}
			files["migrations/"+m.Migrations[offset+1]+"/"+family+".sql"] = &fstest.MapFile{Data: []byte("CREATE TABLE IF NOT EXISTS {{prefix}}" + aggregate.Receipts + " (site_id " + idType + " NOT NULL,request_id " + idType + " NOT NULL,record_id " + idType + " NOT NULL,actor_id " + idType + " NOT NULL,fingerprint VARCHAR(64) NOT NULL,receipt " + dataType + " NOT NULL,PRIMARY KEY (site_id,request_id))" + options + ";")}
		}
	}
	var computations atomic.Int64
	handlers := extension.Handlers{Management: map[string]extension.ManagementCommand{}, Aggregates: map[string]extension.AggregateValidator{}, ManagementReferences: map[string]extension.ManagementReferenceSelector{}}
	for _, aggregate := range m.Aggregates {
		handlers.Aggregates[aggregate.ID] = func(context.Context, extension.AggregateSnapshot) error { return nil }
	}
	for _, spec := range m.Management {
		handlers.Management[spec.ID] = func(ctx context.Context, in extension.ManagementInput) (extension.AggregateChange, error) {
			if err := ctx.Err(); err != nil {
				return extension.AggregateChange{}, err
			}
			if len(spec.ReadPublicAggregates) > 0 {
				computations.Add(1)
			}
			return extension.AggregateChange{PrivateData: json.RawMessage("{}"), PublicData: json.RawMessage("{}")}, nil
		}
		if len(spec.ReadPublicAggregates) > 0 {
			handlers.ManagementReferences[spec.ID] = func(ctx context.Context, payload json.RawMessage) ([]extension.AggregateReference, error) {
				var in struct {
					Source uuid.UUID `json:"source"`
				}
				if err := extension.DecodeManagementData(payload, &in); err != nil {
					return nil, err
				}
				return []extension.AggregateReference{{Aggregate: spec.ReadPublicAggregates[0], RecordID: in.Source}}, nil
			}
		}
	}
	builder := extension.NewBuilder()
	if err := resourcetools.Register(builder); err != nil {
		t.Fatal(err)
	}
	must(builder.ModuleWithHandlers(files, handlers))
	registry, err := builder.Build()
	must(err)
	must(store.MigrateModuleRegistry(ctx, registry))
	must(store.UseModuleRegistry(registry))
	binding, _ := registry.Aggregate(left)
	must(store.SetModulePackageEnabled(ctx, binding.Package, true, []string{"core.content"}, nil))
	actor, err := store.CreateSiteUser(ctx, contractSite, "public-lock-operator", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	authority := ModuleManagementAuthority{SiteID: contractSite, ActorID: actor}
	leftID, rightID := uuid.New(), uuid.New()
	for _, seed := range []struct {
		command string
		id      uuid.UUID
	}{{owner + ".seed-left", leftID}, {owner + ".seed-right", rightID}} {
		_, err := runCatalogFixture(ctx, store, registry, authority, ModuleManagementRequest{Command: seed.command, RecordID: seed.id, RequestID: uuid.New(), Payload: json.RawMessage("{}")})
		must(err)
	}
	prepare := func(command string, target, source uuid.UUID) (PreparedModuleManagement, extension.AggregateChange) {
		t.Helper()
		payload, _ := json.Marshal(map[string]uuid.UUID{"source": source})
		p, err := store.PrepareModuleManagement(ctx, authority, ModuleManagementRequest{Command: command, RecordID: target, RequestID: uuid.New(), ExpectedVersion: 1, Payload: payload}, binding.Package)
		must(err)
		change, err := registry.RunManagement(ctx, command, p.ComputationInput())
		must(err)
		return p, change
	}
	a, ca := prepare(owner+".write-left", leftID, rightID)
	b, cb := prepare(owner+".write-right", rightID, leftID)
	other, err := Open(ctx, engine, dsn)
	must(err)
	defer other.Close()
	must(other.UseModuleRegistry(registry))
	var mu sync.Mutex
	orderA, orderB := []string{}, []string{}
	firstLock := make(chan struct{})
	release := make(chan struct{})
	startedB := make(chan struct{})
	prefix := "module-management:public-row:"
	store.provisionHook = func(point string) error {
		if strings.HasPrefix(point, prefix) {
			mu.Lock()
			orderA = append(orderA, strings.TrimPrefix(point, prefix))
			n := len(orderA)
			mu.Unlock()
			if n == 1 {
				close(firstLock)
				select {
				case <-release:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
		}
		return nil
	}
	other.provisionHook = func(point string) error {
		if point == "module-management:before-public-locks" {
			select {
			case <-startedB:
			default:
				close(startedB)
			}
		}
		if strings.HasPrefix(point, prefix) {
			mu.Lock()
			orderB = append(orderB, strings.TrimPrefix(point, prefix))
			mu.Unlock()
		}
		return nil
	}
	doneA, doneB := make(chan error, 1), make(chan error, 1)
	go func() { _, err := store.CommitModuleManagement(ctx, a, ca); doneA <- err }()
	select {
	case <-firstLock:
	case <-ctx.Done():
		t.Fatal("first global row lock not reached")
	}
	go func() { _, err := other.CommitModuleManagement(ctx, b, cb); doneB <- err }()
	select {
	case <-startedB:
	case <-ctx.Done():
		t.Fatal("opposite command did not reach locks")
	}
	close(release)
	select {
	case err := <-doneA:
		must(err)
	case <-time.After(15 * time.Second):
		t.Fatal("opposite dependencies deadlocked")
	}
	select {
	case err := <-doneB:
		must(err)
	case <-time.After(15 * time.Second):
		t.Fatal("opposite dependencies did not complete")
	}
	store.provisionHook, other.provisionHook = nil, nil
	expectedFirst := extension.ModuleStoragePrefix(owner) + "left_records"
	if len(orderA) != 2 || len(orderB) != 2 || orderA[0] != expectedFirst || orderB[0] != expectedFirst {
		t.Fatalf("target and dependency sets locked in different orders: %v %v", orderA, orderB)
	}
	if computations.Load() != 2 {
		t.Fatal("transaction retries reran native computation")
	}
	must(store.VerifyModuleAggregates(ctx, registry))
}
