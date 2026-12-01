# Build provenance for a custom host

Run `site version --sha256` on the executable that will be deployed. The JSON
reports the binary's Go version, target, required core schema, theme and
extension API versions, and SHA-256 of that executable. `version`, `revision`
and `modified` describe the **main executable's** Go build metadata when it is
available. In a custom host that is the site, not the core dependency. These
fields can be absent or `(devel)`; they do not prove a clean dependency checkout.

The optional `core_module` and `kit_module` objects identify the matching Go
modules when Go embedded that information. Their `version` and `module_sum`
are the declared dependency version and Go module sum, when present. A module
sum identifies a downloaded module, not the final executable. The core may be
the main module in the stock executable. Missing objects mean the metadata is
unavailable or ambiguous, not that the dependency was not used.

`replacement.status` is `module` when the build metadata identifies a
versioned replacement; its path, version and module sum describe the effective
module. `local-unverifiable` means a local replacement was used. The receipt
deliberately omits its filesystem path and cannot identify its revision, dirty
state or bytes. `unverifiable` means replacement metadata was incomplete or
unsuitable to report. A declared `v0.0.0` with a local replacement is only a
local placeholder, not a published release. Go build information does not
establish dependency VCS revisions; do not infer them from the site's revision.

For a reviewable release, independently record clean site, core and kit source
identities and any local modifications; lock the toolchain, dependencies,
theme closure and frontend inputs; retain the executable and its checksum.
Capture module and theme inventories, schema version and deployment inputs as
well. A local replacement requires a separately preserved source snapshot or
other verified source identity. This command is one piece of release evidence,
not a complete reproducible-build manifest or proof of authenticity.
