# Pressprout AI Agent Skills

Portable [Agent Skills](https://agentskills.io) bundle for developing with and
operating **Pressprout CMS** across **Antigravity**, **Claude Code**, **OpenAI
Codex**, and any `SKILL.md`-compatible AI coding agent.

## Included Skills

| Skill | Use When |
| --- | --- |
| [`pressprout-mcp-operator`](./pressprout-mcp-operator/SKILL.md) | Operating or authoring content on a live Pressprout site via Remote MCP (`/mcp`) or Admin REST API (`/api/v1/*`) — tool profiles, read-first schema discovery, exact `pressprout.blocks` v1 JSON AST, 4-step media rendition pipeline, Approval Inbox discipline, diagnostics & queue triage. |
| [`pressprout-theme-dev`](./pressprout-theme-dev/SKILL.md) | Building or customizing runtime Go `html/template` themes and child themes — strict `theme.json`, template lookup & `missingkey=error` smoke checks, `.Content` context, `FuncMap` helpers, `design` scale & `tokens`, Site Sections, `--watch-theme` live reload. |
| [`pressprout-module-dev`](./pressprout-module-dev/SKILL.md) | Building declarative packages or compiled Go modules (`pkg/extension` `1.3.0`) and custom `pkg/host` binaries — embedded `module.json`, 3-engine `{{prefix}}` migrations, custom blocks, durable jobs with `MCPExpose: true`, recurring schedules. |
| [`pressprout-site-architect`](./pressprout-site-architect/SKILL.md) | Designing new Pressprout sites, content models, multilingual URL layouts, Page Trees, Site Sections, choosing among the 19 built-in modules & 16 capabilities, or planning WordPress/ACF migrations. |

---

## Install

### Windows (PowerShell)

Install into all three tools (Antigravity plugin + Claude Code + Codex):

```powershell
.\skills\install.ps1
```

Or select specific targets:

```powershell
.\skills\install.ps1 -Targets antigravity,claude,codex
```

### macOS / Linux (Bash)

```bash
./skills/install.sh              # installs into Antigravity, Claude Code, and Codex
./skills/install.sh antigravity  # or pass one or more targets: antigravity claude codex
```

### Manual Paths

| Tool | Target Location | Format |
| --- | --- | --- |
| **Antigravity** | `~/.gemini/config/plugins/pressprout/` | Plugin (`plugin.json` + `skills/<name>/SKILL.md`) |
| **Claude Code** | `~/.claude/skills/<name>/` | Individual skill folders (`SKILL.md` + `references/`) |
| **OpenAI Codex** | `~/.codex/skills/<name>/` | Individual skill folders (`SKILL.md` + `references/`) |

---

## Keeping Skills Updated

These skills live directly in `Pressprout/skills/` so anyone working with
Pressprout can install or re-sync them after pulling updates by re-running
`install.ps1` / `install.sh`. They intentionally live under `skills/` (not
`.agents/`, `.claude/`, or `.codex/`) so cloning Pressprout never injects
unwanted agent rules into your workspace automatically.
