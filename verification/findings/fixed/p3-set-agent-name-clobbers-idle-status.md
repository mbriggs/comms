# Unlocked read-modify-write in `toolSetAgentName` can clobber `status="idle"` back to `"busy"`

- **Verdict**: `latent`
- **Priority**: `p3`
- **Confidence**: `medium` (traced through `mcp/server.go:584-601` and `hook/hook.go:248-274`; normal harness turn sequencing serializes `tools/call` before `Stop`)
- **Rule broken**: `DiskStatusMatchesIdle` — when Codex is idle and no rename is mid-flight, `<pid>.json` must report `status: "idle"`.

## Shortest counterexample (6 steps)

1. Codex starts a turn (`UserPromptSubmit` writes `status: "busy"`).
2. `comms hook codex stop` drains empty `new/`.
3. `toolSetAgentName` (`mcp/server.go:586`) reads `<pid>.json` and snapshots `status: "busy"` without a file lock.
4. `Stop` writes `status: "idle"` (`hook/hook.go:228`) and finishes; Codex is now idle.
5. `toolSetAgentName` writes `<pid>.json` (`mcp/server.go:601`) with its stale `status: "busy"`, clobbering `"idle"`.
6. Subsequent inbound messages see `status: "busy"` in `maybeNudgeIdleCodex` and skip `codex queue`.

## Harm and context

Under normal sequential execution, Codex and Antigravity wait for `tools/call` (`set_agent_name`) to return before running `Stop`, so the overlap window is only reachable if a tool call is cancelled/timed out while still writing or if a future concurrent hook runs alongside MCP calls. Wrapping `<pid>.json` read-modify-write in a per-PID `flock` closes the race completely.

## Validation

See [validation/set-agent-name-clobbers-idle-status-validation.md](../validation/set-agent-name-clobbers-idle-status-validation.md).
