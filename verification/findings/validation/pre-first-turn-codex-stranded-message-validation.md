# Validation: pre-first-turn-codex-stranded-message

- **Verdict**: `live`
- **Priority**: `p3`
- **Confidence**: `confirmed`

## Dimensions checked

- **reachable**: Confirmed live. Launching interactive `codex` (`v0.172.0`) in a Rex pane starts `comms mcp` immediately with `status: "idle"` and no `harness_session_id` field in `~/.comms/sessions/<pid>.json` until the user submits a first prompt.
- **upstream_guards**: None. The session is immediately discoverable by `comms list` and `ListAgents` and accepts UDS messages.
- **downstream_compensation**: Partial. The next user prompt in that Codex pane triggers `UserPromptSubmit` and drains the stranded message, so no message is permanently lost, only delayed until human input.
- **config**: Default configuration (`COMMS_DISABLE_CODEX_QUEUE` unset).
- **current**: Present at commit `4290f16` (`mcp/server.go:254`).
