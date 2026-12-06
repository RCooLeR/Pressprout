//go:build aegrailgate

// Package aegrailgate runs Pressprout behind Aegrail Gate. It builds only with the aegrailgate tag
// and needs the private github.com/RCooLeR/AegrailGate module, so no other package imports it. An
// executable turns Gate on with a blank import from a file built with the same tag:
//
//	//go:build aegrailgate
//
//	package main
//
//	import _ "pressprout/pkg/aegrailgate"
package aegrailgate

import (
	gate "github.com/RCooLeR/AegrailGate"

	"pressprout/internal/app"
)

func init() {
	app.UseAegrailGate(app.AegrailGate{
		Open: func(state, site string) (app.SiteGate, error) {
			store, err := gate.Open(state, []string{site})
			if err != nil {
				return nil, err
			}
			return store, nil
		},
		Deployment: func(g app.SiteGate, site, public, listener, admin string, proxies []string) {
			if store, ok := g.(*gate.Store); ok {
				store.SetDeployment(site, gate.Deployment{Adapter: "Pressprout", PublicHost: public, Upstream: "in-process CMS", PublicListener: listener, AdminListener: admin, TrustedProxies: proxies})
			}
		},
	})
}
