#!/bin/sh
# Regenerates every file derived from skills/open-write/SKILL.md (the canonical rules).
#   scripts/sync-integrations.sh           write the generated files
#   scripts/sync-integrations.sh --check   write nothing; list stale files; exit 1 if any
# OPEN_WRITE_ROOT overrides the repository root (the tests use a copy).
set -eu

root=${OPEN_WRITE_ROOT:-$(cd "$(dirname "$0")/.." && pwd)}
skill=$root/skills/open-write/SKILL.md
src=$root/integrations/src
check=0
case "${1:-}" in
  "") ;;
  --check) check=1 ;;
  *) echo "usage: $0 [--check]" >&2; exit 2 ;;
esac
stale=0
tmp=$(mktemp)
trap 'rm -f "$tmp"' EXIT

# body prints SKILL.md without its front matter (everything after the second --- line).
body() { awk 'n >= 2 { print; next } /^---$/ { n++ }' "$skill"; }

# emit REL: the content for generated file REL is on stdin; write it, or in --check mode report it if stale.
emit() {
  rel=$1
  cat >"$tmp"
  if [ -f "$root/$rel" ] && cmp -s "$tmp" "$root/$rel"; then return 0; fi
  if [ "$check" = 1 ]; then
    echo "stale: $rel"
    stale=1
  else
    mkdir -p "$(dirname "$root/$rel")"
    cp "$tmp" "$root/$rel"
    echo "wrote: $rel"
  fi
}

# --- generated files -------------------------------------------------------

# Claude Code: the skill itself, byte for byte.
emit .claude/skills/open-write/SKILL.md <"$skill"

# Other agents: the skill's rules under each agent's own file name; Cursor needs front matter first.
body | emit integrations/codex/AGENTS.md
body | emit integrations/gemini/GEMINI.md
{ cat "$src/cursor.mdc.head"; body; } | emit integrations/cursor/.cursor/rules/open-write.mdc
body | emit integrations/copilot/.github/copilot-instructions.md

[ "$stale" = 0 ] || { echo "run scripts/sync-integrations.sh to regenerate" >&2; exit 1; }
