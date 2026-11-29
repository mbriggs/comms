---
name: verify-comms-protocol
description: Verify comms cross-session message delivery, Codex idle push wakeup, and concurrent session-status updates with TLA+ before landing changes to inbox/, hook/, or mcp/.
---

# Verify Comms Delivery and Idle Push Protocol

Use this skill whenever a change touches maildir delivery, Codex idle push nudges, lifecycle hook draining/status updates, or MCP session-record mutations.

## Coverage record

- **Sync commit**: `1f2b98a`
- **Model**: `verification/tla/CommsDelivery.tla` (`verification/tla/CommsDelivery.cfg`, `verification/tla/CommsDelivery.view.mjs`)
- **Covered code**:
  - `inbox/maildir.go`: `Deliver`, `Drain`
  - `mcp/server.go`: `handleInboundUser`, `maybeNudgeIdleCodex`, `toolCheckInbox`, `toolSetAgentName`
  - `hook/hook.go`: `runCodex` (`session-start`, `user-prompt-submit`, `stop`) and `updateSessionActivity`

Check whether your change touches any covered file since the sync commit:

```sh
git diff --name-only 1f2b98a -- inbox/maildir.go mcp/server.go hook/hook.go
```

If covered code changed, inspect the diff against `verification/tla/CommsDelivery.tla` before trusting a pass. Update the TLA+ actions so every indivisible step in the model still matches an indivisible step in the Go code. Move the sync commit above forward only after you confirm the model matches the code at the new commit.

## Properties checked

- **`AtMostOnceDelivery`**: Every message written to `~/.comms/inbox/<pid>/new/` is delivered to the agent at most once across concurrent `Drain` callers (`UserPromptSubmit`, `check_inbox`, `Stop`).
- **`NoStrandedCodexMessage`**: Whenever Codex is idle (not in a turn) and `new/` is non-empty, a `codex queue` wakeup nudge is queued.
- **`DiskStatusMatchesIdle`**: Whenever Codex is idle and no rename is mid-flight, `~/.claude/sessions/<pid>.json` has `status: "idle"`.

## Run the check

```sh
./verification/check.sh
```

Read every result using the `statechart` skill: read `~/.claude/skills/statechart/SKILL.md`, or `~/.agents/skills/statechart/SKILL.md` outside Claude Code (in Antigravity, `~/.gemini/config/skills/statechart/SKILL.md`), and follow it. If none of those files exist, read TLC's own output directly.

Expected baseline:
- **Exit code 0 — all rules hold**: `TypeOK`, `AtMostOnceDelivery`, `NoStrandedCodexMessage`, `DiskStatusMatchesIdle`, and `NoDeadlock` (73 states, 195 steps).
- Previously fixed findings are archived under `verification/findings/fixed/`.

## Real bug vs. modeling error

1. Replay the shortest counterexample path step-by-step against the Go code in `inbox/maildir.go`, `mcp/server.go`, and `hook/hook.go`.
2. If every step in the counterexample corresponds to a reachable Go execution, it is a real finding. Do not weaken the invariant or the model to make it pass.
3. If a step is impossible in the real Go code (for example, a lock or guard now prevents the interleaving), update `CommsDelivery.tla` to reflect the real guard and re-run `./verification/check.sh`.

## Filing and validating new findings

- **Findings folder**: `verification/findings/`
- File any new invariant violation in `verification/findings/triage/` and validate it with `/validate-findings` before ranking or handing it off.
- **Validation facts**:
  - Shared facts live in `verification/findings/validation/FACTS.md`.
  - Replays run via `go test -race -count=1 ./inbox ./hook ./mcp` using `t.TempDir()` for `SessionsDir`, `SocksDir`, and `CommsRoot`. Never point replay tests at `~/.comms` or `~/.claude/sessions`.
  - No database is used; state is local JSON and maildir files on POSIX rename semantics.
