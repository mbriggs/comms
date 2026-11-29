#!/usr/bin/env bash
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TARGET="${1:-all}"
OUT_BASE="${2:-$(mktemp -d /tmp/comms-verify.XXXXXX)}"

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

JAR="${TLA2TOOLS_JAR:-}"
if [ -z "$STATECHART" ] && [ -z "$JAR" ]; then
  for candidate in \
    "$HOME/.local/share/mise/shims/tla2tools.jar" \
    /opt/homebrew/share/tla2tools/tla2tools.jar; do
    if [ -f "$candidate" ]; then
      JAR="$candidate"
      break
    fi
  done
fi

if [ -z "$STATECHART" ] && [ -z "$JAR" ]; then
  echo "comms verify: neither statechart skill nor tla2tools.jar found (set TLA2TOOLS_JAR)." >&2
  exit 2
fi

run_spec() {
  local name="$1"
  local spec="$REPO_ROOT/verification/tla/${name}.tla"
  local cfg="$REPO_ROOT/verification/tla/${name}.cfg"
  local view="$REPO_ROOT/verification/tla/${name}.view.mjs"
  local out_dir="$OUT_BASE/$name"

  if [ -n "$STATECHART" ]; then
    rm -rf "$out_dir"
    "$STATECHART" "$spec" --config "$cfg" --view "$view" --out "$out_dir"
  else
    java -XX:+UseParallelGC -cp "$JAR" tlc2.TLC -workers 1 -config "$cfg" "$spec"
  fi
}

STATUS=0
case "$TARGET" in
  delivery)
    run_spec CommsDelivery || STATUS=$?
    ;;
  agy)
    run_spec CommsAgyWatch || STATUS=$?
    ;;
  all)
    run_spec CommsDelivery || STATUS=$?
    echo ""
    run_spec CommsAgyWatch || STATUS=$?
    ;;
  *)
    echo "usage: $0 [all|delivery|agy] [out_dir]" >&2
    exit 2
    ;;
esac

exit "$STATUS"
