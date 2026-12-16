package app

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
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
	maxNetworkUpgradeTargets     = 1000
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
			config, err := readBoundedTextFile(c.String("targets-file"), 1<<20)
			if err != nil {
				return errors.New("could not read the network upgrade target manifest")
			}
			targets, err := parseNetworkUpgradeTargets([]byte(config))
			if err != nil {
				return err
			}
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

func parseNetworkUpgradeTargets(raw []byte) (map[uuid.UUID]networkUpgradeTarget, error) {
	var document struct {
		Sites []networkUpgradeTarget `json:"sites"`
	}
	if err := jsonv2.Unmarshal(raw, &document, jsonv2.RejectUnknownMembers(true)); err != nil || document.Sites == nil {
		return nil, errors.New("the target manifest must contain one JSON object with a sites array and known fields")
	}
	if len(document.Sites) > maxNetworkUpgradeTargets {
		return nil, errors.New("the target manifest exceeds the site limit")
	}
	targets := make(map[uuid.UUID]networkUpgradeTarget, len(document.Sites))
	for _, target := range document.Sites {
		if target.SiteID == uuid.Nil || len(target.DSNFile) > 4096 ||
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
