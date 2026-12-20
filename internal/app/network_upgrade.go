package app

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

const (
	maxNetworkTargetPathBytes    = 4096
	networkUpgradeRebuildBatches = 16
)

type networkUpgradeTarget struct {
	SiteID  uuid.UUID      `json:"site_id"`
	Engine  storage.Engine `json:"engine"`
	DSNFile string         `json:"dsn_file"`
}

type networkUpgradeOutcome struct {
	SiteID uuid.UUID `json:"site_id"`
	Status string    `json:"status"`
	Reason string    `json:"reason,omitempty"`
}

func networkUpgradeCommand(output io.Writer) *cli.Command {
	return &cli.Command{
		Name: "upgrade", Usage: "Upgrade independently installed network sites using an explicit local manifest",
		Flags: []cli.Flag{&cli.StringFlag{Name: "targets-file", Required: true, Usage: "Local JSON file listing the secondary database targets"}},
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.NArg() != 0 {
				return errors.New("network upgrade takes named options only")
			}
			file, err := os.Open(c.String("targets-file"))
			if err != nil {
				return errors.New("could not read the network upgrade target manifest")
			}
			defer file.Close()
			primary, err := openCommandStore(ctx, c)
			if err != nil {
				return errors.New("could not connect to the primary installation")
			}
			defer primary.Close()
			registry := commandRegistry(c)
			if err := installedSiteReady(ctx, primary, registry); err != nil {
				return errors.New("upgrade the primary installation and verify its readiness first")
			}
			receipt, err := primary.InstalledSite(ctx)
			if err != nil {
				return errors.New("the primary installation identity could not be verified")
			}
			entries, err := primary.NetworkDirectorySnapshot(ctx, receipt.SiteID)
			if err != nil {
				return errors.New("an enabled primary network directory is required")
			}
			targets, err := readNetworkUpgradeTargets(file, len(entries))
			if err != nil {
				return err
			}
			selected, err := selectNetworkUpgradeSites(entries, receipt.SiteID, targets)
			if err != nil {
				return err
			}
			result := struct {
				Sites []networkUpgradeOutcome `json:"sites"`
			}{Sites: make([]networkUpgradeOutcome, 0, len(selected))}
			failed := false
			for _, entry := range selected {
				outcome := upgradeNetworkTarget(ctx, registry, entry, targets[entry.SiteID])
				failed = failed || outcome.Status == "failed"
				result.Sites = append(result.Sites, outcome)
			}
			if err := json.NewEncoder(output).Encode(result); err != nil {
				return errors.New("could not write the network upgrade report")
			}
			if failed {
				return errors.New("one or more network sites could not be upgraded")
			}
			return nil
		},
	}
}

// Decode one target at a time. The directory snapshot bounds the target count.
// Allow for JSON escaping of a full path and retain the old whitespace allowance.
func readNetworkUpgradeTargets(reader io.Reader, sites int) (map[uuid.UUID]networkUpgradeTarget, error) {
	const allowance, perTarget = 1 << 20, 6*maxNetworkTargetPathBytes + 512
	if sites < 0 || int64(sites) > (math.MaxInt64-allowance-1)/perTarget {
		return nil, errors.New("invalid network directory size")
	}
	input := &io.LimitedReader{R: reader, N: allowance + int64(sites)*perTarget + 1}
	decoder := jsontext.NewDecoder(input)
	invalid := errors.New("the target manifest must contain one JSON object with a sites array and known fields")
	expect := func(kind byte) bool {
		token, err := decoder.ReadToken()
		return err == nil && byte(token.Kind()) == kind
	}
	if !expect('{') {
		return nil, invalid
	}
	name, err := decoder.ReadToken()
	if err != nil || name.Kind() != '"' || name.String() != "sites" || !expect('[') {
		return nil, invalid
	}
	targets := make(map[uuid.UUID]networkUpgradeTarget)
	for decoder.PeekKind() != ']' {
		if len(targets) >= sites {
			return nil, errors.New("the target manifest has more entries than the network directory")
		}
		var target networkUpgradeTarget
		if err := jsonv2.UnmarshalDecode(decoder, &target, jsonv2.RejectUnknownMembers(true)); err != nil {
			return nil, invalid
		}
		if target.SiteID == uuid.Nil || len(target.DSNFile) > maxNetworkTargetPathBytes ||
			strings.ContainsAny(target.DSNFile, "\x00\r\n") || !filepath.IsAbs(target.DSNFile) {
			return nil, errors.New("each target needs a nonzero site UUID and an absolute DSN file path")
		}
		switch target.Engine {
		case storage.PostgreSQL, storage.MySQL, storage.MariaDB:
		default:
			return nil, errors.New("each target needs a supported database engine")
		}
		if _, duplicate := targets[target.SiteID]; duplicate {
			return nil, errors.New("the target manifest repeats a site UUID")
		}
		targets[target.SiteID] = target
	}
	if !expect(']') || !expect('}') {
		return nil, invalid
	}
	if _, err := decoder.ReadToken(); err != io.EOF || input.N == 0 {
		return nil, invalid
	}
	return targets, nil
}

func selectNetworkUpgradeSites(entries []storage.NetworkSite, primary uuid.UUID, targets map[uuid.UUID]networkUpgradeTarget) ([]storage.NetworkSite, error) {
	selected := make([]storage.NetworkSite, 0, len(targets))
	for _, entry := range entries {
		if entry.SiteID == primary || entry.ProvisionState == "pending" {
			continue
		}
		if entry.ProvisionState != "" && entry.ProvisionState != "installed" && entry.ProvisionState != "ready" {
			return nil, errors.New("the network directory contains an unsupported site state")
		}
		if _, listed := targets[entry.SiteID]; !listed {
			return nil, errors.New("the target manifest omits a ready secondary site")
		}
		selected = append(selected, entry)
	}
	if len(selected) != len(targets) {
		return nil, errors.New("the target manifest includes an unknown, pending, or primary site")
	}
	slices.SortFunc(selected, func(a, b storage.NetworkSite) int { return bytes.Compare(a.SiteID[:], b.SiteID[:]) })
	return selected, nil
}

func upgradeNetworkTarget(ctx context.Context, registry *extension.Registry, site storage.NetworkSite, target networkUpgradeTarget) networkUpgradeOutcome {
	result := networkUpgradeOutcome{SiteID: site.SiteID, Status: "failed", Reason: "database_settings_unavailable"}
	if ctx.Err() != nil {
		result.Reason = "canceled"
		return result
	}
	dsn, err := readBoundedTextFile(target.DSNFile, 64<<10)
	if err != nil {
		return result
	}
	dsn = strings.TrimRight(dsn, "\r\n")
	connect, cancel := context.WithTimeout(ctx, 30*time.Second)
	store, err := storage.Open(connect, target.Engine, dsn)
	cancel()
	if err != nil {
		result.Reason = "database_unavailable"
		return result
	}
	defer store.Close()
	result.Reason = "installation_lock_unavailable"
	err = store.WithSiteInstallationLock(ctx, func() error {
		result.Reason = "database_target_unverified"
		if _, err := store.ProvisionDestination(ctx, dsn); err != nil {
			return err
		}
		result.Reason = "installation_identity_mismatch"
		receipt, err := store.InstalledSite(ctx)
		if errors.Is(err, storage.ErrRestoreMaintenance) {
			result.Reason = "restore_maintenance"
		}
		if err != nil {
			return err
		}
		if receipt.SiteID != site.SiteID || receipt.HostID != site.HostID {
			return storage.ErrSiteInstallOccupied
		}
		changed := !networkUpgradeCurrent(ctx, store, registry)
		if changed {
			result.Reason = "migration_failed"
			if err := prepareSiteSchema(ctx, store, target.Engine, dsn, registry); err != nil {
				return err
			}
		}
		result.Reason = "rebuild_failed"
		if err := store.UseModuleRegistry(registry); err != nil {
			return err
		}
		for range networkUpgradeRebuildBatches {
			count, ready, err := store.ReindexReferenceUsageBatch(ctx, site.SiteID)
			if err != nil {
				return err
			}
			changed = changed || count > 0
			if ready {
				result.Reason = "readiness_check_failed"
				if err := installedSiteReady(ctx, store, registry); err != nil {
					return err
				}
				result.Status, result.Reason = "already_current", ""
				if changed {
					result.Status = "upgraded"
				}
				return nil
			}
		}
		result.Reason = "rebuild_incomplete"
		return storage.ErrReferenceUsageRebuilding
	})
	if err != nil && ctx.Err() != nil {
		result.Reason = "canceled"
	}
	return result
}

func networkUpgradeCurrent(ctx context.Context, store *storage.Store, registry *extension.Registry) bool {
	if err := installedSiteReady(ctx, store, registry); err != nil {
		return false
	}
	status, err := installedModuleStatus(ctx, store, registry)
	if err != nil {
		return false
	}
	for _, pkg := range status {
		if pkg.CompiledVersion != "" && !pkg.ReleaseMatches {
			return false
		}
	}
	return store.CheckModuleMigrations(ctx, registry.MigrationPlans()) == nil
}
