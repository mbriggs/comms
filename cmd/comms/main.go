package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"text/tabwriter"

	"github.com/mbriggs/comms/hook"
	"github.com/mbriggs/comms/inbox"
	"github.com/mbriggs/comms/install"
	"github.com/mbriggs/comms/mcp"
	"github.com/mbriggs/comms/protocol"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	var err error
	switch os.Args[1] {
	case "mcp":
		err = cmdMCP(os.Args[2:])
	case "hook":
		err = cmdHook(os.Args[2:])
	case "list", "peers":
		err = cmdList(os.Args[2:])
	case "send":
		err = cmdSend(os.Args[2:])
	case "inbox":
		err = cmdInbox(os.Args[2:])
	case "watch":
		err = cmdWatch(os.Args[2:])
	case "install":
		err = cmdInstall(os.Args[2:])
	case "prune":
		err = cmdPrune()
	case "status":
		err = cmdStatus()
	case "-h", "--help", "help":
		usage()
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q\n", os.Args[1])
		usage()
		os.Exit(2)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "comms: %v\n", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, `comms — local cross-session agent messaging bridge (Claude Code / agy / Codex)

Usage:
  comms mcp [--harness agy|codex] [--name <name>] [--cwd <dir>]
  comms hook <agy|codex|claude> <session-start|pre-invocation|user-prompt-submit|stop>
  comms list [--project <name>] [--here] [--json]
  comms send <target> <message>
  comms inbox [--pid <mcp_pid>]
  comms watch [--once] [--agy] [--pid <mcp_pid>] [--timeout <duration>] [--json]
  comms install [--dry-run] [--bin <path>]
  comms prune
  comms status
`)
}

func cmdMCP(args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ExitOnError)
	harness := fs.String("harness", "comms", "harness name (agy or codex)")
	name := fs.String("name", "", "optional peer name")
	cwd := fs.String("cwd", "", "working directory (defaults to current)")
	_ = fs.Parse(args)

	srv, err := mcp.NewServer(mcp.Options{
		Harness: *harness,
		Name:    *name,
		CWD:     *cwd,
	})
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return srv.Run(ctx)
}

func cmdHook(args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("usage: comms hook <agy|codex> <event>")
	}
	return hook.Run(args[0], args[1], os.Stdin, os.Stdout, hook.Config{})
}

func cmdList(args []string) error {
	fs := flag.NewFlagSet("list", flag.ExitOnError)
	asJSON := fs.Bool("json", false, "output JSON")
	projectFilter := fs.String("project", "", "filter to project name or root path")
	here := fs.Bool("here", false, "filter to the current directory's git project (including worktrees)")
	_ = fs.Parse(args)

	dir, err := protocol.DefaultSessionsDir()
	if err != nil {
		return err
	}
	live, err := protocol.ListLiveSessions(dir)
	if err != nil {
		return err
	}

	cwd, _ := os.Getwd()
	selfProj := protocol.ResolveProject(cwd)

	type listItem struct {
		protocol.SessionRecord
		Project     string `json:"project"`
		ProjectRoot string `json:"project_root"`
		Branch      string `json:"branch,omitempty"`
		SameProject bool   `json:"same_project,omitempty"`
	}

	var same, other []listItem
	for _, s := range live {
		proj := protocol.ResolveProject(s.CWD)
		isSame := selfProj.Root != "" && proj.Root == selfProj.Root
		if *here && !isSame {
			continue
		}
		if *projectFilter != "" && !strings.EqualFold(proj.Name, *projectFilter) && proj.Root != *projectFilter {
			continue
		}
		item := listItem{
			SessionRecord: s,
			Project:       proj.Name,
			ProjectRoot:   proj.Root,
			Branch:        proj.Branch,
			SameProject:   isSame,
		}
		if isSame {
			same = append(same, item)
		} else {
			other = append(other, item)
		}
	}
	items := append(same, other...)

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(items)
	}

	if len(items) == 0 {
		fmt.Println("No matching live local agent sessions.")
		return nil
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tHARNESS\tPROJECT\tBRANCH\tSTATUS\tDETAIL\tSOCKET")
	for _, s := range items {
		branch := s.Branch
		if branch == "" {
			branch = "-"
		}
		detail := s.Detail
		if s.Needs != "" {
			if detail != "" {
				detail += " [needs: " + s.Needs + "]"
			} else {
				detail = "[needs: " + s.Needs + "]"
			}
		}
		if len(detail) > 56 {
			detail = detail[:55] + "…"
		}
		if detail == "" {
			detail = "-"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			s.Name, s.EffectiveHarness(), s.Project, branch, s.Status, detail, s.PeerAddress())
	}
	return w.Flush()
}

func cmdPrune() error {
	store, err := inbox.Open("")
	if err != nil {
		return err
	}
	stats, err := store.Prune(inbox.DefaultPruneOptions())
	if err != nil {
		return err
	}
	fmt.Printf("Pruned: dead_inboxes=%d dead_sessions=%d dead_bindings=%d cur=%d tmp=%d expired=%d\n",
		stats.DeadInboxes, stats.DeadSessions, stats.DeadBindings,
		stats.PrunedCur, stats.PrunedTmp, stats.PrunedExpired)
	return nil
}

func cmdSend(args []string) error {
	fs := flag.NewFlagSet("send", flag.ExitOnError)
	fromName := fs.String("from", "comms-cli", "sender display name")
	priority := fs.String("priority", "next", "delivery priority (now|next|later)")
	_ = fs.Parse(args)

	rest := fs.Args()
	if len(rest) < 2 {
		return fmt.Errorf("usage: comms send <target> <message>")
	}
	targetQuery := rest[0]
	body := strings.Join(rest[1:], " ")

	dir, err := protocol.DefaultSessionsDir()
	if err != nil {
		return err
	}
	target, err := protocol.ResolveTarget(dir, targetQuery)
	if err != nil {
		return err
	}

	from := protocol.SessionRecord{
		Name: *fromName,
	}
	msgID, err := protocol.SendUserMessage(context.Background(), dir, from, target, body, *priority)
	if err != nil {
		return err
	}
	fmt.Printf("Delivered to %s (%s, %s) msg_id=%s\n",
		target.Name, target.EffectiveHarness(), target.PeerAddress(), msgID)
	return nil
}

func cmdInbox(args []string) error {
	fs := flag.NewFlagSet("inbox", flag.ExitOnError)
	pid := fs.Int("pid", 0, "MCP server PID (defaults to matching current cwd)")
	peek := fs.Bool("peek", false, "peek without marking read")
	_ = fs.Parse(args)

	store, err := inbox.Open("")
	if err != nil {
		return err
	}

	targetPID := *pid
	if targetPID == 0 {
		cwd, _ := os.Getwd()
		resolved, err := store.ResolveMCPPID("", "", cwd, os.Getpid())
		if err != nil {
			return err
		}
		targetPID = resolved
	}

	var msgs []inbox.Message
	if *peek {
		msgs, err = store.Peek(targetPID)
	} else {
		msgs, err = store.Drain(targetPID)
	}
	if err != nil {
		return err
	}
	if len(msgs) == 0 {
		fmt.Println("No unread messages.")
		return nil
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(msgs)
}

func cmdWatch(args []string) error {
	fs := flag.NewFlagSet("watch", flag.ExitOnError)
	once := fs.Bool("once", false, "exit after receiving the first batch of messages")
	agy := fs.Bool("agy", false, "Antigravity mode: exit after first message, track watch state, and print re-arm instructions")
	pid := fs.Int("pid", 0, "MCP server PID (defaults to matching current session/cwd)")
	timeout := fs.Duration("timeout", 0, "optional max wait duration (0 waits indefinitely)")
	asJSON := fs.Bool("json", false, "output messages as JSON")
	_ = fs.Parse(args)

	store, err := inbox.Open("")
	if err != nil {
		return err
	}

	targetPID := *pid
	if targetPID == 0 {
		harness := ""
		if *agy {
			harness = "agy"
		}
		cwd, _ := os.Getwd()
		resolved, err := store.ResolveMCPPID(harness, "", cwd, os.Getpid())
		if err != nil {
			return err
		}
		targetPID = resolved
	}

	if *agy {
		release, err := store.AcquireWatch(targetPID, os.Getpid())
		if err != nil {
			return err
		}
		defer release()
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	exitAfterFirst := *once || *agy
	for {
		msgs, err := store.Wait(ctx, targetPID, *timeout)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if len(msgs) == 0 {
			return nil
		}

		if *asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			if err := enc.Encode(msgs); err != nil {
				return err
			}
		} else {
			fmt.Println(inbox.FormatMessages(msgs))
			if *agy {
				fmt.Println("\n[comms] Watcher exited after receiving this message. Re-arm it by running `comms watch --once --agy` in the background (WaitMsBeforeAsync: 500, IsDaemon: false) so future peer messages wake this session.")
			}
		}

		if exitAfterFirst {
			return nil
		}
	}
}

func cmdInstall(args []string) error {
	fs := flag.NewFlagSet("install", flag.ExitOnError)
	dryRun := fs.Bool("dry-run", false, "print planned changes without writing files")
	binPath := fs.String("bin", "", "path to comms binary (defaults to current executable)")
	_ = fs.Parse(args)

	exe := *binPath
	if exe == "" {
		var err error
		exe, err = os.Executable()
		if err != nil {
			return fmt.Errorf("resolve executable: %w", err)
		}
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}

	actions, err := install.Install(install.Options{
		HomeDir: home,
		BinPath: exe,
		DryRun:  *dryRun,
	})
	if err != nil {
		return err
	}
	for _, a := range actions {
		fmt.Println(a)
	}
	return nil
}

func cmdStatus() error {
	sessionsDir, err := protocol.DefaultSessionsDir()
	if err != nil {
		return err
	}
	live, err := protocol.ListLiveSessions(sessionsDir)
	if err != nil {
		return err
	}
	counts := map[string]int{}
	for _, s := range live {
		counts[s.EffectiveHarness()]++
	}
	fmt.Printf("Sessions registry: %s\n", sessionsDir)
	fmt.Printf("Sockets directory: %s\n", protocol.DefaultSocksDir())
	fmt.Printf("Live sessions: %d (claude=%d, agy=%d, codex=%d)\n",
		len(live), counts["claude"], counts["agy"], counts["codex"])
	return nil
}
