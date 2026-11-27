//go:build aegrailgate

package app

import gate "github.com/RCooLeR/AegrailGate"

func configuredGate(path, site string) (siteGate, error) {
	if path == "" {
		return nil, nil
	}
	return gate.Open(path, []string{site})
}

func setGateDeployment(g siteGate, site, public, listener, admin string, proxies []string) {
	if store, ok := g.(*gate.Store); ok {
		store.SetDeployment(site, gate.Deployment{Adapter: "Pressprout", PublicHost: public, Upstream: "in-process CMS", PublicListener: listener, AdminListener: admin, TrustedProxies: proxies})
	}
}
