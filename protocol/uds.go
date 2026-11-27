package protocol

import (
	"bufio"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	maxLineBytes     = 1024 * 1024 // 1 MiB, matching Claude Code's cap
	firstLineTimeout = 10 * time.Second
	sendTimeout      = 5 * time.Second
	macosCloseDelay  = 150 * time.Millisecond
)

// Handlers defines callbacks invoked by Server when valid NDJSON frames arrive.
type Handlers struct {
	OnUser    func(frame UserFrame)
	OnControl func(frame ControlFrame)
}

// Server listens on a per-session Unix domain socket speaking Claude Code's peerProtocol:1.
type Server struct {
	SocketPath string
	PeerToken  string
	Handlers   Handlers

	mu       sync.Mutex
	listener net.Listener
	closed   bool
}

// Listen binds SocketPath (mode 0600) after creating its parent directory (mode 0700).
func (s *Server) Listen() error {
	dir := filepath.Dir(s.SocketPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create socket dir %s: %w", dir, err)
	}
	// Remove stale socket file if present and not live.
	if _, err := os.Stat(s.SocketPath); err == nil {
		conn, dialErr := net.DialTimeout("unix", s.SocketPath, 200*time.Millisecond)
		if dialErr == nil {
			_ = conn.Close()
			return fmt.Errorf("socket %s is already live", s.SocketPath)
		}
		_ = os.Remove(s.SocketPath)
	}

	ln, err := net.Listen("unix", s.SocketPath)
	if err != nil {
		return fmt.Errorf("listen unix %s: %w", s.SocketPath, err)
	}
	if err := os.Chmod(s.SocketPath, 0o600); err != nil {
		_ = ln.Close()
		_ = os.Remove(s.SocketPath)
		return fmt.Errorf("chmod socket %s: %w", s.SocketPath, err)
	}

	s.mu.Lock()
	s.listener = ln
	s.mu.Unlock()
	return nil
}

// Serve accepts incoming connections until Close is called or ctx is cancelled.
func (s *Server) Serve(ctx context.Context) error {
	s.mu.Lock()
	ln := s.listener
	s.mu.Unlock()
	if ln == nil {
		return errors.New("server not listening")
	}

	go func() {
		<-ctx.Done()
		_ = s.Close()
	}()

	var wg sync.WaitGroup
	defer wg.Wait()

	for {
		conn, err := ln.Accept()
		if err != nil {
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if closed || ctx.Err() != nil {
				return nil
			}
			continue
		}
		wg.Add(1)
		go func(c net.Conn) {
			defer wg.Done()
			s.handleConn(c)
		}(conn)
	}
}

// Close stops listening and removes the Unix domain socket file.
func (s *Server) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	ln := s.listener
	s.mu.Unlock()

	var err error
	if ln != nil {
		err = ln.Close()
	}
	if s.SocketPath != "" {
		_ = os.Remove(s.SocketPath)
	}
	return err
}

func (s *Server) handleConn(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetReadDeadline(time.Now().Add(firstLineTimeout))

	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 0, 64*1024), maxLineBytes)

	for scanner.Scan() {
		// Extend deadline on each complete line.
		_ = conn.SetReadDeadline(time.Now().Add(firstLineTimeout))
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		var raw RawFrame
		if err := json.Unmarshal([]byte(line), &raw); err != nil {
			continue
		}

		switch raw.Type {
		case "auth":
			// On Unix, auth is optional when peerToken is empty or omitted; if supplied and we have a token, verify it.
			if s.PeerToken != "" && raw.Token != "" {
				if subtle.ConstantTimeCompare([]byte(raw.Token), []byte(s.PeerToken)) != 1 {
					return
				}
			}
		case "user":
			var uf UserFrame
			if err := json.Unmarshal([]byte(line), &uf); err == nil && s.Handlers.OnUser != nil {
				s.Handlers.OnUser(uf)
			}
		case "control":
			var cf ControlFrame
			if err := json.Unmarshal([]byte(line), &cf); err == nil && s.Handlers.OnControl != nil {
				s.Handlers.OnControl(cf)
			}
		}
	}
}

// SendFrame sends an optional auth line followed by frame to a peer's Unix domain socket.
// On macOS, it waits 150ms before closing the write half to match Claude Code's peer-cred safety delay.
func SendFrame(ctx context.Context, sessionsDir string, target SessionRecord, frame any) error {
	if target.MessagingSocketPath == "" {
		return errors.New("target has no messagingSocketPath")
	}

	// Refuse symlink targets (matching Claude Code's noFollowSymlink check).
	fi, err := os.Lstat(target.MessagingSocketPath)
	if err != nil {
		return fmt.Errorf("stat target socket %s: %w", target.MessagingSocketPath, err)
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to send to symlink socket %s", target.MessagingSocketPath)
	}

	var payload []byte
	if target.PID > 0 && sessionsDir != "" {
		if token, err := ReadPeerToken(sessionsDir, target.PID, target.MessagingSocketPath); err == nil && token != "" {
			authLine, err := EncodeAuthLine(token)
			if err != nil {
				return err
			}
			payload = append(payload, authLine...)
		}
	}
	frameLine, err := EncodeLine(frame)
	if err != nil {
		return err
	}
	payload = append(payload, frameLine...)
	if len(payload) > maxLineBytes {
		return fmt.Errorf("frame exceeds %d byte limit", maxLineBytes)
	}

	var dialer net.Dialer
	dialer.Timeout = sendTimeout
	conn, err := dialer.DialContext(ctx, "unix", target.MessagingSocketPath)
	if err != nil {
		return fmt.Errorf("connect to %s: %w", target.MessagingSocketPath, err)
	}
	defer func() { _ = conn.Close() }()

	_ = conn.SetWriteDeadline(time.Now().Add(sendTimeout))
	if _, err := conn.Write(payload); err != nil {
		return fmt.Errorf("write to %s: %w", target.MessagingSocketPath, err)
	}

	if runtime.GOOS == "darwin" {
		select {
		case <-time.After(macosCloseDelay):
		case <-ctx.Done():
		}
	}
	return nil
}

// DefaultFromMode returns the sender permission mode declared on outbound frames.
// Defaults to "prompting"; set COMMS_FROM_MODE=bypass only when the sender runs in bypass mode.
func DefaultFromMode() string {
	if os.Getenv("COMMS_FROM_MODE") == "bypass" {
		return "bypass"
	}
	return "prompting"
}

// SendUserMessage constructs a peerProtocol:1 UserFrame (wrapped in <cross-session-message>) and delivers it.
func SendUserMessage(ctx context.Context, sessionsDir string, from SessionRecord, target SessionRecord, text, priority string) (string, error) {
	msgID, err := GenerateUUID()
	if err != nil {
		return "", err
	}
	if priority == "" {
		priority = "next"
	}
	wrapped := WrapCrossSessionMessage(from.PeerAddress(), from.SessionID, from.Name, DefaultFromMode(), text)
	frame := UserFrame{
		MsgV:     MessageVersion,
		MsgID:    msgID,
		Type:     "user",
		Message:  MessageContent{Role: "user", Content: wrapped},
		Priority: priority,
		From:     from.PeerAddress(),
	}
	if err := SendFrame(ctx, sessionsDir, target, frame); err != nil {
		return "", err
	}
	return msgID, nil
}
