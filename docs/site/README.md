# Authored release documentation

This directory is the core-owned source for release documentation. `catalog.json`
lists the topics, facts packets and independently authored language editions.
A website consumes a checked bundle; these files do not seed a running site.

The current catalog selects English articles for technical review. Other language files remain in the
source tree outside this bundle. To include another language, check each edition
against the current facts, review its wording, then add it to the catalog and
list the locale in `required_locales`. Changing that list does not change the
languages available to readers or Desk users.

## Start with a task

- **Build a site.** [Install a local instance](examples/installation.md#start-a-local-site),
  [save and publish a Post](illustrations.md), then choose a
  [theme](examples/development.md#add-a-language-chooser-to-a-prepared-theme)
  or [custom module](../module-development.md) only where needed. See the
  [independent site build](examples/development.md#build-a-site-executable-that-registers-a-block)
  for the local Pressprout replacement and dependency checks.
- **Connect a reader or agent.** Turn on the `headless-api` or `agents` [built-in module](../../README.md#turn-built-in-modules-on-and-off),
  then use the [public content API](../public-content-api.md)
  for published pages and [agent discovery](../agent-discovery.md) for the
  public index. For private work, choose a [server-side API key](examples/editorial-api.md)
  or have a user [connect their own agent](locales/en/ai.connect-agent.json) and review its
  [consent screen](examples/integrations.md#review-the-agents-consent-screen).
  Check the live operation catalog before proposing a change.
- **Operate a site.** [Deploy the server and worker](examples/installation.md#deploy-behind-an-https-proxy),
  [rehearse an import](examples/installation.md#rehearse-a-wordpress-import)
  and [verify backup and restore](examples/operations.md#rehearse-an-upgrade).

## Read the guides and examples

| Topic | English article source | Practical companion |
| --- | --- | --- |
| Install and deploy | [First site](locales/en/getting-started.installation.json) | [Local and HTTPS configurations](examples/installation.md) |
| Import articles and packages | [Import workflows](locales/en/operations.imports.json) | [WordPress](examples/installation.md#rehearse-a-wordpress-import) and [native packages](examples/documentation.md) |
| Write, review and publish | [Article workflow](locales/en/writing.articles.json) | [Illustrated walkthrough](illustrations.md) |
| Build a site-owned executable | [Project structure](locales/en/projects.structure.json) | [Development examples](examples/development.md#build-a-site-executable-that-registers-a-block) |
| Develop and install a theme | [Theme development](locales/en/themes.development.json) | [Language chooser and theme release](examples/development.md#add-a-language-chooser-to-a-prepared-theme) |
| Build a custom module and Desk workflow | [Module development](locales/en/extensions.development.json) | [Structure, code and lifecycle](../module-development.md) |
| Read published content headlessly | [Public API](locales/en/api.public.json) | [HTTP and browser examples](examples/development.md#read-a-published-article-over-the-public-api) and [headless reader walkthrough](examples/headless-api.md) |
| Upgrade and recover | [Upgrade workflow](locales/en/operations.upgrades.json) | [Upgrade rehearsal](examples/operations.md#rehearse-an-upgrade) |
| Configure local vector search | [Local search](locales/en/search.local.json) | [Indexing and reader judgments](examples/operations.md#index-and-evaluate-local-reader-search) |
| Enable consent-gated GA4 | [Measurement](locales/en/measurement.ga4.json) | [Theme slot and browser checks](examples/operations.md#place-and-check-the-ga4-slot) |
| Connect a server job | [Personal integration keys](locales/en/api.integration-keys.json) | [Editorial API workflows](examples/editorial-api.md), [article saves](examples/operations.md#fetch-a-private-draft-then-save-one-change) and [analytics requests](examples/integrations.md#read-a-report-from-a-server-process) |
| Connect your agent | [Connect your agent](locales/en/ai.connect-agent.json) | [Agent consent walkthrough](examples/integrations.md#review-the-agents-consent-screen) |
| Connect an AI client | [Remote MCP](locales/en/ai.remote-mcp.json) | [Registration](examples/operations.md#register-a-remote-mcp-client-and-inspect-its-tools) and [agent consent walkthrough](examples/integrations.md#review-the-agents-consent-screen) |
| Author release documentation | [Documentation workflow](locales/en/documentation.authoring.json) | [Ordinary content-package import](examples/documentation.md) |

The JSON files are the authored article sources used by the importer. The
Markdown companions provide fenced, copyable code and the screenshots alongside
those sources. Code examples use placeholder identities and domains and state
their prerequisites; source and syntax review is distinct from executing them
against a configured installation. Screenshot provenance and refresh guidance
are in [assets/README.md](assets/README.md).

The current portable JSON format accepts text, headings, rich text and lists.
It does not carry screenshot bytes or standalone code blocks. These companion
files are not imported automatically. Use ordinary media and content editing on
the consuming site to include them in its documentation pages.

## Validate and prepare a release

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

The `technically-checked` status records a check against the implementation and
its references. It makes no claim of editorial approval, live deployment or a
completed language review. The current catalog still fails `--release-ready`. See the
[source format and release workflow](../release-documentation.md) for source
limits, review declarations, corrections and local-tag verification.
