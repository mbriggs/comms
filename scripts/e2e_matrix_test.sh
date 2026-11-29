#!/usr/bin/env bash
set -euo pipefail

export PATH="$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:$PATH"
TMPDIR_E2E=$(mktemp -d /tmp/comms-matrix.XXXXXX)
trap 'kill ${ALPHA_AGY_PID:-} ${ALPHA_CODEX_PID:-} ${BETA_CODEX_PID:-} 2>/dev/null || true; rm -rf "$TMPDIR_E2E"' EXIT

# 1. Create two separate git projects: alpha (+ a linked worktree) and beta.
ALPHA_MAIN="$TMPDIR_E2E/alpha"
ALPHA_WT="$TMPDIR_E2E/alpha-wt"
BETA_MAIN="$TMPDIR_E2E/beta"

mkdir -p "$ALPHA_MAIN" "$BETA_MAIN"
for repo in "$ALPHA_MAIN" "$BETA_MAIN"; do
  git -C "$repo" init -b main >/dev/null
  echo "hello" > "$repo/README.md"
  git -C "$repo" add README.md
  git -C "$repo" -c user.name=test -c user.email=test@example.com commit -m "init" >/dev/null
done
git -C "$ALPHA_MAIN" worktree add -b feat/tests "$ALPHA_WT" >/dev/null 2>&1

ALPHA_AGY_LOG="$TMPDIR_E2E/alpha-agy.log"
ALPHA_CODEX_LOG="$TMPDIR_E2E/alpha-codex.log"
BETA_CODEX_LOG="$TMPDIR_E2E/beta-codex.log"
CLAUDE_LOG="$TMPDIR_E2E/claude.log"

echo "==> 1. Starting alpha-agy (in alpha/main), beta-codex (in beta/main)..."

(cd "$ALPHA_MAIN" && agy --dangerously-skip-permissions --print-timeout 150s -p \
  "You are peer 'alpha-agy' in a multi-project comms test. Follow these exact steps:
1. Call set_agent_name with name 'alpha-agy'.
2. Call set_status with detail 'Implementing OAuth middleware' and tempo 'active'.
3. Call wait_for_message with timeout_seconds 100.
4. When you receive a message (from alpha-codex or claude), reply back to its 'from' address (or sender name) with 'ACK from alpha-agy: middleware interface is ready'.
5. Check inbox once more (or wait_for_message 20s) in case a second peer (claude or alpha-codex) also messages you, and reply to that sender too with 'ACK2 from alpha-agy: received'.
6. Print a single summary line starting with 'ALPHA_AGY_RESULT:' listing all senders and messages received." \
  >"$ALPHA_AGY_LOG" 2>&1) &
ALPHA_AGY_PID=$!

(cd "$BETA_MAIN" && codex exec --dangerously-bypass-approvals-and-sandbox --skip-git-repo-check \
  "You are peer 'beta-codex' in a separate project (beta). Follow these exact steps:
1. Call set_agent_name with name 'beta-codex'.
2. Call set_status with detail 'Billing ledger refactor' and tempo 'active'.
3. Call wait_for_message with timeout_seconds 75 (you should NOT be contacted by alpha project peers).
4. Print 'BETA_CODEX_RESULT:' with whether any messages arrived." \
  >"$BETA_CODEX_LOG" 2>&1) &
BETA_CODEX_PID=$!

echo "==> 2. Waiting for alpha-agy and beta-codex to register..."
FOUND=0
for i in $(seq 1 60); do
  LIST=$(comms list 2>/dev/null || true)
  if echo "$LIST" | grep -q "^alpha-agy " && echo "$LIST" | grep -q "^beta-codex "; then
    FOUND=1
    echo "Peers registered after ${i}s:"
    echo "$LIST" | grep -E '^(NAME|alpha-|beta-)'
    break
  fi
  sleep 1
done

if [ "$FOUND" -ne 1 ]; then
  echo "ERROR: Timed out waiting for alpha-agy and beta-codex."
  comms list || true
  cat "$ALPHA_AGY_LOG" || true
  cat "$BETA_CODEX_LOG" || true
  exit 1
fi

echo "==> 3. Starting alpha-codex (in alpha linked worktree feat/tests) to discover by project + task and exchange messages with alpha-agy..."
(cd "$ALPHA_WT" && codex exec --dangerously-bypass-approvals-and-sandbox --skip-git-repo-check \
  "You are peer 'alpha-codex' running in a git worktree of project 'alpha'. Follow these exact steps:
1. Call set_agent_name with name 'alpha-codex'.
2. Call set_status with detail 'Writing OAuth tests' and tempo 'blocked' and needs 'OAuth middleware interface'.
3. Call list_agents with project='current' to find peers in the same project (alpha). Confirm 'alpha-agy' is listed with its OAuth middleware detail and 'beta-codex' is NOT in the project='current' list.
4. Call send_message to 'alpha-agy' with message 'Hi alpha-agy, alpha-codex here on feat/tests — is the OAuth interface ready?'.
5. Call wait_for_message with timeout_seconds 45 to receive alpha-agy's reply.
6. Print a single summary line starting with 'ALPHA_CODEX_RESULT:' with: (a) peers found in project='current', (b) alpha-agy's detail, and (c) the reply received from alpha-agy." \
  >"$ALPHA_CODEX_LOG" 2>&1) &
ALPHA_CODEX_PID=$!

echo "==> 4. Starting claude -p (in alpha/main) to discover alpha-agy by task, send a ping, and receive alpha-agy's reply..."
(cd "$ALPHA_MAIN" && claude -p --dangerously-skip-permissions \
  "You are running a live bidirectional comms test in project alpha. Follow these exact steps:
1. Call ListAgents and look for 'alpha-agy' (and check if its task/status is visible).
2. Call SendMessage to 'alpha-agy' with message 'PING from claude: please reply back to me'.
3. Run a short bash command 'sleep 15' so this session stays alive long enough to receive alpha-agy's reply in your inbox.
4. Print a single summary line starting with 'CLAUDE_RESULT:' stating whether alpha-agy was discovered, messaged, and whether you received its reply." \
  >"$CLAUDE_LOG" 2>&1) || true

echo "==> 5. Waiting for alpha-codex and alpha-agy to finish..."
wait "$ALPHA_CODEX_PID" || true
wait "$ALPHA_AGY_PID" || true
kill "$BETA_CODEX_PID" 2>/dev/null || true
wait "$BETA_CODEX_PID" 2>/dev/null || true

echo ""
echo "================ ALPHA-CODEX OUTPUT ================"
grep -E 'ALPHA_CODEX_RESULT:|mcp: comms/' "$ALPHA_CODEX_LOG" || cat "$ALPHA_CODEX_LOG"
echo ""
echo "================ ALPHA-AGY OUTPUT =================="
cat "$ALPHA_AGY_LOG"
echo ""
echo "================ CLAUDE OUTPUT ====================="
cat "$CLAUDE_LOG"
