# Install the reviewed theme bytes

`theme inspect` validates a prepared package and reports its release digest without installing it. The optional `theme install --expected-digest` flag requires that reviewed digest before creating or changing the installed theme repository.

```sh
pressprout theme inspect --source ./journal-theme --themes-dir /path/to/installed-themes
pressprout theme install --source ./journal-theme --themes-dir /path/to/installed-themes --expected-digest REVIEWED_SHA256
```

Replace `REVIEWED_SHA256` with the exact `release.digest` from the reviewed inspection report or an independently trusted release record. Review the package identity, templates, browser assets, required capabilities and exact parent releases too. Obtain a third-party package's expected digest from a trusted channel independent of its untrusted contents. Merely inspecting downloaded bytes and copying their own digest does not establish who supplied them or whether they are safe.

The flag accepts exactly 64 lowercase hexadecimal characters. Explicitly passing an empty flag is an error; omitting the flag preserves the existing installation behavior. The normal successful JSON release receipt is unchanged.

The release digest covers the package's exact accepted file bytes, deterministic generated design-token CSS and the verified digest of its exact parent closure. It is the existing Pressprout release digest, not the hash of a ZIP, a single asset, or the manifest alone. Whitespace, line endings, asset/template/catalog changes and changed token values can change it. Source, parent and generated-token processing is identical to inspection.

Installation reads the source into memory once, validates that candidate, compares its digest, then publishes those same bytes. A malformed pin, mismatch, invalid template, missing parent or failed parent integrity check does not create an installation directory, stage a release or write generated files to the source. A different installed package with the same ID/version remains a conflict even if the new source matches its own expected digest. Repeating an identical installation is safe.

The bundled starter supports the same optional pin:

```sh
pressprout theme install --starter --themes-dir /path/to/installed-themes --expected-digest TRUSTED_STARTER_RELEASE_SHA256
```

Use the starter release digest associated with the exact executable's bundled release. When building from verified source, inspecting `themes/starter-1.2.0` reports the digest of the current embedded starter. Do not substitute the executable's own SHA-256 or a digest from a different starter version.

Installing a release does not activate it. Inspect the site's current generation with `theme status`, then use the established `theme activate --expected-generation` workflow. This flag does not introduce automatic updates, change activation/rollback behavior, or modify publication state.

A digest pin is an integrity check against the operator's expected bytes. It is not a publisher signature, key distribution mechanism, malware assessment or authenticity guarantee. The operator-managed source and installed repository remain trusted filesystem boundaries. Continue to verify artifact origin and rehearse deployment and recovery as described in [Upgrades and deployment](upgrades-and-deployment.md).
