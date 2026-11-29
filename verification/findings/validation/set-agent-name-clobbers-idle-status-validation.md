# Validation: set-agent-name-clobbers-idle-status

- **Verdict**: `latent`
- **Priority**: `p3`
- **Confidence**: `medium`

## Dimensions checked

- **reachable**: The unlocked RMW window in `mcp/server.go:584-601` vs `hook/hook.go:248-274` is real in code, but in normal turns `codex` and `agy` await `tools/call` completion before firing `Stop`. Reachable only on mid-call timeout/cancellation or concurrent hook execution.
- **upstream_guards**: Harness turn loop serializes MCP tool responses before `Stop` in the common path, which demotes the verdict from `live` to `latent`.
- **downstream_compensation**: The next turn's `Stop` hook resets `status: "idle"`, but until then idle push is suppressed.
- **current**: Present at commit `4290f16`.
