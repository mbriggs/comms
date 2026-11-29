#!/usr/bin/env bash
set -euo pipefail

export PATH="$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:$PATH"
TMPDIR_E2E=$(mktemp -d /tmp/comms-e2e.XXXXXX)
trap 'kill ${AGY_PID:-} ${CODEX_PID:-} 2>/dev/null || true; rm -rf "$TMPDIR_E2E"' EXIT

AGY_LOG="$TMPDIR_E2E/agy.log"
CODEX_LOG="$TMPDIR_E2E/codex.log"
CLAUDE_LOG="$TMPDIR_E2E/claude.log"

echo "==> 1. Launching e2e-agy (Antigravity CLI) and e2e-codex (Codex CLI)..."

agy --dangerously-skip-permissions --print-timeout 120s -p \
  "You are running a live comms integration test. Follow these exact steps using your comms MCP tools:
1. Call set_agent_name with name 'e2e-agy'.
2. Call wait_for_message with timeout_seconds 90.
3. When you receive a message, call send_message to 'e2e-codex' with message 'RELAY from agy: got claude ping'.
4. If the incoming message has a 'from' address, also call send_message back to that 'from' address with message 'PONG from agy'.
5. Print a single summary line starting with 'AGY_RESULT:' including the received message body and sender, then finish." \
  >"$AGY_LOG" 2>&1 &
AGY_PID=$!

codex exec --dangerously-bypass-approvals-and-sandbox --skip-git-repo-check \
  "You are running a live comms integration test. Follow these exact steps using your comms MCP tools:
1. Call set_agent_name with name 'e2e-codex'.
2. Call wait_for_message with timeout_seconds 90.
3. When you receive a message, if it has a 'from' address, call send_message back to that 'from' address with message 'PONG from codex'.
4. Call check_inbox (and if empty, wait_for_message with timeout_seconds 25) to also receive the relay message from e2e-agy.
5. Print a single summary line starting with 'CODEX_RESULT:' listing every message you received, then finish." \
  >"$CODEX_LOG" 2>&1 &
CODEX_PID=$!

echo "==> 2. Waiting for e2e-agy and e2e-codex to register in ~/.claude/sessions/..."
FOUND=0
for i in $(seq 1 60); do
  LIST=$(comms list 2>/dev/null || true)
  if echo "$LIST" | grep -q "^e2e-agy " && echo "$LIST" | grep -q "^e2e-codex "; then
    FOUND=1
    echo "Both peers registered after ${i}s:"
    echo "$LIST" | grep -E '^(NAME|e2e-)'
    break
  fi
  sleep 1
done

if [ "$FOUND" -ne 1 ]; then
  echo "ERROR: Timed out waiting for e2e-agy and e2e-codex to register."
  echo "--- comms list ---"
  comms list || true
  echo "--- agy.log ---"
  cat "$AGY_LOG" || true
  echo "--- codex.log ---"
  cat "$CODEX_LOG" || true
  exit 1
fi

echo "==> 3. Launching claude -p to discover and message e2e-agy and e2e-codex natively..."
claude -p --dangerously-skip-permissions \
  "You are running a live comms integration test. Follow these exact steps using your native ListAgents and SendMessage tools:
1. Call ListAgents and confirm both 'e2e-agy' and 'e2e-codex' appear in the peer list.
2. Call SendMessage to send 'PING from claude to agy' to 'e2e-agy'.
3. Call SendMessage to send 'PING from claude to codex' to 'e2e-codex'.
4. Print a single summary line starting with 'CLAUDE_RESULT:' stating whether both peers were discovered and messaged (and any replies if received)." \
  >"$CLAUDE_LOG" 2>&1 || true

echo "==> 4. Waiting for e2e-agy and e2e-codex to finish..."
wait "$AGY_PID" || true
wait "$CODEX_PID" || true

echo ""
echo "================ CLAUDE OUTPUT ================"
cat "$CLAUDE_LOG"
echo ""
echo "================ AGY OUTPUT ==================="
cat "$AGY_LOG"
echo ""
echo "================ CODEX OUTPUT ================="
cat "$CODEX_LOG"
