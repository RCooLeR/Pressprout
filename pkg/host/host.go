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

func RunWithOptions(ctx context.Context, args []string, output io.Writer, options Options) error {
	return app.RunWithAdmin(ctx, args, output, options.Admin, options.Modules...)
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
