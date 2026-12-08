# Custom site executable

This small custom host links a trusted Go module into the same Pressprout CLI,
server and worker. Its `example.callout` block returns the `text` attribute as
plain text for the host and theme to escape. The host validates the registered
block version; the module does not install a theme, edit content or publish a
page. See [the module guide](../../docs/themes-and-modules.md) for installing
and enabling modules and using extension blocks in a theme. Native modules run
as trusted code in the host process, not in a sandbox.

## Local development in a separate Go project

These commands are an example for a shell, from a new directory outside this
repository. Copy the four files in `cmd/site` into that directory, then point
the local replacement at an existing Pressprout checkout. Adjust the absolute
path for your machine. Use the Go version declared by that checkout.

```sh
go mod init example.org/my-site
go mod edit -require=github.com/RCooLeR/Pressprout@v0.0.0 -replace=github.com/RCooLeR/Pressprout=/path/to/Pressprout
GOWORK=off go test -mod=mod ./...
GOWORK=off go build -o site .
GOWORK=off go list -m github.com/RCooLeR/consent
./site module check
./site module list
./site version --sha256
```

Pressprout pins `github.com/RCooLeR/consent` to a public commit using a Go
pseudo-version. The `go list` command shows which version this site uses.
The executable embeds the existing Desk assets, so the Go build needs no
separate consent checkout or frontend build. For a Desk rebuild, follow the
[development example](../../docs/site/examples/development.md#build-a-site-executable-that-registers-a-block).

If you are developing consent alongside the host, you can temporarily override
the module in the site’s own `go.mod`. Go does not inherit a dependency’s
replacements. Remove that optional override and verify the selected version
with `GOWORK=off` before building for delivery.

`v0.0.0` is only a local replacement placeholder, not a Pressprout release or
a remote dependency pin. The current module path `pressprout` does not itself
specify a fetchable published distribution. Do not remove the replacement and
expect Go to download it. Once a distribution is established, use its actual
documented immutable source and version; do not invent a module path or pin.
Commit the independent site's `go.mod` and `go.sum` after selecting its real
distribution. The local replacement reads the checkout's current files, so a
dirty checkout cannot be reproduced from its commit alone.

Every build includes Aegrail Gate from the private module
`github.com/RCooLeR/AegrailGate`. Set `GOPRIVATE=github.com/RCooLeR/AegrailGate`
and give Git read access to that repository before `go mod tidy` or a build. A
build host without Git credentials stages the module source like the core and
points a `replace` at it; see [the Aegrail Gate guide](../../docs/aegrail-gate.md).

Record the site source revision and dirty status, the exact Pressprout source
revision and dirty status, the core dependency and toolchain locks, the module
manifest, and the resulting executable checksum. `version --sha256` reports the
binary's available embedded build information and checksum; it is not a full
receipt for the source of a separate local replacement. Preserve a clean,
identified source snapshot and the binary with the installation backup.
The receipt reports available declared core and kit module metadata, and marks
a local replacement unverifiable without printing its path. See
[build provenance](../../docs/build-provenance.md) for its limits.

The repository check `go test -work ./examples/site/...` also copies only this
small example into a temporary independent module, disables Go workspaces, and
builds it using an absolute local replacement for this checkout. It verifies
the module registration and CLI inventory; it does not prove a published
download or a complete site deployment.
