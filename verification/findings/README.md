# Comms Verification Findings

| Status | Priority | Finding | Resolution |
| :--- | :--- | :--- | :--- |
| `fixed` | `p3` | [Pre-first-turn idle Codex TUI strands inbound peer messages](fixed/p3-pre-first-turn-codex-stranded-message.md) | Added Rex pane fallback nudge in `mcp/server.go:maybeNudgeIdleCodex` when `HarnessSessionID == ""` |
| `fixed` | `p3` | [Unlocked read-modify-write in `toolSetAgentName` can clobber `status="idle"` back to `"busy"`](fixed/p3-set-agent-name-clobbers-idle-status.md) | Serialized `<pid>.json` and `LocalSession` RMW via `syscall.Flock` in `protocol.UpdateSession` and `inbox.Store.UpdateLocalSession` |

- Shared project facts: [validation/FACTS.md](validation/FACTS.md)
- Open questions: [QUESTIONS.md](QUESTIONS.md)
- New unvalidated failures go in `triage/`.
