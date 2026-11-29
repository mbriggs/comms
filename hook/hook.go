package hook

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/mbriggs/comms/inbox"
	"github.com/mbriggs/comms/protocol"
)

// Config allows overriding paths and caller PID for tests.
type Config struct {
	SessionsDir string
	CommsRoot   string
	CallerPID   int
}

// Run executes a harness lifecycle hook, reading JSON from in and writing valid hook JSON to out.
func Run(harness, event string, in io.Reader, out io.Writer, cfg Config) error {
	if cfg.SessionsDir == "" {
		dir, err := protocol.DefaultSessionsDir()
		if err != nil {
			return writeEmpty(out, harness, event)
		}
		cfg.SessionsDir = dir
	}
	if cfg.CallerPID == 0 {
		cfg.CallerPID = os.Getpid()
	}

	raw, _ := io.ReadAll(in)
	store, err := inbox.Open(cfg.CommsRoot)
	if err != nil {
		return writeEmpty(out, harness, event)
	}

	switch strings.ToLower(harness) {
	case "agy":
		return runAgy(event, raw, out, store, cfg)
	case "codex":
		return runCodex(event, raw, out, store, cfg)
	case "claude":
		return runClaude(event, raw, out, cfg)
	default:
		return fmt.Errorf("unsupported harness %q (expected agy, codex, or claude)", harness)
	}
}

type claudePayload struct {
	SessionID string `json:"session_id"`
	CWD       string `json:"cwd"`
	Prompt    string `json:"prompt"`
}

func runClaude(event string, raw []byte, out io.Writer, cfg Config) error {
	var p claudePayload
	_ = json.Unmarshal(raw, &p)

	rec, ok := findClaudeSession(cfg.SessionsDir, os.Getenv("CLAUDE_CODE_MESSAGING_SOCKET"), p.SessionID)
	if !ok {
		return writeJSON(out, map[string]any{})
	}

	switch normalizeEvent(event) {
	case "user-prompt-submit":
		if summary := summarizePrompt(p.Prompt); summary != "" {
			_, _ = protocol.UpdateSession(cfg.SessionsDir, rec.PID, func(r *protocol.SessionRecord) {
				if r.DetailSource != "explicit" {
					r.Detail = summary
					r.DetailSource = "prompt"
					r.Tempo = "active"
					r.UpdatedAt = time.Now().UnixMilli()
				}
			})
		}
	case "stop":
		_, _ = protocol.UpdateSession(cfg.SessionsDir, rec.PID, func(r *protocol.SessionRecord) {
			if r.Tempo != "blocked" && r.Tempo != "idle" {
				r.Tempo = "idle"
				r.UpdatedAt = time.Now().UnixMilli()
			}
		})
	}
	return writeJSON(out, map[string]any{})
}

func findClaudeSession(sessionsDir, sockPath, sessionID string) (protocol.SessionRecord, bool) {
	live, err := protocol.ListLiveSessions(sessionsDir)
	if err != nil {
		return protocol.SessionRecord{}, false
	}
	for _, s := range live {
		if sockPath != "" && s.MessagingSocketPath == sockPath {
			return s, true
		}
		if sessionID != "" && s.SessionID == sessionID {
			return s, true
		}
	}
	return protocol.SessionRecord{}, false
}

type agyPayload struct {
	ConversationID     string `json:"conversationId"`
	CWD                string `json:"cwd"`
	LastUserInput      string `json:"lastUserInput"`
	ContinuationActive bool   `json:"continuationActive"`
	TerminationReason  string `json:"terminationReason"`
}

func runAgy(event string, raw []byte, out io.Writer, store *inbox.Store, cfg Config) error {
	var p agyPayload
	_ = json.Unmarshal(raw, &p)

	mcpPID, err := store.ResolveMCPPID("agy", p.ConversationID, p.CWD, cfg.CallerPID)
	if err != nil {
		return writeJSON(out, map[string]any{})
	}

	switch normalizeEvent(event) {
	case "session-start":
		_ = store.BindConversation(p.ConversationID, mcpPID)
		syncWorkspaceCWD(cfg.SessionsDir, store, mcpPID, "agy", p.CWD)
		return writeJSON(out, map[string]any{})

	case "pre-invocation":
		syncWorkspaceCWD(cfg.SessionsDir, store, mcpPID, "agy", p.CWD)
		updateSessionActivity(cfg.SessionsDir, mcpPID, "busy", "active", p.LastUserInput)
		msgs, _ := store.Drain(mcpPID)
		if len(msgs) == 0 {
			return writeJSON(out, map[string]any{})
		}
		return writeJSON(out, map[string]any{
			"injectSteps": []map[string]any{
				{
					"systemMessage": map[string]any{
						"systemMessage": inbox.FormatMessages(msgs),
					},
				},
			},
		})

	case "stop":
		// Do not hijack cancellations or errors.
		if p.TerminationReason == "USER_CANCELED" || p.TerminationReason == "ERROR" {
			updateSessionActivity(cfg.SessionsDir, mcpPID, "idle", "idle", "")
			return writeJSON(out, map[string]any{})
		}
		msgs, _ := store.Drain(mcpPID)
		if len(msgs) > 0 {
			return writeJSON(out, map[string]any{
				"decision": "continue",
				"reason":   inbox.FormatMessages(msgs),
			})
		}
		// Safety net: if this session previously armed `comms watch --once --agy`
		// and no watcher is currently alive, ask the agent once to re-arm it.
		if !p.ContinuationActive && (p.TerminationReason == "" || p.TerminationReason == "NO_TOOL_CALL") {
			if armed, active := store.WatchState(mcpPID); armed && !active {
				return writeJSON(out, map[string]any{
					"decision": "continue",
					"reason":   "[comms] Your inbox watcher is not running. Re-arm it by running `comms watch --once --agy` in the background (WaitMsBeforeAsync: 500, IsDaemon: false), then finish your turn.",
				})
			}
		}
		updateSessionActivity(cfg.SessionsDir, mcpPID, "idle", "idle", "")
		return writeJSON(out, map[string]any{})

	default:
		return writeJSON(out, map[string]any{})
	}
}

type codexPayload struct {
	SessionID string `json:"session_id"`
	CWD       string `json:"cwd"`
	Prompt    string `json:"prompt"`
}

func runCodex(event string, raw []byte, out io.Writer, store *inbox.Store, cfg Config) error {
	var p codexPayload
	_ = json.Unmarshal(raw, &p)

	mcpPID, err := store.ResolveMCPPID("codex", p.SessionID, p.CWD, cfg.CallerPID)
	if err != nil {
		return writeEmpty(out, "codex", event)
	}

	switch normalizeEvent(event) {
	case "session-start":
		_ = store.BindConversation(p.SessionID, mcpPID)
		_ = store.SetHarnessSessionID(mcpPID, p.SessionID)
		syncWorkspaceCWD(cfg.SessionsDir, store, mcpPID, "codex", p.CWD)
		return writeJSON(out, map[string]any{})

	case "user-prompt-submit", "pre-tool-use":
		_ = store.SetHarnessSessionID(mcpPID, p.SessionID)
		syncWorkspaceCWD(cfg.SessionsDir, store, mcpPID, "codex", p.CWD)
		updateSessionActivity(cfg.SessionsDir, mcpPID, "busy", "active", p.Prompt)
		msgs, _ := store.Drain(mcpPID)
		if len(msgs) == 0 {
			return writeJSON(out, map[string]any{})
		}
		formatted := inbox.FormatMessages(msgs)
		hookEventName := "UserPromptSubmit"
		if normalizeEvent(event) == "pre-tool-use" {
			hookEventName = "PreToolUse"
		}
		return writeJSON(out, map[string]any{
			"hookSpecificOutput": map[string]any{
				"hookEventName":     hookEventName,
				"additionalContext": formatted,
			},
			"systemMessage": fmt.Sprintf("[comms] Delivered %d peer message(s)", len(msgs)),
		})

	case "stop":
		msgs, _ := store.Drain(mcpPID)
		if len(msgs) > 0 {
			return writeJSON(out, map[string]any{
				"decision": "block",
				"reason":   inbox.FormatMessages(msgs),
			})
		}
		updateSessionActivity(cfg.SessionsDir, mcpPID, "idle", "idle", "")
		// Dekker double-check: if a message arrived before status="idle" hit disk,
		// comms mcp saw status="busy" and skipped codex queue; catch it here.
		if msgs, _ = store.Drain(mcpPID); len(msgs) > 0 {
			updateSessionActivity(cfg.SessionsDir, mcpPID, "busy", "active", "")
			return writeJSON(out, map[string]any{
				"decision": "block",
				"reason":   inbox.FormatMessages(msgs),
			})
		}
		return writeJSON(out, map[string]any{
			"continue": true,
		})

	default:
		return writeJSON(out, map[string]any{})
	}
}

// syncWorkspaceCWD fixes the CWD when a harness (like agy plugins) spawns the MCP server in the plugin directory.
func syncWorkspaceCWD(sessionsDir string, store *inbox.Store, mcpPID int, harness, cwd string) {
	if cwd == "" {
		return
	}
	var newName string
	var updated bool
	_, err := protocol.UpdateSession(sessionsDir, mcpPID, func(rec *protocol.SessionRecord) {
		if rec.CWD == cwd {
			return
		}
		rec.CWD = cwd
		if rec.NameSource == "derived" {
			rec.Name = protocol.DeriveName(cwd, harness)
			rec.NameSince = time.Now().UnixMilli()
		}
		rec.UpdatedAt = time.Now().UnixMilli()
		newName = rec.Name
		updated = true
	})
	if err != nil || !updated {
		return
	}

	// Keep local session metadata in sync too.
	_ = store.UpdateLocalSession(mcpPID, func(ls *inbox.LocalSession) {
		ls.CWD = cwd
		ls.Name = newName
	})
}

func updateSessionActivity(sessionsDir string, mcpPID int, status, tempo, prompt string) {
	summary := summarizePrompt(prompt)
	now := time.Now().UnixMilli()
	_, _ = protocol.UpdateSession(sessionsDir, mcpPID, func(rec *protocol.SessionRecord) {
		changed := false
		if rec.Status != status {
			rec.Status = status
			rec.StatusUpdatedAt = now
			changed = true
		}
		if tempo != "" && rec.Tempo != "blocked" && rec.Tempo != tempo {
			rec.Tempo = tempo
			changed = true
		}
		if summary != "" && rec.DetailSource != "explicit" && rec.Detail != summary {
			rec.Detail = summary
			rec.DetailSource = "prompt"
			changed = true
		}
		if changed {
			rec.UpdatedAt = now
		}
	})
}

func summarizePrompt(prompt string) string {
	s := strings.Join(strings.Fields(strings.TrimSpace(prompt)), " ")
	if s == "" {
		return ""
	}
	const maxLen = 120
	if len(s) > maxLen {
		return s[:maxLen-1] + "…"
	}
	return s
}

func normalizeEvent(e string) string {
	e = strings.ToLower(strings.TrimSpace(e))
	e = strings.ReplaceAll(e, "_", "-")
	switch e {
	case "sessionstart", "session-start":
		return "session-start"
	case "preinvocation", "pre-invocation":
		return "pre-invocation"
	case "userpromptsubmit", "user-prompt-submit":
		return "user-prompt-submit"
	case "pretooluse", "pre-tool-use":
		return "pre-tool-use"
	case "stop":
		return "stop"
	default:
		return e
	}
}

func writeEmpty(out io.Writer, harness, event string) error {
	if strings.EqualFold(harness, "codex") && normalizeEvent(event) == "stop" {
		return writeJSON(out, map[string]any{"continue": true})
	}
	return writeJSON(out, map[string]any{})
}

func writeJSON(out io.Writer, v any) error {
	enc := json.NewEncoder(out)
	return enc.Encode(v)
}
