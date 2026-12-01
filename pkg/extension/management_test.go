package extension

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/uuid"
)

func managementFixture(t *testing.T, run ManagementCommand, validator AggregateValidator) (*Registry, fstest.MapFS, Handlers) {
	t.Helper()
	m := Manifest{ID: "example.management", Version: "1.0.0", ExtensionAPI: "^1.1.0", Kind: "trusted-go", Capabilities: []string{ModuleStorage, ModuleManagement}, Migrations: []string{"001-records", "002-receipts"}, Aggregates: []AggregateSpec{{ID: "example.management.records", Version: 1, Table: "records", Receipts: "receipts"}}, Management: []ManagementSpec{{ID: "example.management.save", Version: 1, Aggregate: "example.management.records", Permission: Operate}}}
	data, _ := json.Marshal(m)
	files := fstest.MapFS{"module.json": {Data: data}}
	for _, family := range []string{"postgres", "mysql"} {
		idType, dataType, options := "UUID", "TEXT", ""
		if family == "mysql" {
			idType, dataType, options = "BINARY(16)", "MEDIUMTEXT", " ENGINE=InnoDB DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_bin"
		}
		records := "CREATE TABLE IF NOT EXISTS {{prefix}}records (site_id " + idType + " NOT NULL,record_id " + idType + " NOT NULL,version BIGINT NOT NULL,last_request_id " + idType + " NOT NULL,private_data " + dataType + ",public_data " + dataType + ",purged BOOLEAN NOT NULL,PRIMARY KEY (site_id,record_id))" + options + ";"
		receipts := "CREATE TABLE IF NOT EXISTS {{prefix}}receipts (site_id " + idType + " NOT NULL,request_id " + idType + " NOT NULL,record_id " + idType + " NOT NULL,actor_id " + idType + " NOT NULL,fingerprint VARCHAR(64) NOT NULL,receipt " + dataType + " NOT NULL,PRIMARY KEY (site_id,request_id))" + options + ";"
		files["migrations/001-records/"+family+".sql"] = &fstest.MapFile{Data: []byte(records)}
		files["migrations/002-receipts/"+family+".sql"] = &fstest.MapFile{Data: []byte(receipts)}
	}
	if run == nil {
		run = func(context.Context, ManagementInput) (AggregateChange, error) {
			return AggregateChange{PrivateData: json.RawMessage(`{"private":1}`), PublicData: json.RawMessage(`{"public":1}`)}, nil
		}
	}
	if validator == nil {
		validator = func(context.Context, AggregateSnapshot) error { return nil }
	}
	handlers := Handlers{Management: map[string]ManagementCommand{m.Management[0].ID: run}, Aggregates: map[string]AggregateValidator{m.Aggregates[0].ID: validator}}
	builder := NewBuilder()
	if err := builder.ModuleWithHandlers(files, handlers); err != nil {
		t.Fatal(err)
	}
	registry, err := builder.Build()
	if err != nil {
		t.Fatal(err)
	}
	return registry, files, handlers
}

func TestManagementContractAndLegacyIdentity(t *testing.T) {
	r, files, handlers := managementFixture(t, nil, nil)
	legacy := sha256.Sum256([]byte(`{"id":"core.content","version":"1.0.0","extension_api":"1.0.0","kind":"host"}`))
	if r.Packages()[0].Digest != hex.EncodeToString(legacy[:]) {
		t.Fatal("additive host API changed existing core package identity")
	}
	if HostVersion != "1.1.0" {
		t.Fatal("management API version missing")
	}
	for _, change := range []func(*Manifest){
		func(m *Manifest) { m.ExtensionAPI = "^1.0.1" }, func(m *Manifest) { m.ExtensionAPI = "^1.0.999" },
		func(m *Manifest) { m.ExtensionAPI = "^1.0.0" }, func(m *Manifest) { m.Management[0].Permission = "catalog.write" }, func(m *Manifest) { m.Aggregates[0].Table = "../core" }, func(m *Manifest) { m.Aggregates[0].Receipts = m.Aggregates[0].Table }, func(m *Manifest) { m.Aggregates[0].Version = 2 }, func(m *Manifest) { m.Capabilities = []string{ModuleStorage} },
	} {
		var m Manifest
		if err := json.Unmarshal(files["module.json"].Data, &m); err != nil {
			t.Fatal(err)
		}
		change(&m)
		raw, _ := json.Marshal(m)
		invalid := maps.Clone(files)
		invalid["module.json"] = &fstest.MapFile{Data: raw}
		if err := NewBuilder().ModuleWithHandlers(invalid, handlers); err == nil {
			t.Fatal("accepted invalid management ownership or capability")
		}
	}
	for _, raw := range []string{strings.TrimSuffix(string(files["module.json"].Data), "}") + `,"unknown":true}`, strings.Replace(string(files["module.json"].Data), `"version":"1.0.0"`, `"version":"1.0.0","version":"1.0.0"`, 1)} {
		invalid := maps.Clone(files)
		invalid["module.json"] = &fstest.MapFile{Data: []byte(raw)}
		if err := NewBuilder().ModuleWithHandlers(invalid, handlers); err == nil {
			t.Fatal("accepted ambiguous manifest")
		}
	}
	badTable := maps.Clone(files)
	badTable["migrations/001-records/postgres.sql"] = &fstest.MapFile{Data: []byte(strings.Replace(string(files["migrations/001-records/postgres.sql"].Data), "private_data TEXT", "private_data TEXT NOT NULL", 1))}
	if NewBuilder().ModuleWithHandlers(badTable, handlers) == nil {
		t.Fatal("accepted incompatible owned record table")
	}
	var expanded Manifest
	_ = json.Unmarshal(files["module.json"].Data, &expanded)
	expanded.Migrations = append(expanded.Migrations, "003-hidden-copy")
	expandedRaw, _ := json.Marshal(expanded)
	expandedFiles := maps.Clone(files)
	expandedFiles["module.json"] = &fstest.MapFile{Data: expandedRaw}
	expandedFiles["migrations/003-hidden-copy/postgres.sql"] = &fstest.MapFile{Data: []byte("ALTER TABLE {{prefix}}records ADD COLUMN retained_private_copy TEXT;")}
	expandedFiles["migrations/003-hidden-copy/mysql.sql"] = &fstest.MapFile{Data: []byte("ALTER TABLE {{prefix}}records ADD COLUMN retained_private_copy MEDIUMTEXT;")}
	if NewBuilder().ModuleWithHandlers(expandedFiles, handlers) == nil {
		t.Fatal("owned aggregate format allowed a hidden payload-bearing column")
	}
	var m Manifest
	_ = json.Unmarshal(files["module.json"].Data, &m)
	m.Aggregates = nil
	m.Management = nil
	m.Migrations = nil
	m.Capabilities = nil
	m.ExtensionAPI = "^1.0.0"
	legacyRaw, _ := json.Marshal(m)
	if NewBuilder().Module(fstest.MapFS{"module.json": {Data: legacyRaw}}, nil) != nil {
		t.Fatal("legacy compatible module range rejected")
	}
	m.ExtensionAPI = "1.0.0"
	legacyRaw, _ = json.Marshal(m)
	if NewBuilder().Module(fstest.MapFS{"module.json": {Data: legacyRaw}}, nil) == nil {
		t.Fatal("silently widened an exact API pin")
	}
}

func TestManagementCallbackFailureBounds(t *testing.T) {
	in := ManagementInput{SiteID: uuid.New(), ActorID: uuid.New(), RecordID: uuid.New(), Payload: json.RawMessage(`{}`)}
	for _, run := range []ManagementCommand{
		func(context.Context, ManagementInput) (AggregateChange, error) { panic("private-cost:991337") },
		func(context.Context, ManagementInput) (AggregateChange, error) {
			return AggregateChange{}, errors.New("private-cost:991337")
		},
		func(context.Context, ManagementInput) (AggregateChange, error) {
			return AggregateChange{PrivateData: json.RawMessage(`{"x":"` + strings.Repeat("x", MaxAggregateBytes) + `"}`), PublicData: json.RawMessage(`{}`)}, nil
		},
		func(context.Context, ManagementInput) (AggregateChange, error) {
			return AggregateChange{PrivateData: json.RawMessage(`{}`), PublicData: json.RawMessage(`{"x":1,"x":2}`)}, nil
		},
	} {
		r, _, _ := managementFixture(t, run, nil)
		if _, err := r.RunManagement(t.Context(), "example.management.save", in); !errors.Is(err, ErrManagementFailed) || strings.Contains(err.Error(), "991337") {
			t.Fatal("callback failure escaped its bounded contract")
		}
	}
	r, _, _ := managementFixture(t, func(ctx context.Context, _ ManagementInput) (AggregateChange, error) {
		<-ctx.Done()
		return AggregateChange{}, ctx.Err()
	}, nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := r.RunManagement(ctx, "example.management.save", in); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled callback entered computation")
	}
	if _, err := CanonicalManagementObject([]byte(`{"value":1,"value":2}`), MaxAggregateBytes); err == nil {
		t.Fatal("ambiguous command data accepted")
	}
	started := make(chan struct{})
	release := make(chan struct{})
	r, _, _ = managementFixture(t, func(context.Context, ManagementInput) (AggregateChange, error) {
		close(started)
		<-release
		return AggregateChange{PrivateData: json.RawMessage(`{}`), PublicData: json.RawMessage(`{}`)}, nil
	}, nil)
	ctx, stop := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer stop()
	defer close(release)
	_, err := r.RunManagement(ctx, "example.management.save", in)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("noncooperative callback escaped host deadline")
	}
	select {
	case <-started:
	default:
		t.Fatal("callback deadline fixture did not enter computation")
	}
}
