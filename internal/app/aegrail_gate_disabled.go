//go:build !aegrailgate

package app

import "errors"

func configuredGate(path, site string) (siteGate, error) {
	if path != "" {
		return nil, errors.New("Aegrail Gate requires a build with the aegrailgate tag")
	}
	return nil, nil
}

func setGateDeployment(g siteGate, site, public, listener, admin string, proxies []string) {}
