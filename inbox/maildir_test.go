package inbox

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestMaildirDeliverDrainAndWait(t *testing.T) {
	t.Parallel()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pid := os.Getpid()

	if err := store.Deliver(pid, Message{From: "uds:/tmp/a.sock", FromName: "alpha", Body: "first"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	if err := store.Deliver(pid, Message{From: "uds:/tmp/b.sock", FromName: "beta", Body: "second"}); err != nil {
		t.Fatal(err)
	}

	peeked, err := store.Peek(pid)
	if err != nil || len(peeked) != 2 {
		t.Fatalf("Peek = (%d, %v), want 2", len(peeked), err)
	}

	drained, err := store.Drain(pid)
	if err != nil || len(drained) != 2 {
		t.Fatalf("Drain = (%d, %v), want 2", len(drained), err)
	}
	if drained[0].Body != "first" || drained[1].Body != "second" {
		t.Fatalf("unexpected order: %+v", drained)
	}

	// Second drain must be empty.
	again, err := store.Drain(pid)
	if err != nil || len(again) != 0 {
		t.Fatalf("second Drain = (%d, %v), want 0", len(again), err)
	}

	// Wait wakes up when a message is delivered concurrently.
	go func() {
		time.Sleep(120 * time.Millisecond)
		_ = store.Deliver(pid, Message{From: "uds:/tmp/c.sock", Body: "async reply"})
	}()

	waited, err := store.Wait(context.Background(), pid, 2*time.Second)
	if err != nil || len(waited) != 1 || waited[0].Body != "async reply" {
		t.Fatalf("Wait = (%+v, %v), want 1 'async reply'", waited, err)
	}
}

func TestResolveMCPPIDByBindingAndCWD(t *testing.T) {
	t.Parallel()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pid := os.Getpid()
	if err := store.RegisterLocalSession(LocalSession{
		MCPPID:    pid,
		Harness:   "agy",
		CWD:       "/workspace/demo",
		Name:      "demo-01",
		StartedAt: time.Now().UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}

	got, err := store.ResolveMCPPID("agy", "conv-123", "/workspace/demo", 0)
	if err != nil || got != pid {
		t.Fatalf("ResolveMCPPID = (%d, %v), want %d", got, err, pid)
	}

	// Subsequent lookup hits cached conversation binding even with empty cwd.
	got2, err := store.ResolveMCPPID("agy", "conv-123", "", 0)
	if err != nil || got2 != pid {
		t.Fatalf("cached ResolveMCPPID = (%d, %v), want %d", got2, err, pid)
	}
}

func TestPruneReapsDeadPIDsAndTrimsCur(t *testing.T) {
	t.Parallel()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	// Dead PID inbox + session + binding should all be reaped.
	deadPID := 999999
	if err := store.Deliver(deadPID, Message{From: "uds:/tmp/x.sock", Body: "orphan"}); err != nil {
		t.Fatal(err)
	}
	_ = store.RegisterLocalSession(LocalSession{MCPPID: deadPID, Harness: "agy", CWD: "/tmp"})
	_ = store.BindConversation("dead-conv", deadPID)

	// Live PID with 5 drained messages in cur/ should be trimmed to MaxCurMessages=2.
	livePID := os.Getpid()
	for i := range 5 {
		if err := store.Deliver(livePID, Message{
			From:       "uds:/tmp/a.sock",
			Body:       "msg",
			ReceivedAt: int64(1000 + i),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.Drain(livePID); err != nil {
		t.Fatal(err)
	}

	stats, err := store.Prune(PruneOptions{
		MaxCurMessages: 2,
		MaxMessageAge:  24 * time.Hour,
		MaxTmpAge:      5 * time.Minute,
	})
	if err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if stats.DeadInboxes != 1 || stats.DeadSessions != 1 || stats.DeadBindings != 1 {
		t.Fatalf("expected 1 dead inbox/session/binding, got %+v", stats)
	}
	if stats.PrunedCur != 3 {
		t.Fatalf("expected 3 cur messages pruned, got %+v", stats)
	}
}

func TestWatchStateAcquireReleaseAndHarnessSessionID(t *testing.T) {
	t.Parallel()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pid := os.Getpid()
	if err := store.RegisterLocalSession(LocalSession{
		MCPPID:    pid,
		Harness:   "codex",
		CWD:       "/workspace/demo",
		StartedAt: time.Now().UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetHarnessSessionID(pid, "codex-thread-99"); err != nil {
		t.Fatal(err)
	}
	ls, err := store.GetLocalSession(pid)
	if err != nil || ls.HarnessSessionID != "codex-thread-99" {
		t.Fatalf("GetLocalSession = (%+v, %v), want HarnessSessionID=codex-thread-99", ls, err)
	}

	if armed, active := store.WatchState(pid); armed || active {
		t.Fatalf("initial WatchState = (%v, %v), want (false, false)", armed, active)
	}

	release, err := store.AcquireWatch(pid, pid)
	if err != nil {
		t.Fatal(err)
	}
	if armed, active := store.WatchState(pid); !armed || !active {
		t.Fatalf("acquired WatchState = (%v, %v), want (true, true)", armed, active)
	}

	release()
	if armed, active := store.WatchState(pid); !armed || active {
		t.Fatalf("released WatchState = (%v, %v), want (true, false)", armed, active)
	}

	// Wait with timeout=0 blocks until message arrives.
	go func() {
		time.Sleep(120 * time.Millisecond)
		_ = store.Deliver(pid, Message{From: "uds:/tmp/z.sock", Body: "indefinite wait wakeup"})
	}()
	msgs, err := store.Wait(context.Background(), pid, 0)
	if err != nil || len(msgs) != 1 || msgs[0].Body != "indefinite wait wakeup" {
		t.Fatalf("Wait(0) = (%+v, %v), want 1 message", msgs, err)
	}
}

func TestResolveMCPPIDByTerminalPaneDisambiguatesSameCWD(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Register two sessions in the same CWD with distinct Rex blocks.
	// Use os.Getpid() and os.Getppid() as two distinct live PIDs.
	pidA := os.Getpid()
	pidB := os.Getppid()
	now := time.Now().UnixMilli()
	_ = store.RegisterLocalSession(LocalSession{
		MCPPID:       pidA,
		Harness:      "agy",
		TerminalPane: "block:pane-a",
		CWD:          "/repo/shared",
		StartedAt:    now - 1000, // older
	})
	_ = store.RegisterLocalSession(LocalSession{
		MCPPID:       pidB,
		Harness:      "agy",
		TerminalPane: "block:pane-b",
		CWD:          "/repo/shared",
		StartedAt:    now, // newer
	})

	t.Setenv("REX_BLOCK", "block:pane-a")
	got, err := store.ResolveMCPPID("agy", "", "/repo/shared", 0)
	if err != nil || got != pidA {
		t.Fatalf("ResolveMCPPID by REX_BLOCK = (%d, %v), want older session pidA=%d", got, err, pidA)
	}
}
