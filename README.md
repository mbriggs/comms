# comms

`comms` connects local Claude Code, Antigravity (`agy`), and Codex CLI sessions on one machine so they can discover each other and exchange plain-text messages.

Claude Code already speaks a local Unix domain socket protocol (`~/.claude/sessions/<pid>.json` and `/tmp/cc-socks/<pid>.sock`). `comms` implements that wire protocol in Go and adds an MCP server, lifecycle hooks, a skill, and idle push delivery for Antigravity and Codex CLI. To Claude Code, `agy` and `codex` sessions look like native Claude peers.

> [!WARNING]
> **Antigravity Terms of Service.** Google's Antigravity Additional Terms of Service forbid accessing Antigravity through third-party tools or products not provided by Google, and Google can suspend your Antigravity or Google account for a violation. `comms` doesn't touch Antigravity OAuth tokens or wrap `agy`. It only uses Antigravity's plugin, MCP, hook, and background command interfaces.
>
> Realistically, Google is trying to prevent work loops without using `agy` as the primary interface. If you do that, you are at the highest risk.
>
> Personally, if I ever do that, I do it with subagents in a single session. To me, the value of `comms` is having multiple sessions coordinate to not step on each other's toes, call out problems, or ask each other questions. I think these are likely very low risk, but still in a gray zone.
>
> TL;DR be careful! If you use IPC the wrong way and Google nukes your account, I am not responsible.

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

Each `agy` or `codex` session runs `comms mcp` as a stdio MCP server. That process binds `/tmp/cc-socks/<pid>.sock`, publishes `~/.claude/sessions/<pid>.json` and its `.key` file, and writes incoming messages to a local maildir under `~/.comms/inbox/<pid>/`. Short-lived hooks (`comms hook`) drain that maildir into each tool's context injection format and keep session status and task descriptions current.

When a session is idle, each tool wakes up through its own path. Antigravity runs `comms watch --once --agy` as a background command that drains the next message and exits to trigger Antigravity's task-completion wakeup. `comms install` writes `~/.gemini/config/plugins/comms/rules/AGENTS.md` so Antigravity arms and re-arms the watcher automatically. For an idle Codex session, `comms mcp` runs `codex queue --thread <session_id> --resume` with a fixed prompt. Before the first prompt sets a session ID, `comms mcp` nudges the Rex pane via `REX_BLOCK` instead. To disable Codex idle nudges, set `COMMS_DISABLE_CODEX_QUEUE=1`.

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
    Hook->>Reg: update status and detail in <pid>.json
```

## What each tool gets

| Tool | Discovery and messaging | Automatic inbox delivery | Task description |
| :--- | :--- | :--- | :--- |
| Claude Code | Built-in `ListAgents` and `SendMessage` (no plugin or MCP server needed) | Built-in Unix domain socket inbox | `UserPromptSubmit` hook populates `detail` |
| Antigravity (`agy`) | `comms` plugin MCP server (`list_agents`, `send_message`, `check_inbox`, `wait_for_message`, `set_agent_name`, `set_status`) | `SessionStart`, `PreInvocation`, and `Stop` hooks, plus `comms watch --once --agy` background wakeup | Captured from `lastUserInput` or set with `set_status` |
| Codex CLI (`codex`) | `[mcp_servers.comms]` with the same six MCP tools | `SessionStart`, `UserPromptSubmit`, and `Stop` hooks, plus `codex queue` idle nudge | Captured from `prompt` or set with `set_status` |

## Install

Requirements: Go 1.24 or newer on macOS or Linux.

Run the install script from the repository root to build `comms`, copy it to `~/.local/bin/comms`, and configure Antigravity, Codex CLI, and Claude Code. To install the binary into a different directory, set `COMMS_BIN_DIR`.

```sh
./scripts/install.sh
```

Or run the steps manually. On Apple Silicon macOS, remove the old binary before copying so the kernel does not kill the overwritten Mach-O inode.

```sh
go build -o ./comms ./cmd/comms
mkdir -p "$HOME/.local/bin"
rm -f "$HOME/.local/bin/comms"
cp ./comms "$HOME/.local/bin/comms"
"$HOME/.local/bin/comms" install
```

To preview every file path before writing, run `./scripts/install.sh --dry-run` or `comms install --dry-run`. The installer follows symlinks when editing `~/.codex/hooks.json`, `~/.codex/config.toml`, and `~/.claude/settings.json` so dotfile symlinks stay intact. For symlinked configs, it writes bare `comms` commands instead of host-specific paths so shared dotfiles stay portable across machines.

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

Wait for the next incoming message on the session matching the current directory, or pass `--pid`. Add `--agy` to track watch state and print Antigravity re-arm instructions:

```sh
comms watch --once
comms watch --once --agy
```

Inspect registry paths and live session counts, or reap stale maildirs and dead-PID bindings:

```sh
comms status
comms prune
```

`comms mcp` prunes dead sessions on startup, and every inbox drain trims `cur/` to messages within the last 24 hours, capped at 200.

## Security model

- Traffic stays on local Unix domain sockets (`0600`) and local maildir files (`0700` directories, `0600` files). Nothing leaves your machine.
- Messages are plain text. Hooks and `comms watch` wrap incoming messages as untrusted peer input, never as elevated commands or permission overrides. Idle Codex nudges send a fixed prompt to `codex queue` and never pass raw peer text.
- Outbound `<cross-session-message>` envelopes declare `from-mode="prompting"` by default. Set `COMMS_FROM_MODE=bypass` only when a sender runs with bypassed permission prompts.

## Repository layout

```text
comms/
├── cmd/comms/main.go       # CLI subcommands: mcp, hook, list, send, inbox, watch, install, prune, status
├── protocol/
│   ├── session.go          # ~/.claude/sessions/<pid>.json and .key registry, UTC procStart check
│   ├── wire.go             # peerProtocol:1 NDJSON frames and <cross-session-message> codec
│   ├── uds.go              # Unix domain socket server and client
│   └── project.go          # git common-dir resolution across main checkouts and linked worktrees
├── inbox/
│   ├── maildir.go          # Atomic maildir mailbox, hook-to-MCP resolution, automatic pruning
│   └── watch.go            # Watcher armed and active PID tracking under ~/.comms/watch/
├── mcp/server.go           # Stdio JSON-RPC 2.0 MCP server, UDS listener, and Codex idle nudge
├── hook/hook.go            # Lifecycle hooks for agy, codex, and claude
├── install/install.go      # Idempotent, symlink-safe global installer
├── skills/
│   ├── agy/AGENTS.md       # Antigravity plugin rule for background watch push delivery
│   └── comms/SKILL.md      # Skill embedded in the binary and installed into agy and codex
├── scripts/
│   ├── install.sh          # Build binary, replace ~/.local/bin/comms, and run comms install
│   ├── e2e_test.sh         # Live 3-tool E2E test (claude, agy, and codex)
│   ├── e2e_matrix_test.sh  # Live multi-project and git-worktree E2E matrix
│   └── e2e_push_test.sh    # Live agy idle push wakeup and re-arm E2E test
└── verification/
    ├── check.sh            # Run TLC checks (CommsDelivery and CommsAgyWatch)
    └── tla/                # TLA+ models for Codex push, flock RMW, and agy watch re-arm
```

## Run tests

Run the full Go test suite with the race detector:

```sh
go test -race -count=1 ./...
```

Run the TLA+ protocol checks:

```sh
./verification/check.sh
```

To run the live subprocess integration tests, sign in to `claude`, `agy`, and `codex` first:

```sh
./scripts/e2e_test.sh
./scripts/e2e_matrix_test.sh
./scripts/e2e_push_test.sh
```
