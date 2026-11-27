package hook

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mbriggs-jane/comms/inbox"
	"github.com/mbriggs-jane/comms/protocol"
)

func TestAgyAndCodexHooksDeliverInbox(t *testing.T) {
	t.Parallel()
	sessionsDir := t.TempDir()
	commsRoot := t.TempDir()
	store, err := inbox.Open(commsRoot)
	if err != nil {
		t.Fatal(err)
	}
	pid := os.Getpid()

	// Seed a live agy session + session record + 1 unread message.
	if err := store.RegisterLocalSession(inbox.LocalSession{
		MCPPID:    pid,
		Harness:   "agy",
		CWD:       "/repo/app",
		Name:      "app-01",
		StartedAt: time.Now().UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := protocol.WriteSession(sessionsDir, protocol.SessionRecord{
		PID:                 pid,
		SessionID:           "s1",
		CWD:                 "/repo/app",
		Name:                "app-01",
		Status:              "idle",
		MessagingSocketPath: "/tmp/cc-socks/test.sock",
		PeerProtocol:        1,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Deliver(pid, inbox.Message{From: "uds:/tmp/cc-socks/1.sock", FromName: "claude-1", Body: "migration ready"}); err != nil {
		t.Fatal(err)
	}

	cfg := Config{SessionsDir: sessionsDir, CommsRoot: commsRoot, CallerPID: 0}

	// Agy PreInvocation drains message into injectSteps and sets status=busy.
	var agyOut bytes.Buffer
	err = Run("agy", "pre-invocation", strings.NewReader(`{"conversationId":"c1","cwd":"/repo/app"}`), &agyOut, cfg)
	if err != nil {
		t.Fatalf("agy pre-invocation: %v", err)
	}
	if !strings.Contains(agyOut.String(), "migration ready") || !strings.Contains(agyOut.String(), "injectSteps") {
		t.Fatalf("unexpected agy output: %s", agyOut.String())
	}
	rec, _ := protocol.ReadSession(sessionsDir, pid)
	if rec.Status != "busy" {
		t.Fatalf("status = %q, want busy", rec.Status)
	}

	// Agy Stop with empty inbox sets status=idle and returns {}.
	var stopOut bytes.Buffer
	if err := Run("agy", "stop", strings.NewReader(`{"conversationId":"c1","cwd":"/repo/app"}`), &stopOut, cfg); err != nil {
		t.Fatalf("agy stop: %v", err)
	}
	rec, _ = protocol.ReadSession(sessionsDir, pid)
	if rec.Status != "idle" {
		t.Fatalf("status after stop = %q, want idle", rec.Status)
	}

	// Codex Stop with unread message blocks stop; with empty inbox returns {"continue": true}.
	if err := store.RegisterLocalSession(inbox.LocalSession{
		MCPPID:    pid,
		Harness:   "codex",
		CWD:       "/repo/app",
		Name:      "app-02",
		StartedAt: time.Now().UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	_ = store.Deliver(pid, inbox.Message{From: "uds:/tmp/cc-socks/2.sock", FromName: "agy-1", Body: "check tests"})

	var codexStop bytes.Buffer
	if err := Run("codex", "stop", strings.NewReader(`{"session_id":"cx1","cwd":"/repo/app"}`), &codexStop, cfg); err != nil {
		t.Fatalf("codex stop: %v", err)
	}
	var resp map[string]any
	if err := json.Unmarshal(codexStop.Bytes(), &resp); err != nil {
		t.Fatalf("invalid json: %v (%s)", err, codexStop.String())
	}
	if resp["decision"] != "block" || !strings.Contains(resp["reason"].(string), "check tests") {
		t.Fatalf("unexpected codex stop block: %+v", resp)
	}

	var codexStopEmpty bytes.Buffer
	if err := Run("codex", "stop", strings.NewReader(`{"session_id":"cx1","cwd":"/repo/app"}`), &codexStopEmpty, cfg); err != nil {
		t.Fatalf("codex stop empty: %v", err)
	}
	resp = nil
	if err := json.Unmarshal(codexStopEmpty.Bytes(), &resp); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if resp["continue"] != true {
		t.Fatalf("expected continue=true, got %+v", resp)
	}
}

func TestAgyHookSyncsWorkspaceCWDAndPromptDetail(t *testing.T) {
	t.Parallel()
	sessionsDir := t.TempDir()
	commsRoot := t.TempDir()
	store, err := inbox.Open(commsRoot)
	if err != nil {
		t.Fatal(err)
	}
	pid := os.Getpid()

	// Simulate agy plugin spawning MCP in plugin dir instead of workspace dir.
	pluginDir := "/Users/test/.gemini/config/plugins/comms"
	workspaceDir := "/Users/test/src/myproj"
	_ = store.RegisterLocalSession(inbox.LocalSession{
		MCPPID:    pid,
		Harness:   "agy",
		CWD:       pluginDir,
		Name:      "comms-01",
		StartedAt: time.Now().UnixMilli(),
	})
	_ = protocol.WriteSession(sessionsDir, protocol.SessionRecord{
		PID:                 pid,
		SessionID:           "s-sync",
		CWD:                 pluginDir,
		Name:                "comms-01",
		NameSource:          "derived",
		Status:              "idle",
		MessagingSocketPath: "/tmp/cc-socks/sync.sock",
		PeerProtocol:        1,
	})
	_ = store.BindConversation("conv-sync", pid)

	cfg := Config{SessionsDir: sessionsDir, CommsRoot: commsRoot}
	var out bytes.Buffer
	err = Run("agy", "pre-invocation",
		strings.NewReader(`{"conversationId":"conv-sync","cwd":"`+workspaceDir+`","lastUserInput":"Fix race condition in auth cache"}`),
		&out, cfg)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	rec, err := protocol.ReadSession(sessionsDir, pid)
	if err != nil {
		t.Fatal(err)
	}
	if rec.CWD != workspaceDir {
		t.Fatalf("CWD = %q, want %q", rec.CWD, workspaceDir)
	}
	if !strings.HasPrefix(rec.Name, "myproj-") {
		t.Fatalf("Name = %q, want re-derived 'myproj-*'", rec.Name)
	}
	if rec.Detail != "Fix race condition in auth cache" || rec.DetailSource != "prompt" {
		t.Fatalf("Detail=%q DetailSource=%q, want prompt summary + 'prompt'", rec.Detail, rec.DetailSource)
	}

	// Turn 2 with a new prompt refreshes prompt-derived detail.
	out.Reset()
	_ = Run("agy", "pre-invocation",
		strings.NewReader(`{"conversationId":"conv-sync","cwd":"`+workspaceDir+`","lastUserInput":"Add unit tests for auth cache"}`),
		&out, cfg)
	rec, _ = protocol.ReadSession(sessionsDir, pid)
	if rec.Detail != "Add unit tests for auth cache" {
		t.Fatalf("turn-2 Detail = %q, want refreshed prompt", rec.Detail)
	}

	// Explicit detail set via set_status is preserved across subsequent prompts.
	rec.Detail = "Owning OAuth middleware"
	rec.DetailSource = "explicit"
	_ = protocol.WriteSession(sessionsDir, rec)
	out.Reset()
	_ = Run("agy", "pre-invocation",
		strings.NewReader(`{"conversationId":"conv-sync","cwd":"`+workspaceDir+`","lastUserInput":"quick check"}`),
		&out, cfg)
	rec, _ = protocol.ReadSession(sessionsDir, pid)
	if rec.Detail != "Owning OAuth middleware" {
		t.Fatalf("explicit Detail was overwritten: %q", rec.Detail)
	}
}

func TestClaudeHookPopulatesTaskDetail(t *testing.T) {
	t.Parallel()
	sessionsDir := t.TempDir()
	sockPath := t.TempDir() + "/claude.sock"
	_ = os.WriteFile(sockPath, nil, 0o600)

	pid := os.Getpid()
	if err := protocol.WriteSession(sessionsDir, protocol.SessionRecord{
		PID:                 pid,
		SessionID:           "claude-sess-42",
		CWD:                 "/repo/api",
		Name:                "api-42",
		Status:              "busy",
		MessagingSocketPath: sockPath,
		PeerProtocol:        1,
	}); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	err := Run("claude", "user-prompt-submit",
		strings.NewReader(`{"session_id":"claude-sess-42","cwd":"/repo/api","prompt":"Add rate limiting to login endpoint"}`),
		&out, Config{SessionsDir: sessionsDir, CommsRoot: t.TempDir()})
	if err != nil {
		t.Fatalf("Run claude hook: %v", err)
	}

	rec, err := protocol.ReadSession(sessionsDir, pid)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Detail != "Add rate limiting to login endpoint" || rec.Tempo != "active" {
		t.Fatalf("got Detail=%q Tempo=%q, want prompt summary + active", rec.Detail, rec.Tempo)
	}
}
