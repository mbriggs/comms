# Pre-first-turn idle Codex TUI strands inbound peer messages

- **Verdict**: `live`
- **Priority**: `p3`
- **Confidence**: `confirmed` (reproduced in TLA+ model `NoStrandedCodexMessage` and observed live in Rex pane test against `codex-cli 0.172.0`)
- **Rule broken**: `NoStrandedCodexMessage` — if Codex is idle and has unread messages in `new/`, a `codex queue` wakeup nudge must be queued.

## Shortest counterexample (2 steps)

1. Fresh interactive Codex TUI opens. `comms mcp --harness codex` registers `<pid>.json` with `status: "idle"` (`mcp/server.go:124`), while `LocalSession.HarnessSessionID` is still `""` because neither `SessionStart` nor `UserPromptSubmit` has fired yet.
2. A peer sends a message over UDS. `handleInboundUser` delivers it to `new/` and calls `maybeNudgeIdleCodex` (`mcp/server.go:245-256`), which returns early because `ls.HarnessSessionID == ""`.

## Harm and context

The message sits unread in `~/.comms/inbox/<pid>/new/` until the user types a first prompt in that Codex pane (at which point `UserPromptSubmit` drains it). The workflow "open a Codex pane and let another agent ping it immediately" does not wake up until the user primes Codex with one turn.

## Validation

See [validation/pre-first-turn-codex-stranded-message-validation.md](../validation/pre-first-turn-codex-stranded-message-validation.md).
