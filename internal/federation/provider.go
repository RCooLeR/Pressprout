// Package federation adapts the shared OpenID Connect provider for local sign-in.
package federation

import (
	"context"

	"github.com/RCooLeR/kit/webauth/oidcsso"
)

type Config = oidcsso.Config
type Identity = oidcsso.Identity
type Attempt = oidcsso.Attempt
type Provider = oidcsso.Provider
type LazyProvider = oidcsso.LazyProvider

var (
	ErrConfiguration  = oidcsso.ErrConfiguration
	ErrDiscovery      = oidcsso.ErrDiscovery
	ErrAuthentication = oidcsso.ErrAuthentication
)

func NewProvider(ctx context.Context, config Config) (*Provider, error) {
	return oidcsso.NewProvider(ctx, config)
}

func NewLazyProvider(config Config) (*LazyProvider, error) {
	return oidcsso.NewLazyProvider(config)
}

func NewAttempt() (Attempt, error) {
	return oidcsso.NewAttempt()
}
