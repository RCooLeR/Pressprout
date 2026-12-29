// Package host runs the Pressprout command line, web server and worker in a
// custom executable that links trusted Go modules.
package host

import (
	"context"
	"io"
	"io/fs"

	"github.com/RCooLeR/Pressprout/admin"
	"github.com/RCooLeR/Pressprout/internal/app"
	"github.com/RCooLeR/Pressprout/internal/modules"
	"github.com/RCooLeR/Pressprout/pkg/extension"
	"github.com/RCooLeR/Pressprout/pkg/host/metadata"
	"github.com/RCooLeR/Pressprout/pkg/host/pages"
)

// Run executes one command. Pass os.Args, including the executable name, and
// os.Stdout from main. The context controls the lifetime of serving and workers.
// Each registration adds its package to this invocation's bundled modules.
// Registration or dependency errors are returned before the command starts.
func Run(ctx context.Context, args []string, output io.Writer, register ...func(*extension.Builder) error) error {
	return app.Run(ctx, args, output, register...)
}

type AdminBundle = admin.Bundle
type AdminBuildManifest = extension.AdminBuildManifest
type Options struct {
	Modules []func(*extension.Builder) error
	Admin   *AdminBundle
}

// LoadAdminBundle snapshots deployment-owned embedded build output. There is
// deliberately no editor upload, remote script URL or mutable runtime loader.
func LoadAdminBundle(files fs.FS) (*AdminBundle, error) { return admin.LoadBundle(files) }

// RunWithOptions runs a custom command with the selected modules and desk.
func RunWithOptions(ctx context.Context, args []string, output io.Writer, options Options) error {
	return RunWithMetadata(ctx, args, output, options, metadata.Hooks{})
}

// RunWithMetadata runs the same commands as RunWithOptions with optional
// public page and sitemap hooks. Existing Options literals remain compatible.
func RunWithMetadata(ctx context.Context, args []string, output io.Writer, options Options, hooks metadata.Hooks) error {
	return RunWithHooks(ctx, args, output, options, Hooks{Metadata: hooks})
}

// Hooks are the parts of the public site that a custom host can take over.
type Hooks struct {
	Metadata metadata.Hooks
	Pages    pages.Hooks
}

// RunWithHooks runs the same commands with the host's own metadata, pages and
// addresses.
func RunWithHooks(ctx context.Context, args []string, output io.Writer, options Options, hooks Hooks) error {
	return app.RunWithHooks(ctx, args, output, options.Admin, hooks.Metadata, hooks.Pages, options.Modules...)
}

// DescribeAdminModules can run before frontend build and before Go embedding.
// It uses the same compiled registry and package fingerprints as the host.
func DescribeAdminModules(register ...func(*extension.Builder) error) (AdminBuildManifest, error) {
	registry, err := modules.Compile(register...)
	if err != nil {
		return AdminBuildManifest{}, err
	}
	return extension.DescribeAdminModules(registry), nil
}
