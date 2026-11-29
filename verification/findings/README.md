# Comms Verification Findings

| Status | Priority | Finding | Notes |
| :--- | :--- | :--- | :--- |
| `latent` | `p4` | [`agy` `Stop` hook `continuationActive` bound can let an armed session go idle unwatched](latent/p4-agy-stop-continuation-can-skip-rearm.md) | Trade-off against infinite `Stop` loops (`RearmBoundedPerTurn` holds) |
| `fixed` | `p3` | [Pre-first-turn idle Codex TUI strands inbound peer messages](fixed/p3-pre-first-turn-codex-stranded-message.md) | Fixed in `1f2b98a` via Rex pane fallback nudge |
| `fixed` | `p3` | [Unlocked read-modify-write in `toolSetAgentName` can clobber `status="idle"` back to `"busy"`](fixed/p3-set-agent-name-clobbers-idle-status.md) | Fixed in `1f2b98a` via `syscall.Flock` in `UpdateSession` / `UpdateLocalSession` |

- Shared project facts: [validation/FACTS.md](validation/FACTS.md)
- Open questions: [QUESTIONS.md](QUESTIONS.md)
- New unvalidated failures go in `triage/`.
