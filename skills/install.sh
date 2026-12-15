#!/usr/bin/env bash
set -euo pipefail

SOURCE_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
SKILL_NAMES=(
  "pressprout-mcp-operator"
  "pressprout-theme-dev"
  "pressprout-module-dev"
  "pressprout-site-architect"
)

if [ "$#" -eq 0 ]; then
  TARGETS=("antigravity" "claude" "codex")
else
  TARGETS=("$@")
fi

copy_skill() {
  local name="$1"
  local dest_parent="$2"
  mkdir -p "$dest_parent"
  rm -rf "${dest_parent:?}/${name}"
  cp -R "${SOURCE_ROOT}/${name}" "${dest_parent}/${name}"
  to_lf "${dest_parent}/${name}"
}

# Windows checkouts hold CRLF; agents parse SKILL.md frontmatter, so installed copies use LF.
to_lf() {
  find "$1" -type f \( -name '*.md' -o -name '*.json' \) -exec perl -pi -e 's/\r$//' {} +
}

for target in "${TARGETS[@]}"; do
  case "$target" in
    antigravity)
      plugin_dir="${HOME}/.gemini/config/plugins/pressprout"
      skills_dir="${plugin_dir}/skills"
      mkdir -p "$skills_dir"
      cp "${SOURCE_ROOT}/plugin.json" "${plugin_dir}/plugin.json"
      cp "${SOURCE_ROOT}/README.md" "${plugin_dir}/README.md"
      to_lf "${plugin_dir}/plugin.json"
      to_lf "${plugin_dir}/README.md"
      for name in "${SKILL_NAMES[@]}"; do
        copy_skill "$name" "$skills_dir"
      done
      echo "[antigravity] Installed plugin to ${plugin_dir}"
      ;;
    claude)
      skills_dir="${HOME}/.claude/skills"
      for name in "${SKILL_NAMES[@]}"; do
        copy_skill "$name" "$skills_dir"
      done
      echo "[claude] Installed ${#SKILL_NAMES[@]} skills to ${skills_dir}"
      ;;
    codex)
      skills_dir="${HOME}/.codex/skills"
      for name in "${SKILL_NAMES[@]}"; do
        copy_skill "$name" "$skills_dir"
      done
      echo "[codex] Installed ${#SKILL_NAMES[@]} skills to ${skills_dir}"
      ;;
    *)
      echo "Unknown target: ${target} (expected: antigravity, claude, codex)" >&2
      exit 1
      ;;
  esac
done
