# Comms Verification Facts

Project facts shared across findings validation for `github.com/mbriggs/comms` (at commit `4290f16`):

- **Runtime boundary**: Local single-machine Unix domain sockets (`/tmp/cc-socks/<pid>.sock`, mode `0600`) and local maildir files (`~/.comms/inbox/<pid>/{tmp,new,cur}`, `0700`/`0600`). No remote network or database.
- **Process model**: Each `agy` or `codex` session spawns one long-lived `comms mcp` stdio process; each lifecycle event spawns a short-lived `comms hook` subprocess.
- **Codex hook sequencing**: Interactive `codex` CLI (`0.172.0`) starts `comms mcp` on TUI open (`Status: "idle"`), but does not run `SessionStart` / `UserPromptSubmit` (which populate `LocalSession.HarnessSessionID`) until the first prompt is submitted. During a turn, `tools/call` completes synchronously before `Stop` fires under normal execution.
- **Env vars**:
  - `COMMS_DISABLE_CODEX_QUEUE=1`: disables `codex queue` idle nudges (default: enabled).
  - `COMMS_FROM_MODE=bypass`: sets `from-mode="bypass"` on outbound `<cross-session-message>` envelopes (default: `"prompting"`).
  - `COMMS_HOME`, `COMMS_CLAUDE_SESSIONS_DIR`, `COMMS_SOCKS_DIR`: override local state paths (used by tests; replays should always use `t.TempDir()` / temp directories, never `~/.comms` or `~/.claude/sessions`).
- **Replay tests**: Standard Go tests (`go test -race -count=1 ./mcp ./hook ./inbox`) using `t.TempDir()`.
