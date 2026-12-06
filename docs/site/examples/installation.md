# Install, deploy and import a site

Use the executable built for your site. These POSIX shell examples assume it is
on your PATH as `pressprout`. Replace the example domains, paths and IDs. Keep
database connection strings and the initial password in private files outside
the source tree. Each terminal and service needs its own database configuration.

## Start a local site

Use a new empty database. This example uses PostgreSQL. For MySQL or MariaDB,
choose the matching engine and include the database name in its driver DSN.
The installation account needs schema privileges. Prepare a separate password
file for the first administrator with at least 15 characters.

```sh
export PRESSPROUT_DB_ENGINE=postgres
export PRESSPROUT_DB_DSN_FILE=/private/local-install.dsn
pressprout version --sha256
pressprout site init --username owner --password-file /private/owner.password
pressprout site show
```

Keep the site, host and type IDs from the receipt. Verify them before importing.
A new site starts with the `analytics` and `collaboration` built-in modules on;
add `--modules forms,discussion` (IDs, `all` or `none`) to choose others, or
use `pressprout module enable --module <id>` later.
Running `site init` again preserves the existing account and content. For an
existing site, follow the [upgrade rehearsal](operations.md#rehearse-an-upgrade).

Use a runtime account for the server. Start with the default loopback listeners.

```sh
export PRESSPROUT_DB_DSN_FILE=/private/local-runtime.dsn
pressprout serve --admin-origin public --preview-origin public
```

From a second terminal, run `pressprout healthcheck`. Expect `Ready.` and open
[Desk](http://localhost:8080/admin/) as `owner`. Use the
[illustrated article guide](../illustrations.md) to create a Post. Save, preview
and publish one revision. Open its public path in a signed-out browser. Save a
second draft and confirm the public page still shows the first revision.

## Deploy behind an HTTPS proxy

The following example assumes an initialized site, a proxy on the same machine
and persistent directories already accessible to the service account. Configure
DNS and TLS for all three names. Forward each to the application listener with
its original Host header. Keep the operations listener private and exclude
preview links from access logs. Keep private and import directories outside
publicly served paths.

```sh
export PRESSPROUT_DB_ENGINE=postgres
export PRESSPROUT_DB_DSN_FILE=/run/secrets/library-runtime.dsn
pressprout serve \
  --listen 127.0.0.1:8080 --ops-listen 127.0.0.1:8081 \
  --public-origin https://library.example \
  --admin-origin https://desk.library.example \
  --preview-origin https://preview.library.example \
  --private-files-dir /srv/library/private \
  --themes-dir /srv/library/themes \
  --import-dir /srv/library/imports
```

In a separate supervised process use the same release and installation.

```sh
export PRESSPROUT_DB_ENGINE=postgres
export PRESSPROUT_DB_DSN_FILE=/run/secrets/library-runtime.dsn
pressprout worker
```

Check `pressprout healthcheck --url http://127.0.0.1:8081/readyz` from the host.
On staging, verify sign-in and private preview on their respective hosts, then
schedule a test article and confirm the worker publishes the intended revision.
Check the public page as a signed-out reader. Keep credentials and service
configuration separately from the [database, media and theme backup](operations.md#rehearse-an-upgrade).
Restore into an isolated empty target and verify it before depending on that backup.

## Rehearse a WordPress import

Inspect the [sample export](../../../testdata/wordpress/export.xml) and
[ACF definitions](../../../testdata/wordpress/acf.json) from the repository root.
This inventory reads local files and makes no changes to a site.

```sh
pressprout import wordpress inventory \
  --wxr testdata/wordpress/export.xml --acf testdata/wordpress/acf.json
```

For your own export, inventory its actual files first. Prepare the destination
types and map their real field and type IDs. The
[sample mapping](../../../testdata/wordpress/mapping.json) uses fixture IDs.
Choose a stable `source_key` for your source. Check the actor and site on an
isolated installation before applying. Set `SITE_ID` and `ACTOR_ID` to their
actual UUIDs. Omit `--acf` when the source has no ACF definitions.

```sh
pressprout import wordpress apply \
  --wxr /private/export.xml --acf /private/acf.json \
  --mapping /private/reviewed-mapping.json \
  --site-id "$SITE_ID" --actor-id "$ACTOR_ID"
```

This creates drafts by default. Review counts, conflicts and rejections before
resuming. Inspect password-protection flags, author mappings, media and links. A source
password does not carry over. Keep protected items private and set a new
password when required. For attachments, Desk can accept an uploads ZIP in
**Tools → Import**. Follow the job under **Recent imports**.

For a native package, follow the [preview and apply example](documentation.md#preview-then-apply-the-reviewed-package).
It shows how to bind an apply to the reviewed plan and retain the receipt.
