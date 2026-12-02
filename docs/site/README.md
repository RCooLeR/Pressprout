# Authored release documentation

This directory is the core-owned source for release documentation. `catalog.json`
lists the topics, facts packets and independently authored language editions.
A website consumes a checked bundle; these files do not seed a running site.

The authoring corpus covers `documentation.authoring`, `themes.development`,
`projects.structure`, `operations.upgrades`, `search.local`, `api.public` and
`measurement.ga4` `api.integration-keys` and `ai.remote-mcp` in
all 30 shipped interface languages. Its editions remain `draft`. They have received automated structural and editorial checks,
not completed language or release approval.
These nine topics are not the complete product documentation inventory.

Compute a facts pin with `pressprout docs facts`, review editions against that
pin, then validate or package the directory using the exact software commit:

~~~sh
pressprout docs validate --source-dir docs/site --source-commit SOFTWARE_COMMIT
pressprout docs bundle --source-dir docs/site --source-commit SOFTWARE_COMMIT --output documentation-bundle.json
~~~

Replace `SOFTWARE_COMMIT` with the actual lowercase 40-hex commit being
described. It is a build input, so this source never needs to contain its own
future commit hash. Canonical facts fingerprints are not raw file checksums.

Keep topic and block identities stable through corrections within a locale.
Authors can reorganize or rewrite a locale independently. Review technical
fidelity and native phrasing separately; do not approve an edition simply
because another locale has passed review. Changed facts require rechecking the
edition before updating its pin.

`--release-ready` intentionally rejects these drafts. See the
[source format and release workflow](../release-documentation.md) for source
limits, review declarations, corrections and local-tag verification.
