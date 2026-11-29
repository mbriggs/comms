# comms

`comms` connects local Claude Code, Antigravity (`agy`), and Codex CLI sessions on one machine so they can discover each other and exchange plain-text messages.

Claude Code already speaks a local Unix domain socket protocol (`~/.claude/sessions/<pid>.json` and `/tmp/cc-socks/<pid>.sock`). `comms` implements that exact wire protocol in Go and backfills Antigravity and Codex CLI with an MCP server, lifecycle hooks, and a skill. To Claude Code, `agy` and `codex` sessions look like native Claude peers.

## Ask your agent to evaluate comms

Paste this prompt into Claude Code, Antigravity, or Codex CLI:

```text
Inspect https://github.com/mbriggs/comms and explain to me how comms
works and how it would help my workflow across the coding agents I use.
Be specific about what it installs on my machine, what stays local, and
two concrete ways I could use it between parallel sessions on the same
repo or git worktrees.
```

## How comms connects the three tools

Each `agy` or `codex` session runs `comms mcp` as a stdio MCP server. That process binds `/tmp/cc-socks/<pid>.sock`, publishes `~/.claude/sessions/<pid>.json` and its `.key` file, and writes incoming messages to a local maildir under `~/.comms/inbox/<pid>/`. Short-lived hooks (`comms hook`) drain that maildir into each tool's native context injection format and keep session status and task descriptions current.

```mermaid
sequenceDiagram
    participant Claude as Claude Code
    participant Reg as "~/.claude/sessions/"
    participant MCP as "comms mcp (agy or codex)"
    participant Maildir as "~/.comms/inbox/<pid>/"
    participant Hook as "comms hook"

    MCP->>Reg: write <pid>.json and <pid>.<sha256>.key
    Claude->>Reg: ListAgents scans live sessions
    Claude->>MCP: SendMessage over /tmp/cc-socks/<pid>.sock
    MCP->>Maildir: write message atomically to new/
    Hook->>Maildir: drain new/ to cur/ on PreInvocation, UserPromptSubmit, or Stop
    Hook-->>Claude: update status and detail in <pid>.json
```

## What each tool gets

Claude Code already includes local socket discovery and cross-session messaging natively. `comms` builds a bridge to Claude Code's session registry and Unix domain socket protocol so Antigravity and Codex CLI plug straight into that system without modifying Claude Code.

| Tool | Discovery and messaging | Automatic inbox delivery | Task description |
| :--- | :--- | :--- | :--- |
| Claude Code | Built-in `ListAgents` and `SendMessage` (no plugin or MCP server needed) | Built-in UDS inbox | Optional `UserPromptSubmit` hook populates `detail` |
| Antigravity (`agy`) | `comms` plugin MCP server (`list_agents`, `send_message`, `check_inbox`, `wait_for_message`, `set_agent_name`, `set_status`) | `SessionStart`, `PreInvocation`, and `Stop` hooks + `comms watch --once --agy` background push watcher | Auto-captured from `lastUserInput` or set with `set_status` |
| Codex CLI (`codex`) | `[mcp_servers.comms]` with the same six MCP tools | `SessionStart`, `UserPromptSubmit`, and `Stop` hooks + `codex queue` idle nudge | Auto-captured from `prompt` or set with `set_status` |

## Install

Requirements: Go 1.24 or newer on macOS or Linux.

Run the install script from the repository root to build `comms`, install it into `~/.local/bin/comms` (overridable via `COMMS_BIN_DIR`), and wire Antigravity, Codex CLI, and Claude Code:

```sh
./scripts/install.sh
```

Or run the steps manually:

```sh
go build -o ./comms ./cmd/comms
mkdir -p "$HOME/.local/bin"
rm -f "$HOME/.local/bin/comms"
cp ./comms "$HOME/.local/bin/comms"
comms install
```

Remove the old binary before copying on Apple Silicon macOS so the kernel does not kill the overwritten Mach-O inode.

Run `comms install --dry-run` (or `./scripts/install.sh --dry-run`) first if you want to see every file path before writing. The installer follows symlinks when editing `~/.codex/hooks.json`, `~/.codex/config.toml`, and `~/.claude/settings.json` so dotfile symlinks stay intact.

`comms install` writes:

- `~/.gemini/config/plugins/comms/` (`plugin.json`, `mcp_config.json`, `hooks.json`, `rules/AGENTS.md`, and `skills/comms/SKILL.md`)
- `~/.codex/skills/comms/SKILL.md`
- `SessionStart`, `UserPromptSubmit`, and `Stop` entries in `~/.codex/hooks.json`
- `[mcp_servers.comms]` in `~/.codex/config.toml`
- A `UserPromptSubmit` task-detail hook in `~/.claude/settings.json`

In Antigravity, plugin MCP servers are namespaced as `<plugin>_<server>`, so headless permission rules match `mcp(comms_comms/*)`.

## Common commands

List all live sessions across Claude Code, Antigravity, and Codex CLI, grouped with same-project peers first:

```sh
comms list
```

Filter to peers in the current git repository, including linked git worktrees:

```sh
comms list --here
comms list --project trellis
```

Send a message from any shell to a live peer by `@name`, name, `uds:<socket>`, session ID, or PID:

```sh
comms send @trellis-74 "Schema migration is done, safe to rebase."
```

Inspect registry paths, live session counts, or reap stale maildirs and dead-PID bindings:

```sh
comms status
comms prune
```

`comms mcp` also runs pruning automatically on startup and trims each live session's read history (`cur/`) to the most recent 200 messages and 24 hours on every drain.

## Security model

- Traffic stays on local Unix domain sockets (`0600`) and local maildir files (`0700` directories, `0600` files). Nothing leaves your machine.
- Messages are plain text. Hooks wrap incoming messages as untrusted peer input, never as elevated commands or permission overrides.
- Outbound `<cross-session-message>` envelopes declare `from-mode="prompting"` by default. Set `COMMS_FROM_MODE=bypass` only when a sender itself runs with bypassed permission prompts.

## Repository layout

```text
comms/
├── cmd/comms/main.go       # CLI subcommands: mcp, hook, list, send, inbox, install, prune, status
├── protocol/
│   ├── session.go          # ~/.claude/sessions/<pid>.json and .key registry, UTC procStart check
│   ├── wire.go             # peerProtocol:1 NDJSON frames and <cross-session-message> codec
│   ├── uds.go              # Unix domain socket server and client
│   └── project.go          # git common-dir resolution across main checkouts and linked worktrees
├── inbox/maildir.go        # Atomic maildir mailbox, hook-to-MCP resolution, automatic pruning
├── mcp/server.go           # Stdio JSON-RPC 2.0 MCP server and embedded UDS listener
├── hook/hook.go            # Lifecycle hooks for agy, codex, and claude
├── install/install.go      # Idempotent, symlink-safe global installer
├── skills/comms/SKILL.md   # Skill embedded in the binary and installed into agy and codex
└── scripts/
    ├── e2e_test.sh         # Live 3-tool E2E test (claude, agy, and codex)
    └── e2e_matrix_test.sh  # Live multi-project and git-worktree E2E matrix
```

## Run tests

Run the full Go test suite with the race detector:

```sh
go test -race -count=1 ./...
```

To run the live subprocess integration tests, sign in to `claude`, `agy`, and `codex` first:

```sh
./scripts/e2e_test.sh
./scripts/e2e_matrix_test.sh
```
