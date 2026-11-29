#!/usr/bin/env bash
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SPEC="$REPO_ROOT/verification/tla/CommsDelivery.tla"
CFG="$REPO_ROOT/verification/tla/CommsDelivery.cfg"
VIEW="$REPO_ROOT/verification/tla/CommsDelivery.view.mjs"
OUT_DIR="${1:-$(mktemp -d /tmp/comms-verify.XXXXXX)}"

# Locate the statechart script if available (Claude Code, Codex, or Antigravity skill dirs).
STATECHART=""
for candidate in \
  "$HOME/.claude/skills/statechart/scripts/statechart" \
  "$HOME/.agents/skills/statechart/scripts/statechart" \
  "$HOME/.gemini/config/skills/statechart/scripts/statechart"; do
  if [ -x "$candidate" ]; then
    STATECHART="$candidate"
    break
  fi
done

if [ -n "$STATECHART" ]; then
  rm -rf "$OUT_DIR"
  exec "$STATECHART" "$SPEC" --config "$CFG" --view "$VIEW" --out "$OUT_DIR"
fi

# Fallback: run TLC directly via tla2tools.jar.
JAR="${TLA2TOOLS_JAR:-}"
if [ -z "$JAR" ]; then
  for candidate in \
    "$HOME/.local/share/mise/shims/tla2tools.jar" \
    /opt/homebrew/share/tla2tools/tla2tools.jar; do
    if [ -f "$candidate" ]; then
      JAR="$candidate"
      break
    fi
  done
fi

if [ -z "$JAR" ]; then
  echo "comms verify: neither statechart skill nor tla2tools.jar found (set TLA2TOOLS_JAR)." >&2
  exit 2
fi

exec java -XX:+UseParallelGC -cp "$JAR" tlc2.TLC -workers 1 -config "$CFG" "$SPEC"
