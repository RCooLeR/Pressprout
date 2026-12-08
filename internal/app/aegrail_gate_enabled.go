//go:build aegrailgate

package app

import (
	"path/filepath"

	gate "github.com/RCooLeR/AegrailGate"
)

func configuredGate(path, historyDir, site string) (siteGate, error) {
	if path == "" {
		return nil, nil
	}
	store, err := gate.Open(path, []string{site})
	if err != nil {
		return nil, err
	}
	if historyDir == "" {
		if abs, err := filepath.Abs(filepath.Join(filepath.Dir(path), "history")); err == nil {
			historyDir = abs
		}
	}
	if historyDir != "" {
		// Best effort: enables sanitized request targets (full path + safe query
		// keys) in Live Traffic. If the directory is unwritable, Gate still runs.
		_ = store.EnableRequestHistory(site, historyDir)
	}
	return store, nil
}

func closeGate(g siteGate) {
	if store, ok := g.(*gate.Store); ok {
		_ = store.CloseRequestHistory()
	}
}

func setGateDeployment(g siteGate, site, public, listener, admin string, proxies []string) {
	if store, ok := g.(*gate.Store); ok {
		store.SetDeployment(site, gate.Deployment{Adapter: "Pressprout", PublicHost: public, Upstream: "in-process CMS", PublicListener: listener, AdminListener: admin, TrustedProxies: proxies})
	}
}
