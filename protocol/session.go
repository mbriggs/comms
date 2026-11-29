package protocol

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
)

// DefaultSessionsDir returns Claude Code's local session registry directory (~/.claude/sessions).
func DefaultSessionsDir() (string, error) {
	if env := os.Getenv("COMMS_CLAUDE_SESSIONS_DIR"); env != "" {
		return env, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home dir: %w", err)
	}
	return filepath.Join(home, ".claude", "sessions"), nil
}

// DefaultSocksDir returns the canonical Unix domain socket directory (/tmp/cc-socks).
func DefaultSocksDir() string {
	if env := os.Getenv("COMMS_SOCKS_DIR"); env != "" {
		return env
	}
	return "/tmp/cc-socks"
}

// SessionRecord mirrors Claude Code's ~/.claude/sessions/<pid>.json schema (peerProtocol: 1).
type SessionRecord struct {
	PID                 int      `json:"pid"`
	SessionID           string   `json:"sessionId"`
	CWD                 string   `json:"cwd"`
	StartedAt           int64    `json:"startedAt"`
	ProcStart           string   `json:"procStart,omitempty"`
	Version             string   `json:"version,omitempty"`
	PeerProtocol        int      `json:"peerProtocol"`
	PeerFeatures        []string `json:"peerFeatures,omitempty"`
	Kind                string   `json:"kind"`
	Entrypoint          string   `json:"entrypoint"`
	PIDDomain           string   `json:"pidDomain,omitempty"`
	MessagingSocketPath string   `json:"messagingSocketPath"`
	Name                string   `json:"name"`
	NameSource          string   `json:"nameSource,omitempty"`
	NameSince           int64    `json:"nameSince,omitempty"`
	Status              string   `json:"status"`
	UpdatedAt           int64    `json:"updatedAt"`
	StatusUpdatedAt     int64    `json:"statusUpdatedAt"`
	State               string   `json:"state,omitempty"`
	Detail              string   `json:"detail,omitempty"`
	DetailSource        string   `json:"detailSource,omitempty"` // "prompt" or "explicit"
	Tempo               string   `json:"tempo,omitempty"`        // "active", "idle", or "blocked"
	Needs               string   `json:"needs,omitempty"`
	Harness             string   `json:"harness,omitempty"`
}

// EffectiveHarness returns the harness name ("claude", "agy", "codex", etc.).
func (s SessionRecord) EffectiveHarness() string {
	if s.Harness != "" {
		return s.Harness
	}
	return "claude"
}

// PeerAddress returns the canonical uds: address for this session.
func (s SessionRecord) PeerAddress() string {
	if s.MessagingSocketPath == "" {
		return ""
	}
	return "uds:" + s.MessagingSocketPath
}

// KeyRecord matches Claude Code's <pid>.<sha256(socketPath)>.key file.
type KeyRecord struct {
	PeerToken string `json:"peerToken"`
	ProcStart string `json:"procStart,omitempty"`
	PIDDomain string `json:"pidDomain,omitempty"`
}

// KeyFileName computes Claude Code's exact key filename: <pid>.<sha256(socketPath)>.key.
func KeyFileName(pid int, socketPath string) string {
	sum := sha256.Sum256([]byte(socketPath))
	return fmt.Sprintf("%d.%x.key", pid, sum)
}

// GenerateToken returns a 32-char lowercase hex token (16 random bytes).
func GenerateToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// GenerateUUID returns a random UUID v4 string.
func GenerateUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate uuid: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// DeriveName produces a short human-readable peer name like "comms-a4" from cwd.
func DeriveName(cwd, harness string) string {
	base := filepath.Base(cwd)
	if base == "" || base == "." || base == "/" {
		base = harness
	}
	if base == "" {
		base = "agent"
	}
	var suffix [1]byte
	_, _ = rand.Read(suffix[:])
	// Sanitize to safe slug chars.
	var clean strings.Builder
	for _, r := range strings.ToLower(base) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			clean.WriteRune(r)
		}
	}
	slug := clean.String()
	if slug == "" {
		slug = "agent"
	}
	return fmt.Sprintf("%s-%02x", slug, suffix[0])
}

// PIDDomain returns the OS pidDomain string used by Claude Code ("darwin", "linux", etc.).
func PIDDomain() string {
	return runtime.GOOS
}

// ProcessStart returns `LC_ALL=C TZ=UTC ps -o lstart= -p <pid>` trimmed,
// matching Claude Code's exact UTC procStart verification format.
func ProcessStart(pid int) string {
	cmd := exec.Command("ps", "-o", "lstart=", "-p", strconv.Itoa(pid))
	cmd.Env = append(os.Environ(), "LC_ALL=C", "TZ=UTC")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// ProcessAlive checks whether a process with the given PID currently exists.
func ProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// ProcessMatches verifies that pid is alive and, if expectedStart is non-empty,
// matches the process's UTC start time to guard against OS PID reuse.
func ProcessMatches(pid int, expectedStart string) bool {
	if !ProcessAlive(pid) {
		return false
	}
	if expectedStart == "" {
		return true
	}
	actual := ProcessStart(pid)
	if actual == "" {
		return true
	}
	return actual == expectedStart
}

// UpdateSession holds an exclusive flock on <sessionsDir>/<pid>.lock while
// reading, mutating, and atomically writing <sessionsDir>/<pid>.json.
func UpdateSession(sessionsDir string, pid int, mutate func(*SessionRecord)) (SessionRecord, error) {
	if err := os.MkdirAll(sessionsDir, 0o700); err != nil {
		return SessionRecord{}, fmt.Errorf("create sessions dir: %w", err)
	}
	lockPath := filepath.Join(sessionsDir, fmt.Sprintf("%d.lock", pid))
	lockFile, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return SessionRecord{}, fmt.Errorf("open session lock: %w", err)
	}
	defer func() { _ = lockFile.Close() }()
	if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX); err != nil {
		return SessionRecord{}, fmt.Errorf("lock session: %w", err)
	}
	defer func() { _ = syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN) }()

	rec, err := ReadSession(sessionsDir, pid)
	if err != nil {
		return SessionRecord{}, err
	}
	mutate(&rec)
	if err := WriteSession(sessionsDir, rec); err != nil {
		return SessionRecord{}, err
	}
	return rec, nil
}

// WriteSession atomically writes ~/.claude/sessions/<pid>.json.
func WriteSession(sessionsDir string, rec SessionRecord) error {
	if err := os.MkdirAll(sessionsDir, 0o700); err != nil {
		return fmt.Errorf("create sessions dir: %w", err)
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("marshal session record: %w", err)
	}
	target := filepath.Join(sessionsDir, fmt.Sprintf("%d.json", rec.PID))
	return atomicWriteFile(target, data, 0o644)
}

// WriteKey atomically writes ~/.claude/sessions/<pid>.<sha256>.key with mode 0600.
func WriteKey(sessionsDir string, pid int, socketPath string, key KeyRecord) error {
	if err := os.MkdirAll(sessionsDir, 0o700); err != nil {
		return fmt.Errorf("create sessions dir: %w", err)
	}
	data, err := json.Marshal(key)
	if err != nil {
		return fmt.Errorf("marshal key record: %w", err)
	}
	target := filepath.Join(sessionsDir, KeyFileName(pid, socketPath))
	return atomicWriteFile(target, data, 0o600)
}

// RemoveSessionFiles cleans up <pid>.json, <pid>.lock, and <pid>.<sha256>.key on exit.
func RemoveSessionFiles(sessionsDir string, pid int, socketPath string) {
	_ = os.Remove(filepath.Join(sessionsDir, fmt.Sprintf("%d.json", pid)))
	_ = os.Remove(filepath.Join(sessionsDir, fmt.Sprintf("%d.lock", pid)))
	if socketPath != "" {
		_ = os.Remove(filepath.Join(sessionsDir, KeyFileName(pid, socketPath)))
	}
}

// ReadSession reads a single <pid>.json record.
func ReadSession(sessionsDir string, pid int) (SessionRecord, error) {
	path := filepath.Join(sessionsDir, fmt.Sprintf("%d.json", pid))
	data, err := os.ReadFile(path)
	if err != nil {
		return SessionRecord{}, err
	}
	var rec SessionRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return SessionRecord{}, fmt.Errorf("parse %s: %w", path, err)
	}
	return rec, nil
}

// ReadPeerToken loads the peerToken for a target session if its .key file exists.
func ReadPeerToken(sessionsDir string, pid int, socketPath string) (string, error) {
	path := filepath.Join(sessionsDir, KeyFileName(pid, socketPath))
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var key KeyRecord
	if err := json.Unmarshal(data, &key); err != nil {
		return "", fmt.Errorf("parse key file: %w", err)
	}
	return key.PeerToken, nil
}

// ListLiveSessions returns all active peer sessions in sessionsDir whose process and socket exist.
func ListLiveSessions(sessionsDir string) ([]SessionRecord, error) {
	entries, err := os.ReadDir(sessionsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read sessions dir: %w", err)
	}

	var live []SessionRecord
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		pidStr := strings.TrimSuffix(name, ".json")
		pid, err := strconv.Atoi(pidStr)
		if err != nil || pid <= 0 {
			continue
		}
		if !ProcessAlive(pid) {
			continue
		}
		rec, err := ReadSession(sessionsDir, pid)
		if err != nil || rec.MessagingSocketPath == "" {
			continue
		}
		if !ProcessMatches(pid, rec.ProcStart) {
			continue
		}
		if _, err := os.Stat(rec.MessagingSocketPath); err != nil {
			continue
		}
		live = append(live, rec)
	}

	sort.Slice(live, func(i, j int) bool {
		return live[i].StartedAt > live[j].StartedAt
	})
	return live, nil
}

// ResolveTarget finds a live peer session by uds:<path>, @name, name, sessionId, or PID.
func ResolveTarget(sessionsDir, target string) (SessionRecord, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		return SessionRecord{}, errors.New("empty target")
	}

	live, err := ListLiveSessions(sessionsDir)
	if err != nil {
		return SessionRecord{}, err
	}

	if sockPath, ok := strings.CutPrefix(target, "uds:"); ok {
		for _, s := range live {
			if s.MessagingSocketPath == sockPath {
				return s, nil
			}
		}
		// Allow direct uds: address even if not in registry, as long as socket exists.
		if _, err := os.Stat(sockPath); err == nil {
			return SessionRecord{MessagingSocketPath: sockPath}, nil
		}
		return SessionRecord{}, fmt.Errorf("no live peer at %s", target)
	}

	nameQuery := strings.TrimPrefix(target, "@")
	var matches []SessionRecord
	for _, s := range live {
		if strings.EqualFold(s.Name, nameQuery) ||
			s.SessionID == nameQuery ||
			strconv.Itoa(s.PID) == nameQuery {
			matches = append(matches, s)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		return SessionRecord{}, fmt.Errorf("ambiguous target %q (%d matching sessions); specify uds:<socket> or sessionId", target, len(matches))
	}

	// Prefix match on sessionId as fallback.
	for _, s := range live {
		if len(nameQuery) >= 6 && strings.HasPrefix(s.SessionID, nameQuery) {
			matches = append(matches, s)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	return SessionRecord{}, fmt.Errorf("peer %q not found among %d live sessions", target, len(live))
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".comms-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
