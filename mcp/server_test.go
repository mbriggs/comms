package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mbriggs/comms/protocol"
)

func TestMCPStdioAndUDSInboxEndToEnd(t *testing.T) {
	t.Parallel()
	base, err := os.MkdirTemp("/tmp", "comms-mcp-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })

	sessionsDir := filepath.Join(base, "sessions")
	socksDir := filepath.Join(base, "socks")
	commsRoot := filepath.Join(base, "comms")

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()

	srv, err := NewServer(Options{
		Harness:     "agy",
		CWD:         "/tmp/project",
		Name:        "agy-test",
		SessionsDir: sessionsDir,
		SocksDir:    socksDir,
		CommsRoot:   commsRoot,
		In:          inR,
		Out:         outW,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- srv.Run(ctx)
		_ = outW.Close()
	}()

	scanner := bufio.NewScanner(outR)
	call := func(req map[string]any) map[string]any {
		t.Helper()
		b, _ := json.Marshal(req)
		if _, err := inW.Write(append(b, '\n')); err != nil {
			t.Fatal(err)
		}
		if !scanner.Scan() {
			t.Fatalf("unexpected EOF reading response: %v", scanner.Err())
		}
		var resp map[string]any
		if err := json.Unmarshal(scanner.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		return resp
	}

	// 1. Initialize
	initResp := call(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{}})
	if initResp["error"] != nil {
		t.Fatalf("initialize error: %+v", initResp)
	}

	// 2. List tools
	toolsResp := call(map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/list"})
	res := toolsResp["result"].(map[string]any)
	tools := res["tools"].([]any)
	if len(tools) != 6 {
		t.Fatalf("expected 6 tools, got %d", len(tools))
	}

	// 3. Deliver a UDS message directly to the MCP server (simulating Claude Code sending to agy).
	selfRec := srv.Session()
	fromClaude := protocol.SessionRecord{
		SessionID:           "claude-session-1",
		Name:                "claude-main",
		MessagingSocketPath: "/tmp/cc-socks/4242.sock",
	}
	if _, err := protocol.SendUserMessage(ctx, sessionsDir, fromClaude, selfRec, "ping from claude", "next"); err != nil {
		t.Fatalf("SendUserMessage: %v", err)
	}
	time.Sleep(50 * time.Millisecond)

	// 4. Call check_inbox via MCP and verify the message arrived.
	inboxResp := call(map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "check_inbox",
			"arguments": map[string]any{},
		},
	})
	content := inboxResp["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(content, "ping from claude") || !strings.Contains(content, "claude-main") {
		t.Fatalf("unexpected inbox response: %s", content)
	}

	// 5. Close stdin and verify clean shutdown removes session files.
	_ = inW.Close()
	if err := <-done; err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if _, err := os.Stat(selfRec.MessagingSocketPath); !os.IsNotExist(err) {
		t.Fatalf("expected socket to be cleaned up on exit")
	}
}

func TestDiscoveryByProjectWorktreeAndTaskStatus(t *testing.T) {
	t.Parallel()
	base, err := os.MkdirTemp("/tmp", "comms-disc-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })

	// Create two git repos (alpha + linked worktree, and beta).
	initRepo := func(dir, branch string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		runGit := func(args ...string) {
			cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
			cmd.Env = append(os.Environ(),
				"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
				"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com",
			)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		runGit("init", "-b", branch)
		_ = os.WriteFile(filepath.Join(dir, "README.md"), []byte("hi\n"), 0o644)
		runGit("add", "README.md")
		runGit("commit", "-m", "init")
	}

	alphaMain := filepath.Join(base, "alpha")
	alphaWT := filepath.Join(base, "alpha-wt")
	betaMain := filepath.Join(base, "beta")
	initRepo(alphaMain, "main")
	initRepo(betaMain, "main")

	wtCmd := exec.Command("git", "-C", alphaMain, "worktree", "add", "-b", "feat/oauth", alphaWT)
	if out, err := wtCmd.CombinedOutput(); err != nil {
		t.Fatalf("worktree add: %v\n%s", err, out)
	}

	sessionsDir := filepath.Join(base, "sessions")
	socksDir := filepath.Join(base, "socks")
	commsRoot := filepath.Join(base, "comms")

	// Start our MCP server in alphaMain.
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	srv, err := NewServer(Options{
		Harness:     "agy",
		CWD:         alphaMain,
		Name:        "alpha-agy",
		SessionsDir: sessionsDir,
		SocksDir:    socksDir,
		CommsRoot:   commsRoot,
		In:          inR,
		Out:         outW,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- srv.Run(ctx)
		_ = outW.Close()
	}()

	// Register two additional simulated live peers (using our own live PID? No, distinct fake socket files
	// with our PID won't collide if we use ppid + self, or spawn two tiny sleep processes for real live PIDs).
	sleep1 := exec.Command("sleep", "30")
	sleep2 := exec.Command("sleep", "30")
	if err := sleep1.Start(); err != nil {
		t.Fatal(err)
	}
	if err := sleep2.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = sleep1.Process.Kill()
		_ = sleep2.Process.Kill()
		_ = sleep1.Wait()
		_ = sleep2.Wait()
	})

	sock1 := filepath.Join(socksDir, "wt.sock")
	sock2 := filepath.Join(socksDir, "beta.sock")
	_ = os.WriteFile(sock1, nil, 0o600)
	_ = os.WriteFile(sock2, nil, 0o600)

	now := time.Now().UnixMilli()
	if err := protocol.WriteSession(sessionsDir, protocol.SessionRecord{
		PID:                 sleep1.Process.Pid,
		SessionID:           "sess-alpha-wt",
		CWD:                 alphaWT,
		StartedAt:           now - 1000,
		PeerProtocol:        1,
		MessagingSocketPath: sock1,
		Name:                "alpha-codex",
		Status:              "busy",
		Tempo:               "blocked",
		Detail:              "Writing OAuth integration tests",
		Needs:               "OAuth middleware interface",
		Harness:             "codex",
	}); err != nil {
		t.Fatal(err)
	}
	if err := protocol.WriteSession(sessionsDir, protocol.SessionRecord{
		PID:                 sleep2.Process.Pid,
		SessionID:           "sess-beta",
		CWD:                 betaMain,
		StartedAt:           now - 500,
		PeerProtocol:        1,
		MessagingSocketPath: sock2,
		Name:                "beta-claude",
		Status:              "idle",
		Detail:              "Billing refactor",
	}); err != nil {
		t.Fatal(err)
	}

	scanner := bufio.NewScanner(outR)
	callTool := func(id int, name string, args map[string]any) string {
		t.Helper()
		b, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"method":  "tools/call",
			"params":  map[string]any{"name": name, "arguments": args},
		})
		_, _ = inW.Write(append(b, '\n'))
		if !scanner.Scan() {
			t.Fatalf("EOF waiting for tool %s", name)
		}
		var resp map[string]any
		_ = json.Unmarshal(scanner.Bytes(), &resp)
		return resp["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	}

	// 1. Set status on self.
	statusOut := callTool(1, "set_status", map[string]any{
		"detail": "Implementing OAuth middleware",
		"tempo":  "active",
	})
	if !strings.Contains(statusOut, "Implementing OAuth middleware") {
		t.Fatalf("unexpected set_status output: %s", statusOut)
	}

	// 2. list_agents(project="current") must return alpha-agy + alpha-codex (across worktree), NOT beta-claude.
	curJSON := callTool(2, "list_agents", map[string]any{"project": "current"})
	var curPeers []map[string]any
	if err := json.Unmarshal([]byte(curJSON), &curPeers); err != nil {
		t.Fatalf("unmarshal curPeers: %v (%s)", err, curJSON)
	}
	if len(curPeers) != 2 {
		t.Fatalf("expected 2 peers in current project, got %d: %s", len(curPeers), curJSON)
	}
	if strings.Contains(curJSON, "beta-claude") {
		t.Fatalf("beta-claude should be excluded from project=current: %s", curJSON)
	}
	if !strings.Contains(curJSON, "Writing OAuth integration tests") || !strings.Contains(curJSON, "OAuth middleware interface") {
		t.Fatalf("expected task detail/needs in discovery output: %s", curJSON)
	}
	if !strings.Contains(curJSON, "feat/oauth") {
		t.Fatalf("expected worktree branch feat/oauth in discovery output: %s", curJSON)
	}

	// 3. list_agents(project="beta") must return only beta-claude.
	betaJSON := callTool(3, "list_agents", map[string]any{"project": "beta"})
	var betaPeers []map[string]any
	_ = json.Unmarshal([]byte(betaJSON), &betaPeers)
	if len(betaPeers) != 1 || betaPeers[0]["name"] != "beta-claude" {
		t.Fatalf("expected only beta-claude for project=beta, got: %s", betaJSON)
	}

	// 4. list_agents() (all) must sort same_project peers before beta-claude.
	allJSON := callTool(4, "list_agents", map[string]any{})
	var allPeers []map[string]any
	_ = json.Unmarshal([]byte(allJSON), &allPeers)
	if len(allPeers) != 3 {
		t.Fatalf("expected 3 total peers, got %d", len(allPeers))
	}
	if allPeers[2]["name"] != "beta-claude" {
		t.Fatalf("expected other-project peer beta-claude sorted last, got order: %v, %v, %v",
			allPeers[0]["name"], allPeers[1]["name"], allPeers[2]["name"])
	}

	_ = inW.Close()
	<-done
}

func TestCodexIdlePushInvokesCodexQueue(t *testing.T) {
	t.Parallel()
	base, err := os.MkdirTemp("/tmp", "comms-codex-push-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })

	sessionsDir := filepath.Join(base, "sessions")
	socksDir := filepath.Join(base, "socks")
	commsRoot := filepath.Join(base, "comms")

	type nudgeCall struct {
		threadID string
		message  string
	}
	nudges := make(chan nudgeCall, 2)

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	t.Cleanup(func() {
		_ = inW.Close()
		_ = outR.Close()
	})

	srv, err := NewServer(Options{
		Harness:     "codex",
		CWD:         "/tmp/project",
		Name:        "codex-test",
		SessionsDir: sessionsDir,
		SocksDir:    socksDir,
		CommsRoot:   commsRoot,
		In:          inR,
		Out:         outW,
		CodexQueueFn: func(_ context.Context, threadID, message string) error {
			nudges <- nudgeCall{threadID: threadID, message: message}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	t.Cleanup(srv.Cleanup)

	pid := srv.Session().PID
	if err := srv.store.SetHarnessSessionID(pid, "codex-thread-abc"); err != nil {
		t.Fatal(err)
	}

	// 1. When busy, inbound message must NOT call codex queue.
	rec := srv.Session()
	rec.Status = "busy"
	if err := protocol.WriteSession(sessionsDir, rec); err != nil {
		t.Fatal(err)
	}
	srv.handleInboundUser(protocol.UserFrame{
		From:    "uds:/tmp/cc-socks/1.sock",
		Message: protocol.MessageContent{Content: "hello while busy"},
	})
	select {
	case got := <-nudges:
		t.Fatalf("unexpected nudge while busy: %+v", got)
	case <-time.After(100 * time.Millisecond):
	}

	// 2. When idle, inbound message triggers codex queue with safe nudge (not raw body).
	rec.Status = "idle"
	if err := protocol.WriteSession(sessionsDir, rec); err != nil {
		t.Fatal(err)
	}
	srv.handleInboundUser(protocol.UserFrame{
		From:    "uds:/tmp/cc-socks/1.sock",
		Message: protocol.MessageContent{Content: "secret untrusted peer payload"},
	})
	select {
	case got := <-nudges:
		if got.threadID != "codex-thread-abc" {
			t.Fatalf("threadID = %q, want codex-thread-abc", got.threadID)
		}
		if strings.Contains(got.message, "secret untrusted peer payload") {
			t.Fatalf("nudge must not contain raw peer payload: %q", got.message)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for codex queue nudge")
	}

	// 3. Verify set_agent_name refreshes hook-managed fields (Status/Detail) from disk.
	rec.Status = "busy"
	rec.Detail = "active hook detail"
	if err := protocol.WriteSession(sessionsDir, rec); err != nil {
		t.Fatal(err)
	}
	if msg, isErr := srv.toolSetAgentName(json.RawMessage(`{"name":"codex-renamed"}`)); isErr {
		t.Fatalf("toolSetAgentName failed: %s", msg)
	}
	afterRename, err := protocol.ReadSession(sessionsDir, pid)
	if err != nil {
		t.Fatal(err)
	}
	if afterRename.Name != "codex-renamed" || afterRename.Status != "busy" || afterRename.Detail != "active hook detail" {
		t.Fatalf("set_agent_name clobbered disk fields: %+v", afterRename)
	}
}

func TestCodexQueueErrorClearsDebounce(t *testing.T) {
	t.Parallel()
	base, err := os.MkdirTemp("/tmp", "comms-codex-retry-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })

	var calls atomic.Int32
	doneSecond := make(chan struct{}, 1)
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	t.Cleanup(func() {
		_ = inW.Close()
		_ = outR.Close()
	})

	srv, err := NewServer(Options{
		Harness:     "codex",
		CWD:         "/tmp/project",
		Name:        "codex-retry",
		SessionsDir: filepath.Join(base, "sessions"),
		SocksDir:    filepath.Join(base, "socks"),
		CommsRoot:   filepath.Join(base, "comms"),
		In:          inR,
		Out:         outW,
		CodexQueueFn: func(_ context.Context, _, _ string) error {
			n := calls.Add(1)
			if n == 1 {
				return errors.New("transient daemon error")
			}
			doneSecond <- struct{}{}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Cleanup)

	pid := srv.Session().PID
	if err := srv.store.SetHarnessSessionID(pid, "codex-thread-retry"); err != nil {
		t.Fatal(err)
	}

	// First nudge fails; debounce should clear so a second message 50ms later retries immediately.
	srv.handleInboundUser(protocol.UserFrame{
		From:    "uds:/tmp/cc-socks/1.sock",
		Message: protocol.MessageContent{Content: "first"},
	})
	deadline := time.Now().Add(2 * time.Second)
	for calls.Load() < 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	// Allow goroutine to release nudgeInFlight and clear lastNudge.
	time.Sleep(50 * time.Millisecond)

	srv.handleInboundUser(protocol.UserFrame{
		From:    "uds:/tmp/cc-socks/1.sock",
		Message: protocol.MessageContent{Content: "second"},
	})
	select {
	case <-doneSecond:
	case <-time.After(2 * time.Second):
		t.Fatalf("second nudge was suppressed after transient failure (calls=%d)", calls.Load())
	}
}

func TestCodexPreFirstTurnRexFallback(t *testing.T) {
	t.Setenv("REX_BLOCK", "block:pre-turn-test")
	base, err := os.MkdirTemp("/tmp", "comms-codex-rex-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })

	rexCh := make(chan string, 1)
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	t.Cleanup(func() {
		_ = inW.Close()
		_ = outR.Close()
	})

	srv, err := NewServer(Options{
		Harness:     "codex",
		CWD:         "/tmp/project",
		Name:        "codex-fresh",
		SessionsDir: filepath.Join(base, "sessions"),
		SocksDir:    filepath.Join(base, "socks"),
		CommsRoot:   filepath.Join(base, "comms"),
		In:          inR,
		Out:         outW,
		RexNudgeFn: func(_ context.Context, blockID, message string) error {
			rexCh <- blockID + "|" + message
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Cleanup)

	// Fresh Codex TUI: status="idle", HarnessSessionID="" -> falls back to RexNudgeFn.
	srv.handleInboundUser(protocol.UserFrame{
		From:    "uds:/tmp/cc-socks/1.sock",
		Message: protocol.MessageContent{Content: "wake up fresh codex"},
	})
	select {
	case got := <-rexCh:
		if !strings.HasPrefix(got, "block:pre-turn-test|") || strings.Contains(got, "wake up fresh codex") {
			t.Fatalf("unexpected rex nudge: %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for pre-first-turn Rex nudge")
	}
}
