#!/usr/bin/env bash
set -euo pipefail

export PATH="$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:$PATH"
COMMS_BIN="${COMMS_BIN:-$HOME/.local/bin/comms}"
TMPDIR_PUSH=$(mktemp -d /tmp/comms-push.XXXXXX)
trap 'kill ${AGY_PID:-} 2>/dev/null || true; rm -rf "$TMPDIR_PUSH"' EXIT

AGY_LOG="$TMPDIR_PUSH/agy.log"
RESULT_FILE="$TMPDIR_PUSH/result.txt"

echo "==> 1. Launching push-agy to test idle comms watch --once --agy wakeup and re-arm..."
(cd "$TMPDIR_PUSH" && exec agy --dangerously-skip-permissions --output-format stream-json --print-timeout 120s -p \
  "You are running a live push-wakeup test. Follow these exact steps:
1. Call set_agent_name with name 'push-agy'.
2. Run '$COMMS_BIN watch --once --agy' in the background (WaitMsBeforeAsync: 500, IsDaemon: false), then end your turn immediately so you go idle.
3. When the watcher exits with PUSH_1, re-arm '$COMMS_BIN watch --once --agy' in the background (WaitMsBeforeAsync: 500, IsDaemon: false) and end your turn immediately.
4. When the watcher exits with PUSH_2, write a single line starting with 'PUSH_AGY_RESULT:' containing both received messages to '$RESULT_FILE', then re-arm '$COMMS_BIN watch --once --agy' in the background and end your turn." \
  >"$AGY_LOG" 2>&1) &
AGY_PID=$!

echo "==> 2. Waiting for push-agy to register, arm its first watcher, and go idle..."
MCP_PID=""
FIRST_WATCH_PID=""
for i in $(seq 1 60); do
  LINE=$("$COMMS_BIN" list 2>/dev/null | grep -m1 "^push-agy " || true)
  if [ -n "$LINE" ]; then
    SOCK=$(echo "$LINE" | awk '{print $NF}')
    MCP_PID=$(basename "$SOCK" .sock)
    IDLE_COUNT=$(grep -c "root agent idle" "$AGY_LOG" 2>/dev/null || true)
    if [ -f "$HOME/.comms/watch/$MCP_PID.pid" ] && [ "${IDLE_COUNT:-0}" -ge 1 ]; then
      FIRST_WATCH_PID=$(cat "$HOME/.comms/watch/$MCP_PID.pid" 2>/dev/null || true)
      if [ -n "$FIRST_WATCH_PID" ]; then
        echo "push-agy idle and armed (mcp_pid=$MCP_PID, watch_pid=$FIRST_WATCH_PID) after ${i}s"
        break
      fi
    fi
  fi
  sleep 1
done

if [ -z "$MCP_PID" ] || [ -z "$FIRST_WATCH_PID" ]; then
  echo "ERROR: push-agy did not register, arm watcher, and go idle in time (MCP_PID=$MCP_PID)."
  ls -la "$HOME/.comms/watch/" 2>/dev/null || true
  "$COMMS_BIN" list 2>/dev/null || true
  cat "$AGY_LOG" || true
  exit 1
fi

echo "==> 3. Sending PUSH_1 to idle push-agy..."
"$COMMS_BIN" send @push-agy "PUSH_1: first idle push"

echo "==> 4. Waiting for push-agy to wake on PUSH_1 and re-arm a new watcher..."
REARMED=0
for i in $(seq 1 45); do
  if [ -f "$HOME/.comms/watch/$MCP_PID.pid" ]; then
    CUR_WATCH_PID=$(cat "$HOME/.comms/watch/$MCP_PID.pid" 2>/dev/null || true)
    if [ -n "$CUR_WATCH_PID" ] && [ "$CUR_WATCH_PID" != "$FIRST_WATCH_PID" ]; then
      echo "Re-armed with new watch_pid=$CUR_WATCH_PID after ${i}s"
      REARMED=1
      break
    fi
  fi
  sleep 1
done
sleep 3

if [ "$REARMED" -ne 1 ]; then
  echo "ERROR: push-agy did not re-arm watcher after PUSH_1."
  cat "$AGY_LOG" || true
  exit 1
fi

echo "==> 5. Sending PUSH_2 to re-armed idle push-agy..."
"$COMMS_BIN" send @push-agy "PUSH_2: second idle push after rearm"

echo "==> 6. Waiting for push-agy to wake on PUSH_2 and write result..."
PASS=0
for i in $(seq 1 45); do
  if [ -f "$RESULT_FILE" ] && grep -q "PUSH_AGY_RESULT:" "$RESULT_FILE" && grep -q "PUSH_1" "$RESULT_FILE" && grep -q "PUSH_2" "$RESULT_FILE"; then
    PASS=1
    break
  fi
  sleep 1
done

echo ""
echo "================ PUSH AGY RESULT ================"
cat "$RESULT_FILE" 2>/dev/null || cat "$AGY_LOG"

if [ "$PASS" -ne 1 ]; then
  echo "ERROR: result did not contain both PUSH_1 and PUSH_2."
  exit 1
fi
echo "PASS: push-agy woke on PUSH_1 while idle, re-armed, and woke on PUSH_2 while idle."
