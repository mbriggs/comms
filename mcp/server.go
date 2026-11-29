package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mbriggs/comms/inbox"
	"github.com/mbriggs/comms/protocol"
)

const (
	protocolVersion = "2024-11-05"
	serverVersion   = "0.1.0"
)

// Options configures a stdio MCP server instance.
type Options struct {
	Harness      string // "agy" or "codex"
	CWD          string
	Name         string
	SessionsDir  string // defaults to ~/.claude/sessions
	SocksDir     string // defaults to /tmp/cc-socks
	CommsRoot    string // defaults to ~/.comms
	In           io.Reader
	Out          io.Writer
	CodexQueueFn func(ctx context.Context, threadID, message string) error
	RexNudgeFn   func(ctx context.Context, blockID, message string) error
}

// Server runs both the stdio JSON-RPC 2.0 MCP server and the session's UDS inbox listener.
type Server struct {
	opts        Options
	store       *inbox.Store
	uds         *protocol.Server
	sessionsDir string

	mu  sync.Mutex
	rec protocol.SessionRecord

	nudgeMu       sync.Mutex
	nudgeInFlight bool
	lastNudge     time.Time
}

// NewServer initializes the session's UDS socket, Claude registry files, and local maildir.
func NewServer(opts Options) (*Server, error) {
	if opts.Harness == "" {
		opts.Harness = "comms"
	}
	if opts.CWD == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return nil, fmt.Errorf("getwd: %w", err)
		}
		opts.CWD = cwd
	}
	if opts.SessionsDir == "" {
		dir, err := protocol.DefaultSessionsDir()
		if err != nil {
			return nil, err
		}
		opts.SessionsDir = dir
	}
	if opts.SocksDir == "" {
		opts.SocksDir = protocol.DefaultSocksDir()
	}
	if opts.In == nil {
		opts.In = os.Stdin
	}
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	if opts.CodexQueueFn == nil && strings.EqualFold(opts.Harness, "codex") {
		opts.CodexQueueFn = defaultCodexQueue
	}
	if opts.RexNudgeFn == nil && strings.EqualFold(opts.Harness, "codex") {
		opts.RexNudgeFn = defaultRexNudge
	}

	store, err := inbox.Open(opts.CommsRoot)
	if err != nil {
		return nil, err
	}
	// Opportunistically reap dead-PID inboxes and expired read messages on startup.
	_, _ = store.Prune(inbox.DefaultPruneOptions())

	pid := os.Getpid()
	if err := store.EnsureInbox(pid); err != nil {
		return nil, err
	}

	sessionID, err := protocol.GenerateUUID()
	if err != nil {
		return nil, err
	}
	token, err := protocol.GenerateToken()
	if err != nil {
		return nil, err
	}

	name := opts.Name
	nameSource := "user"
	if name == "" {
		name = protocol.DeriveName(opts.CWD, opts.Harness)
		nameSource = "derived"
	}

	sockPath := filepath.Join(opts.SocksDir, fmt.Sprintf("%d.sock", pid))
	procStart := protocol.ProcessStart(pid)
	now := time.Now().UnixMilli()

	rec := protocol.SessionRecord{
		PID:                 pid,
		SessionID:           sessionID,
		CWD:                 opts.CWD,
		StartedAt:           now,
		ProcStart:           procStart,
		Version:             "comms-" + serverVersion,
		PeerProtocol:        protocol.PeerProtocolVersion,
		PeerFeatures:        []string{"notify_idle"},
		Kind:                "interactive",
		Entrypoint:          "cli",
		PIDDomain:           protocol.PIDDomain(),
		MessagingSocketPath: sockPath,
		Name:                name,
		NameSource:          nameSource,
		NameSince:           now,
		Status:              "idle",
		UpdatedAt:           now,
		StatusUpdatedAt:     now,
		Harness:             opts.Harness,
	}

	srv := &Server{
		opts:        opts,
		store:       store,
		sessionsDir: opts.SessionsDir,
		rec:         rec,
	}

	uds := &protocol.Server{
		SocketPath: sockPath,
		PeerToken:  token,
		Handlers: protocol.Handlers{
			OnUser:    srv.handleInboundUser,
			OnControl: srv.handleInboundControl,
		},
	}
	if err := uds.Listen(); err != nil {
		return nil, err
	}
	srv.uds = uds

	keyRec := protocol.KeyRecord{
		PeerToken: token,
		ProcStart: procStart,
		PIDDomain: protocol.PIDDomain(),
	}
	if err := protocol.WriteKey(opts.SessionsDir, pid, sockPath, keyRec); err != nil {
		_ = uds.Close()
		return nil, err
	}
	if err := protocol.WriteSession(opts.SessionsDir, rec); err != nil {
		_ = uds.Close()
		protocol.RemoveSessionFiles(opts.SessionsDir, pid, sockPath)
		return nil, err
	}
	if err := store.RegisterLocalSession(inbox.LocalSession{
		MCPPID:       pid,
		ProcStart:    procStart,
		ParentPIDs:   inbox.AncestorPIDs(pid, 6),
		Harness:      opts.Harness,
		TerminalPane: inbox.CurrentTerminalPane(),
		CWD:          opts.CWD,
		Name:         name,
		SessionID:    sessionID,
		SocketPath:   sockPath,
		StartedAt:    now,
	}); err != nil {
		_ = uds.Close()
		protocol.RemoveSessionFiles(opts.SessionsDir, pid, sockPath)
		return nil, err
	}

	return srv, nil
}

// Session returns a copy of this server's current SessionRecord.
func (s *Server) Session() protocol.SessionRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rec
}

// Run serves both the UDS listener and the stdio MCP loop until EOF or ctx cancellation.
func (s *Server) Run(ctx context.Context) error {
	defer s.Cleanup()

	udsCtx, cancelUDS := context.WithCancel(ctx)
	defer cancelUDS()

	udsDone := make(chan error, 1)
	go func() {
		udsDone <- s.uds.Serve(udsCtx)
	}()

	err := s.serveStdio(ctx)
	cancelUDS()
	<-udsDone
	return err
}

// Cleanup removes the UDS socket, Claude registry files, and local session binding.
func (s *Server) Cleanup() {
	rec := s.Session()
	if s.uds != nil {
		_ = s.uds.Close()
	}
	protocol.RemoveSessionFiles(s.sessionsDir, rec.PID, rec.MessagingSocketPath)
	s.store.UnregisterLocalSession(rec.PID)
}

func (s *Server) handleInboundUser(frame protocol.UserFrame) {
	meta := protocol.UnwrapCrossSessionMessage(frame.Message.Content)
	from := frame.From
	if from == "" {
		from = meta.From
	}
	pid := s.Session().PID
	_ = s.store.Deliver(pid, inbox.Message{
		MsgID:       frame.MsgID,
		From:        from,
		FromName:    meta.FromName,
		FromSession: meta.FromSession,
		Body:        meta.Body,
		ReceivedAt:  time.Now().UnixMilli(),
		Priority:    frame.Priority,
		Kind:        "message",
	})
	s.maybeNudgeIdleCodex(pid)
}

func (s *Server) maybeNudgeIdleCodex(pid int) {
	if !strings.EqualFold(s.opts.Harness, "codex") {
		return
	}
	if os.Getenv("COMMS_DISABLE_CODEX_QUEUE") == "1" {
		return
	}
	rec, err := protocol.ReadSession(s.sessionsDir, pid)
	if err != nil || rec.Status != "idle" {
		return
	}
	ls, err := s.store.GetLocalSession(pid)
	if err != nil {
		return
	}

	threadID := strings.TrimSpace(ls.HarnessSessionID)
	rexBlock := ""
	if threadID == "" && strings.HasPrefix(ls.TerminalPane, "block:") {
		rexBlock = ls.TerminalPane
	}
	if threadID != "" && s.opts.CodexQueueFn == nil {
		return
	}
	if threadID == "" && (rexBlock == "" || s.opts.RexNudgeFn == nil) {
		return
	}

	s.nudgeMu.Lock()
	if s.nudgeInFlight || time.Since(s.lastNudge) < 2*time.Second {
		s.nudgeMu.Unlock()
		return
	}
	s.nudgeInFlight = true
	s.lastNudge = time.Now()
	s.nudgeMu.Unlock()

	const nudgeText = "Check your comms inbox for a new peer message."
	queueFn := s.opts.CodexQueueFn
	rexFn := s.opts.RexNudgeFn
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var err error
		if threadID != "" {
			err = queueFn(ctx, threadID, nudgeText)
		} else {
			err = rexFn(ctx, rexBlock, nudgeText)
		}
		s.nudgeMu.Lock()
		s.nudgeInFlight = false
		if err != nil {
			// Clear debounce so a subsequent message can retry immediately.
			s.lastNudge = time.Time{}
		}
		s.nudgeMu.Unlock()
	}()
}

func defaultCodexQueue(ctx context.Context, threadID, message string) error {
	cmd := exec.CommandContext(ctx, "codex", "queue", "--thread", threadID, "--message", message, "--resume")
	return cmd.Run()
}

func defaultRexNudge(ctx context.Context, blockID, message string) error {
	if err := exec.CommandContext(ctx, "rex", "send", "-b", blockID, message).Run(); err != nil {
		return err
	}
	return exec.CommandContext(ctx, "rex", "send-key", "-b", blockID, "enter").Run()
}

func (s *Server) handleInboundControl(frame protocol.ControlFrame) {
	if frame.Action == "peer_idle_notice" {
		body := fmt.Sprintf("Peer %s is now idle.", frame.From)
		if frame.Reason != "" {
			body += " (" + frame.Reason + ")"
		}
		_ = s.store.Deliver(s.Session().PID, inbox.Message{
			MsgID:      frame.MsgID,
			From:       frame.From,
			Body:       body,
			ReceivedAt: time.Now().UnixMilli(),
			Kind:       "idle_notice",
		})
	}
}

// --- JSON-RPC 2.0 MCP stdio loop ---

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (s *Server) serveStdio(ctx context.Context) error {
	scanner := bufio.NewScanner(s.opts.In)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	enc := json.NewEncoder(s.opts.Out)

	for scanner.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			continue
		}
		// Notifications have no ID; do not send a response.
		if len(req.ID) == 0 || string(req.ID) == "null" {
			continue
		}

		resp := s.dispatch(ctx, req)
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func (s *Server) dispatch(ctx context.Context, req rpcRequest) rpcResponse {
	switch req.Method {
	case "initialize":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": protocolVersion,
				"capabilities": map[string]any{
					"tools": map[string]any{},
				},
				"serverInfo": map[string]any{
					"name":    "comms",
					"version": serverVersion,
				},
			},
		}
	case "ping":
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}
	case "tools/list":
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"tools": toolDefinitions()}}
	case "tools/call":
		return s.handleToolCall(ctx, req)
	default:
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32601, Message: fmt.Sprintf("method not found: %s", req.Method)},
		}
	}
}

type toolCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

func (s *Server) handleToolCall(ctx context.Context, req rpcRequest) rpcResponse {
	var params toolCallParams
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32602, Message: "invalid tool call params"},
		}
	}

	text, isErr := s.executeTool(ctx, params.Name, params.Arguments)
	return rpcResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result: map[string]any{
			"content": []map[string]any{
				{"type": "text", "text": text},
			},
			"isError": isErr,
		},
	}
}

func (s *Server) executeTool(ctx context.Context, name string, rawArgs json.RawMessage) (string, bool) {
	switch name {
	case "list_agents":
		return s.toolListAgents(rawArgs)
	case "send_message":
		return s.toolSendMessage(ctx, rawArgs)
	case "check_inbox":
		return s.toolCheckInbox()
	case "wait_for_message":
		return s.toolWaitForMessage(ctx, rawArgs)
	case "set_agent_name":
		return s.toolSetAgentName(rawArgs)
	case "set_status":
		return s.toolSetStatus(rawArgs)
	default:
		return fmt.Sprintf("unknown tool: %s", name), true
	}
}

func (s *Server) toolListAgents(rawArgs json.RawMessage) (string, bool) {
	var args struct {
		Project string `json:"project"`
	}
	_ = json.Unmarshal(rawArgs, &args)
	filter := strings.TrimSpace(args.Project)

	live, err := protocol.ListLiveSessions(s.sessionsDir)
	if err != nil {
		return fmt.Sprintf("failed to list agents: %v", err), true
	}
	self := s.Session()
	selfProj := protocol.ResolveProject(self.CWD)

	type agentView struct {
		Name        string `json:"name"`
		Harness     string `json:"harness"`
		Status      string `json:"status"`
		Tempo       string `json:"tempo,omitempty"`
		Detail      string `json:"detail,omitempty"`
		Needs       string `json:"needs,omitempty"`
		Project     string `json:"project"`
		ProjectRoot string `json:"project_root"`
		Branch      string `json:"branch,omitempty"`
		SameProject bool   `json:"same_project,omitempty"`
		CWD         string `json:"cwd"`
		Address     string `json:"address"`
		SessionID   string `json:"session_id"`
		PID         int    `json:"pid"`
		Self        bool   `json:"self,omitempty"`
	}
	var sameProjViews, otherViews []agentView
	for _, peer := range live {
		proj := protocol.ResolveProject(peer.CWD)
		same := selfProj.Root != "" && proj.Root == selfProj.Root
		if filter != "" && !strings.EqualFold(filter, "all") {
			if strings.EqualFold(filter, "current") {
				if !same {
					continue
				}
			} else if !strings.EqualFold(proj.Name, filter) && proj.Root != filter {
				continue
			}
		}
		v := agentView{
			Name:        peer.Name,
			Harness:     peer.EffectiveHarness(),
			Status:      peer.Status,
			Tempo:       peer.Tempo,
			Detail:      peer.Detail,
			Needs:       peer.Needs,
			Project:     proj.Name,
			ProjectRoot: proj.Root,
			Branch:      proj.Branch,
			SameProject: same,
			CWD:         peer.CWD,
			Address:     peer.PeerAddress(),
			SessionID:   peer.SessionID,
			PID:         peer.PID,
			Self:        peer.PID == self.PID,
		}
		if same {
			sameProjViews = append(sameProjViews, v)
		} else {
			otherViews = append(otherViews, v)
		}
	}
	views := append(sameProjViews, otherViews...)
	b, _ := json.MarshalIndent(views, "", "  ")
	return string(b), false
}

func (s *Server) toolSendMessage(ctx context.Context, rawArgs json.RawMessage) (string, bool) {
	var args struct {
		To       string `json:"to"`
		Message  string `json:"message"`
		Priority string `json:"priority"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return fmt.Sprintf("invalid arguments: %v", err), true
	}
	if strings.TrimSpace(args.To) == "" || strings.TrimSpace(args.Message) == "" {
		return "both 'to' and 'message' are required", true
	}

	target, err := protocol.ResolveTarget(s.sessionsDir, args.To)
	if err != nil {
		return err.Error(), true
	}
	msgID, err := protocol.SendUserMessage(ctx, s.sessionsDir, s.Session(), target, args.Message, args.Priority)
	if err != nil {
		return fmt.Sprintf("failed to deliver to %s: %v", args.To, err), true
	}
	name := target.Name
	if name == "" {
		name = target.PeerAddress()
	}
	return fmt.Sprintf("Delivered to %s (%s, %s). msg_id=%s", name, target.EffectiveHarness(), target.PeerAddress(), msgID), false
}

func (s *Server) toolCheckInbox() (string, bool) {
	msgs, err := s.store.Drain(s.Session().PID)
	if err != nil {
		return fmt.Sprintf("failed to read inbox: %v", err), true
	}
	if len(msgs) == 0 {
		return "No unread messages.", false
	}
	b, _ := json.MarshalIndent(msgs, "", "  ")
	return string(b), false
}

func (s *Server) toolWaitForMessage(ctx context.Context, rawArgs json.RawMessage) (string, bool) {
	var args struct {
		TimeoutSeconds int `json:"timeout_seconds"`
	}
	_ = json.Unmarshal(rawArgs, &args)
	if args.TimeoutSeconds <= 0 {
		args.TimeoutSeconds = 30
	}
	if args.TimeoutSeconds > 300 {
		args.TimeoutSeconds = 300
	}

	msgs, err := s.store.Wait(ctx, s.Session().PID, time.Duration(args.TimeoutSeconds)*time.Second)
	if err != nil {
		return fmt.Sprintf("wait interrupted: %v", err), true
	}
	if len(msgs) == 0 {
		return fmt.Sprintf("No messages received within %ds.", args.TimeoutSeconds), false
	}
	b, _ := json.MarshalIndent(msgs, "", "  ")
	return string(b), false
}

func (s *Server) toolSetAgentName(rawArgs json.RawMessage) (string, bool) {
	var args struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil || strings.TrimSpace(args.Name) == "" {
		return "non-empty 'name' is required", true
	}
	newName := strings.TrimSpace(args.Name)
	now := time.Now().UnixMilli()

	s.mu.Lock()
	pid := s.rec.PID
	rec, err := protocol.UpdateSession(s.sessionsDir, pid, func(r *protocol.SessionRecord) {
		r.Name = newName
		r.NameSource = "user"
		r.NameSince = now
		r.UpdatedAt = now
	})
	if err == nil {
		s.rec = rec
	}
	s.mu.Unlock()

	if err != nil {
		return fmt.Sprintf("failed to update session name: %v", err), true
	}
	return fmt.Sprintf("Renamed this session to %q (%s).", newName, rec.PeerAddress()), false
}

func (s *Server) toolSetStatus(rawArgs json.RawMessage) (string, bool) {
	var args struct {
		Detail string `json:"detail"`
		Tempo  string `json:"tempo"`
		Needs  string `json:"needs"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return fmt.Sprintf("invalid arguments: %v", err), true
	}
	if args.Tempo != "" && args.Tempo != "active" && args.Tempo != "idle" && args.Tempo != "blocked" {
		return "tempo must be one of 'active', 'idle', or 'blocked'", true
	}

	now := time.Now().UnixMilli()
	s.mu.Lock()
	pid := s.rec.PID
	rec, err := protocol.UpdateSession(s.sessionsDir, pid, func(r *protocol.SessionRecord) {
		if args.Detail != "" {
			r.Detail = strings.TrimSpace(args.Detail)
			r.DetailSource = "explicit"
		}
		if args.Tempo != "" {
			r.Tempo = args.Tempo
		}
		r.Needs = strings.TrimSpace(args.Needs)
		r.UpdatedAt = now
	})
	if err == nil {
		s.rec = rec
	}
	s.mu.Unlock()

	if err != nil {
		return fmt.Sprintf("failed to update status: %v", err), true
	}
	return fmt.Sprintf("Updated status for %s: detail=%q tempo=%q needs=%q", rec.Name, rec.Detail, rec.Tempo, rec.Needs), false
}

func toolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "list_agents",
			"description": "List live local agent sessions across Claude Code, Antigravity (agy), and Codex CLI, grouped with same-project peers first (across git worktrees). Optionally filter by project.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"project": map[string]any{
						"type":        "string",
						"description": "Optional filter: 'all' (default), 'current' (only peers in this git repository/worktrees), or a project name (e.g. 'trellis').",
					},
				},
			},
		},
		{
			"name":        "send_message",
			"description": "Send a plain-text message to another local agent session (Claude Code, agy, or Codex) by @name, name, uds:<socket>, session_id, or PID.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"to": map[string]any{
						"type":        "string",
						"description": "Target peer name (e.g. 'trellis-74' or '@trellis-74'), uds:<socket> address, session_id, or PID.",
					},
					"message": map[string]any{
						"type":        "string",
						"description": "Plain-text message content to deliver.",
					},
					"priority": map[string]any{
						"type":        "string",
						"enum":        []string{"now", "next", "later"},
						"description": "Delivery priority (default: 'next').",
					},
				},
				"required": []string{"to", "message"},
			},
		},
		{
			"name":        "check_inbox",
			"description": "Drain and return any unread messages sent to this session by peer agents.",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			"name":        "wait_for_message",
			"description": "Block until a peer agent sends a message to this session (or timeout expires), then return the received message(s).",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"timeout_seconds": map[string]any{
						"type":        "integer",
						"description": "Maximum seconds to wait (default 30, max 300).",
					},
				},
			},
		},
		{
			"name":        "set_agent_name",
			"description": "Set a human-readable peer name for this session so other agents can address it easily.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name": map[string]any{
						"type":        "string",
						"description": "New peer name for this session.",
					},
				},
				"required": []string{"name"},
			},
		},
		{
			"name":        "set_status",
			"description": "Publish a concise description of your current task, tempo (active/idle/blocked), and any coordination need so peer agents can see what you are working on.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"detail": map[string]any{
						"type":        "string",
						"description": "Short description of what you are currently working on (e.g. 'Refactoring auth middleware in api/auth.go').",
					},
					"tempo": map[string]any{
						"type":        "string",
						"enum":        []string{"active", "idle", "blocked"},
						"description": "Current pace: active, idle, or blocked.",
					},
					"needs": map[string]any{
						"type":        "string",
						"description": "Optional blocker or what you need from another peer.",
					},
				},
			},
		},
	}
}
