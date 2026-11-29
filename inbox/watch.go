package inbox

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/mbriggs/comms/protocol"
)

func (s *Store) watchPIDPath(mcpPID int) string {
	return filepath.Join(s.watchDir(), fmt.Sprintf("%d.pid", mcpPID))
}

func (s *Store) watchArmedPath(mcpPID int) string {
	return filepath.Join(s.watchDir(), fmt.Sprintf("%d.armed", mcpPID))
}

// AcquireWatch marks mcpPID as watch-armed and records watcherPID as the active watcher.
// Call the returned release function when the watcher exits.
func (s *Store) AcquireWatch(mcpPID, watcherPID int) (func(), error) {
	if err := os.MkdirAll(s.watchDir(), 0o700); err != nil {
		return nil, fmt.Errorf("create watch dir: %w", err)
	}
	if err := os.WriteFile(s.watchArmedPath(mcpPID), nil, 0o600); err != nil {
		return nil, fmt.Errorf("write watch armed marker: %w", err)
	}
	pidPath := s.watchPIDPath(mcpPID)
	procStart := protocol.ProcessStart(watcherPID)
	payload := fmt.Sprintf("%d\n%s\n", watcherPID, procStart)
	if err := atomicWriteFile(pidPath, []byte(payload), 0o600); err != nil {
		return nil, fmt.Errorf("write watch pid: %w", err)
	}
	release := func() {
		data, err := os.ReadFile(pidPath)
		if err != nil {
			return
		}
		firstLine, _, _ := strings.Cut(string(data), "\n")
		if strings.TrimSpace(firstLine) == strconv.Itoa(watcherPID) {
			_ = os.Remove(pidPath)
		}
	}
	return release, nil
}

// WatchState reports whether mcpPID has ever armed a watcher and whether a watcher process is currently alive.
func (s *Store) WatchState(mcpPID int) (armed bool, active bool) {
	if _, err := os.Stat(s.watchArmedPath(mcpPID)); err == nil {
		armed = true
	}
	pidPath := s.watchPIDPath(mcpPID)
	data, err := os.ReadFile(pidPath)
	if err != nil {
		return armed, false
	}
	firstLine, rest, _ := strings.Cut(string(data), "\n")
	pid, err := strconv.Atoi(strings.TrimSpace(firstLine))
	procStart := strings.TrimSpace(rest)
	if err != nil || pid <= 0 || !protocol.ProcessMatches(pid, procStart) {
		_ = os.Remove(pidPath)
		return armed, false
	}
	return armed, true
}

func (s *Store) removeWatchFiles(mcpPID int) {
	_ = os.Remove(s.watchPIDPath(mcpPID))
	_ = os.Remove(s.watchArmedPath(mcpPID))
}

func (s *Store) pruneWatch() {
	entries, err := os.ReadDir(s.watchDir())
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		var rawPID string
		switch {
		case strings.HasSuffix(name, ".pid"):
			rawPID = strings.TrimSuffix(name, ".pid")
		case strings.HasSuffix(name, ".armed"):
			rawPID = strings.TrimSuffix(name, ".armed")
		default:
			continue
		}
		mcpPID, err := strconv.Atoi(rawPID)
		if err != nil || !protocol.ProcessAlive(mcpPID) {
			_ = os.Remove(filepath.Join(s.watchDir(), name))
		}
	}
}
