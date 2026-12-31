# Pressprout Documentation

Pressprout is an all-in-one, self-hosted publishing and content platform written in Go — shipping a single static executable, an embedded React/TypeScript publishing Desk, three-engine SQL support (PostgreSQL, MySQL, MariaDB), native AI and Remote MCP integration, built-in firewall and security controls, privacy-first analytics and regional consent, a durable SQL job queue, and a live developer diagnostics stack out of the box.

> **Current baseline:** Core schema version `505` · Extension API `1.4.0` · Theme API `1.0.0` · 18 switchable built-in modules · 21 role capabilities across 8 built-in roles · 30 Desk interface languages.

---

## Start Here by Role

| If you are… | Start with |
| --- | --- |
| **New to Pressprout** | [Quickstart Guide](guides/quickstart.md) · [Site Layouts & Blueprints](guides/site-layouts.md) · [FAQ](reference/faq.md) |
| **Writing & publishing content** | [Editorial & Publishing Guide](guides/editorial-and-publishing.md) · [Platform Features](guides/platform-features.md) |
| **Designing themes & layouts** | [Custom Themes Guide](guides/custom-themes.md) · [Site Layouts](guides/site-layouts.md) · [Theme Examples](../examples/themes/README.md) |
| **Building custom Go modules** | [Custom Modules Guide](guides/custom-modules.md) · [Code Structure](architecture/code-structure.md) · [Database Schemas](architecture/database-schemas.md) |
| **Connecting AI agents & APIs** | [AI & Remote MCP Guide](guides/ai-and-mcp.md) · [API & MCP Reference](reference/api-and-mcp.md) · [AI Agent Skills](../skills/README.md) |
| **Operating in production** | [Deployment & Operations](guides/deployment-and-operations.md) · [Security & Access](guides/security-and-access.md) · [Troubleshooting](guides/troubleshooting.md) |
| **Migrating from WordPress** | [WordPress & ACF Migration Guide](guides/wordpress-migration.md) |

---

## Documentation Map

### Architecture & Internals
- [Filesystem Layout](architecture/filesystem-layout.md) — Repository tree and production runtime directories (`--private-files-dir`, `--themes-dir`, `--backup-dir`, `--import-dir`, `--mail-secrets-dir`, Aegrail Gate state, GeoIP MMDB, and secret `*_FILE` discipline).
- [Code Structure & Request Lifecycle](architecture/code-structure.md) — Accurate map of `cmd/`, `pkg/host`, `pkg/extension` (`1.4.0`), all `internal/*` packages by layer, the React/TypeScript Desk (`admin/src/features/*`), Mermaid request diagrams, invariants, and trust boundaries.
- [Database Schemas & 3-Engine Storage](architecture/database-schemas.md) — PostgreSQL 17+, MySQL 8.4+, and MariaDB 11.4+ contract, schema `505`, baseline `000317` + single-statement DDL migrations, Mermaid ER diagrams, custom-field indexing, and a complete catalog of all 200+ tables by domain.

### Guides
- [Quickstart](guides/quickstart.md) — Install locally in 5 minutes, initialize a site, run the bilingual demo, or deploy in a single container.
- [Site Layouts & Architecture Blueprints](guides/site-layouts.md) — Multilingual URL layout (`/` vs `/<tag>/`), static homepage + separate blog, Page Tree & Site Sections inheritance, reusable sections, headless/hybrid patterns, and 4 complete real-world blueprints.
- [Editorial & Publishing](guides/editorial-and-publishing.md) — Desk workspace, visual/code block editor, multilingual editions, revisions & diff/restore, live collaboration (presence, locks, merge), reviews, scheduling & campaigns, content quality, media library, and forms.
- [Platform Features](guides/platform-features.md) — Complete guide to all 20 built-in modules plus Admin Bar, In-Page Debug Bar, Telescope Diagnostics, Error & Warning Log, HTML Cache & `/metrics`, Durable Job Queue & Workers, Outbound Webhooks, Visual Form Builder, Audit Log, Maintenance Mode, SEO, Analytics & Regional Consent, Protected Downloads, Mail, Syndication, and Network.
- [Custom Themes](guides/custom-themes.md) — `pressprout theme scaffold`, `theme.json`, Go `html/template` hierarchy & presentation context, `--watch-theme` live-reload SSE, Visual Theme Designer tokens & child themes, compatibility preflight, and code samples.
- [Custom Go Modules](guides/custom-modules.md) — Declarative packages vs compiled Go modules (`pkg/extension` `1.4.0`), `pressprout module scaffold`, custom host builds, migrations, projections, public aggregates, blocks, form actions, management APIs, admin extensions, durable `JobSpec` (including `MCPExpose`) and `ScheduleSpec`.
- [AI & Remote MCP](guides/ai-and-mcp.md) — Zero-config Remote MCP (`/mcp`), OAuth 2.1 + PKCE, 180+ tools, 8 Resources, 5 Prompts, Tool Profiles, Approval Inbox (9 operations), opt-in loopback DCR, Compiled Module MCP Bridge, Stdio Editorial MCP, local Ollama editorial AI, image generation, and semantic vector search.
- [Deployment & Operations](guides/deployment-and-operations.md) — Reverse proxy configs (Caddy, nginx), systemd & Docker Compose, backups & restore, rehearsed upgrades, maintenance mode, Aegrail Gate, GeoIP, mail providers, and observability (`/healthz`, `/readyz`, `/metrics`).
- [Security & Access Control](guides/security-and-access.md) — Roles, 21 capabilities, multi-grant scoped access, TOTP 2FA & mandatory policies, breached-password check, OIDC SSO, sessions/devices, personal integration keys, Aegrail Gate firewall, IP rules, and secret management.
- [WordPress & ACF Migration](guides/wordpress-migration.md) — WXR imports, ACF schema compilation and location matching, uploads, terms, menus, redirects, comments, and WordPress RSS/Atom feed compatibility.
- [Troubleshooting & Diagnostics](guides/troubleshooting.md) — Practical playbooks using the Debug Bar, Request Diagnostics, Warning/Error Log, Queue inspector, HTML cache stats, and common operational fixes.

### Reference & FAQ
- [CLI Reference](reference/cli-reference.md) — Complete `pressprout` subcommand catalog and examples.
- [Configuration & Environment Variables](reference/configuration.md) — Complete boot flags, `PRESSPROUT_*` variables, secret `*_FILE` options, and live Desk settings.
- [API & Remote MCP Reference](reference/api-and-mcp.md) — Public Content API, Admin REST API, Personal Integration Keys, and Remote MCP tools, resources, prompts, and profiles.
- [Built-in Modules & Capabilities Matrix](reference/modules-and-capabilities.md) — All 18 built-in modules and the 8 built-in roles × 21 capabilities matrix.
- [Frequently Asked Questions (FAQ)](reference/faq.md) — Answers on architecture, databases, themes, modules, AI/MCP, security, performance, and migration.
- [Glossary](reference/glossary.md) — Core Pressprout terms and concepts.

---

## Deep Specification Documents

The repository also retains granular protocol and contract specifications alongside the structured guides above:

| Area | Detailed Specs |
| --- | --- |
| **Core contracts** | [storage.md](storage.md) · [publishing.md](publishing.md) · [editorial-workflows.md](editorial-workflows.md) · [editorial-authority.md](editorial-authority.md) · [platform-services.md](platform-services.md) |
| **Extensions & themes** | [themes-and-modules.md](themes-and-modules.md) · [module-development.md](module-development.md) · [module-management.md](module-management.md) · [admin-extensions.md](admin-extensions.md) · [public-aggregate-views.md](public-aggregate-views.md) · [theme-compatibility.md](theme-compatibility.md) · [theme-installation-integrity.md](theme-installation-integrity.md) · [local-theme-development.md](local-theme-development.md) · [prepared-theme-preview.md](prepared-theme-preview.md) · [responsive-images.md](responsive-images.md) |
| **APIs & AI** | [remote-mcp.md](remote-mcp.md) · [public-content-api.md](public-content-api.md) · [api-operation-catalog.md](api-operation-catalog.md) · [personal-integration-keys.md](personal-integration-keys.md) · [agent-discovery.md](agent-discovery.md) |
| **Security, privacy & mail** | [aegrail-gate.md](aegrail-gate.md) · [consent.md](consent.md) · [measurement.md](measurement.md) · [crawler-readiness.md](crawler-readiness.md) · [mail-providers.md](mail-providers.md) · [mailgun.md](mailgun.md) · [sendgrid-mail.md](sendgrid-mail.md) · [ses-mail.md](ses-mail.md) · [postmark-events.md](postmark-events.md) · [outbound-http.md](outbound-http.md) |
| **Operations & commerce** | [upgrades-and-deployment.md](upgrades-and-deployment.md) · [build-provenance.md](build-provenance.md) · [compatibility.md](compatibility.md) · [release-documentation.md](release-documentation.md) · [commerce-orders.md](commerce-orders.md) · [commerce-quotes.md](commerce-quotes.md) |
