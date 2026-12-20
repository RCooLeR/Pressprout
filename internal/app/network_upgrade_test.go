package app

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestNetworkUpgradeManifest(t *testing.T) {
	target := networkUpgradeTarget{SiteID: uuid.New(), Engine: storage.PostgreSQL, DSNFile: filepath.Join(t.TempDir(), "target.dsn")}
	entry, err := json.Marshal(target)
	if err != nil {
		t.Fatal(err)
	}
	valid := `{"sites":[` + string(entry) + `]}`
	parsed, err := readNetworkUpgradeTargets(strings.NewReader(valid), 1)
	if err != nil || parsed[target.SiteID] != target {
		t.Fatalf("valid target manifest: %+v, %v", parsed, err)
	}
	for _, input := range []string{
		`{}`, `null`, `{"sites":null}`, `{"sites":[null]}`, `{"sites":[],"sites":[]}`, valid + `{}`,
		`{"sites":[` + string(entry) + "," + string(entry) + `]}`,
		strings.Replace(valid, `"site_id":`, `"Site_ID":`, 1),
		strings.Replace(valid, `"engine":`, `"password":"redacted","engine":`, 1),
		strings.Replace(valid, `"postgres"`, `"unknown"`, 1),
		`{"sites":[{"site_id":"` + target.SiteID.String() + `","engine":"postgres","dsn_file":"relative.dsn"}]}`,
	} {
		if _, err := readNetworkUpgradeTargets(strings.NewReader(input), 2); err == nil {
			t.Fatal("invalid target manifest was accepted")
		}
	}
	primary, pending := uuid.New(), uuid.New()
	entries := []storage.NetworkSite{{SiteID: target.SiteID}, {SiteID: primary}, {SiteID: pending, ProvisionState: "pending"}}
	if selected, err := selectNetworkUpgradeSites(entries, primary, parsed); err != nil || len(selected) != 1 || selected[0].SiteID != target.SiteID {
		t.Fatalf("unexpected selection %+v, %v", selected, err)
	}
	for _, excluded := range []uuid.UUID{primary, pending, uuid.New()} {
		parsed[excluded] = target
		if _, err := selectNetworkUpgradeSites(entries, primary, parsed); err == nil {
			t.Fatal("an out-of-scope target was accepted")
		}
		delete(parsed, excluded)
	}
	if _, err := selectNetworkUpgradeSites(entries, primary, nil); err == nil {
		t.Fatal("an incomplete target manifest was accepted")
	}
}

func TestNetworkUpgradeDirectoryBudget(t *testing.T) {
	var sites []networkUpgradeTarget
	var directory []storage.NetworkSite
	path := filepath.Join(t.TempDir(), strings.Repeat("a", 1100))
	for range 1001 {
		id := uuid.New()
		sites = append(sites, networkUpgradeTarget{SiteID: id, Engine: storage.PostgreSQL, DSNFile: path})
		directory = append(directory, storage.NetworkSite{SiteID: id, ProvisionState: "ready"})
	}
	raw, err := json.Marshal(map[string]any{"sites": sites})
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range []int{-1, 0, len(directory) - 1} {
		if _, err := readNetworkUpgradeTargets(strings.NewReader(string(raw)), size); err == nil {
			t.Fatalf("accepted manifest with directory size %d", size)
		}
	}
	targets, err := readNetworkUpgradeTargets(strings.NewReader(string(raw)), len(directory))
	if err != nil {
		t.Fatal(err)
	}
	if selected, err := selectNetworkUpgradeSites(directory, uuid.New(), targets); err != nil || len(selected) != len(directory) {
		t.Fatalf("selected %d sites: %v", len(selected), err)
	}
}
