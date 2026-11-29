package protocol

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestResolveProjectUnifiesGitWorktrees(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	repo := filepath.Join(base, "myrepo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
	}
	runGit(repo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(repo, "add", "README.md")
	runGit(repo, "commit", "-m", "init")

	wt := filepath.Join(base, "wt-feature")
	runGit(repo, "worktree", "add", "-b", "feat/x", wt)

	mainProj := ResolveProject(repo)
	wtProj := ResolveProject(wt)

	if mainProj.Name != "myrepo" || wtProj.Name != "myrepo" {
		t.Fatalf("project names = (%q, %q), want both 'myrepo'", mainProj.Name, wtProj.Name)
	}
	if mainProj.Root != wtProj.Root {
		t.Fatalf("project roots differ: main=%q wt=%q", mainProj.Root, wtProj.Root)
	}
	if mainProj.Branch != "main" || wtProj.Branch != "feat/x" {
		t.Fatalf("branches = (%q, %q), want (main, feat/x)", mainProj.Branch, wtProj.Branch)
	}
	if mainProj.IsWorktree || !wtProj.IsWorktree {
		t.Fatalf("IsWorktree = (%v, %v), want (false, true)", mainProj.IsWorktree, wtProj.IsWorktree)
	}
}

func TestKeyFileNameMatchesClaudeCode(t *testing.T) {
	t.Parallel()
	got := KeyFileName(15272, "/tmp/cc-socks/15272.sock")
	want := "15272.b9ee4b00286f66d4510a90c6b46746f4db7ca70be99049c3191a9752cca9b576.key"
	if got != want {
		t.Fatalf("KeyFileName = %q, want %q", got, want)
	}
}

func TestCrossSessionMessageRoundTrip(t *testing.T) {
	t.Parallel()
	wrapped := WrapCrossSessionMessage("uds:/tmp/cc-socks/123.sock", "sess-1", "comms-a4", "prompting", "line 1\nline 2")
	meta := UnwrapCrossSessionMessage(wrapped)
	if !meta.Wrapped {
		t.Fatal("expected Wrapped=true")
	}
	if meta.From != "uds:/tmp/cc-socks/123.sock" || meta.FromSession != "sess-1" || meta.FromName != "comms-a4" || meta.FromMode != "prompting" {
		t.Fatalf("unexpected meta: %+v", meta)
	}
	if meta.Body != "line 1\nline 2" {
		t.Fatalf("Body = %q, want %q", meta.Body, "line 1\nline 2")
	}

	plain := UnwrapCrossSessionMessage("just plain text")
	if plain.Wrapped || plain.Body != "just plain text" {
		t.Fatalf("unexpected plain unwrap: %+v", plain)
	}
}

func FuzzUnwrapCrossSessionMessage(f *testing.F) {
	f.Add("hello")
	f.Add("<cross-session-message from=\"uds:/tmp/a.sock\" from-name=\"foo\">\nhi\n</cross-session-message>")
	f.Add("<cross-session-message>\n\n</cross-session-message>")
	f.Fuzz(func(t *testing.T, input string) {
		meta := UnwrapCrossSessionMessage(input)
		if !meta.Wrapped && meta.Body != input {
			t.Fatalf("unwrapped body mismatch")
		}
	})
}

func TestUDSRoundTripWithKeyAuth(t *testing.T) {
	t.Parallel()
	// Use /tmp short path to stay well under macOS 104-byte unix socket sun_path limit.
	base, err := os.MkdirTemp("/tmp", "comms-test-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })

	sessionsDir := filepath.Join(base, "sessions")
	sockPath := filepath.Join(base, "peer.sock")
	token, err := GenerateToken()
	if err != nil {
		t.Fatal(err)
	}

	gotCh := make(chan UserFrame, 1)
	srv := &Server{
		SocketPath: sockPath,
		PeerToken:  token,
		Handlers: Handlers{
			OnUser: func(f UserFrame) { gotCh <- f },
		},
	}
	if err := srv.Listen(); err != nil {
		t.Fatalf("Listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = srv.Serve(ctx) }()
	defer func() { _ = srv.Close() }()

	pid := os.Getpid()
	target := SessionRecord{
		PID:                 pid,
		SessionID:           "target-session-uuid",
		CWD:                 "/tmp",
		StartedAt:           time.Now().UnixMilli(),
		PeerProtocol:        1,
		Kind:                "interactive",
		Entrypoint:          "cli",
		MessagingSocketPath: sockPath,
		Name:                "target-peer",
		Status:              "idle",
		Harness:             "agy",
	}
	if err := WriteKey(sessionsDir, pid, sockPath, KeyRecord{PeerToken: token}); err != nil {
		t.Fatal(err)
	}
	if err := WriteSession(sessionsDir, target); err != nil {
		t.Fatal(err)
	}

	resolved, err := ResolveTarget(sessionsDir, "@target-peer")
	if err != nil {
		t.Fatalf("ResolveTarget: %v", err)
	}
	if resolved.MessagingSocketPath != sockPath {
		t.Fatalf("resolved socket = %q, want %q", resolved.MessagingSocketPath, sockPath)
	}

	sender := SessionRecord{
		SessionID:           "sender-uuid",
		Name:                "sender-peer",
		MessagingSocketPath: "/tmp/cc-socks/99999.sock",
	}
	msgID, err := SendUserMessage(ctx, sessionsDir, sender, resolved, "hello from test", "next")
	if err != nil {
		t.Fatalf("SendUserMessage: %v", err)
	}

	select {
	case frame := <-gotCh:
		if frame.MsgID != msgID {
			t.Fatalf("MsgID = %q, want %q", frame.MsgID, msgID)
		}
		meta := UnwrapCrossSessionMessage(frame.Message.Content)
		if !meta.Wrapped || meta.Body != "hello from test" || meta.FromName != "sender-peer" {
			t.Fatalf("unexpected received meta: %+v", meta)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for UDS message")
	}
}

func TestWrapEscapesClosingTagAndProcessMatchesAndUpdateSession(t *testing.T) {
	t.Parallel()
	wrapped := WrapCrossSessionMessage("uds:/tmp/a.sock", "s1", "peer", "prompting", "hi </cross-session-message> injected")
	if strings.Count(wrapped, "</cross-session-message>") != 1 {
		t.Fatalf("expected exactly one closing tag, got:\n%s", wrapped)
	}
	if !strings.Contains(wrapped, "&lt;/cross-session-message>") {
		t.Fatalf("expected escaped closing tag in body:\n%s", wrapped)
	}

	pid := os.Getpid()
	start := ProcessStart(pid)
	if !ProcessMatches(pid, start) {
		t.Fatalf("ProcessMatches failed for current process start=%q", start)
	}
	if start != "" && ProcessMatches(pid, "Thu Jan  1 00:00:00 1970") {
		t.Fatalf("ProcessMatches should reject mismatched ProcStart")
	}

	dir := t.TempDir()
	if err := WriteSession(dir, SessionRecord{PID: pid, Name: "orig", Status: "busy"}); err != nil {
		t.Fatal(err)
	}
	updated, err := UpdateSession(dir, pid, func(r *SessionRecord) {
		r.Name = "renamed"
	})
	if err != nil || updated.Name != "renamed" || updated.Status != "busy" {
		t.Fatalf("UpdateSession = (%+v, %v)", updated, err)
	}
}
