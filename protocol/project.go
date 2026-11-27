package protocol

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// ProjectInfo identifies the logical project (canonical git repository root, even across worktrees)
// and active branch for a session's working directory.
type ProjectInfo struct {
	Name       string `json:"name"`
	Root       string `json:"root"`
	Branch     string `json:"branch,omitempty"`
	IsWorktree bool   `json:"is_worktree,omitempty"`
}

// ResolveProject determines the canonical project root and branch for cwd.
// Linked git worktrees resolve to the same Root and Name as the main checkout.
// Non-git directories fall back to the cleaned directory path and basename.
func ResolveProject(cwd string) ProjectInfo {
	if cwd == "" {
		return ProjectInfo{}
	}
	clean := filepath.Clean(cwd)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		clean = resolved
	}

	info := ProjectInfo{
		Name: filepath.Base(clean),
		Root: clean,
	}

	fi, err := os.Stat(clean)
	if err != nil || !fi.IsDir() {
		return info
	}

	// Single git invocation for common-dir, toplevel, and current branch.
	out, err := exec.Command("git", "-C", clean, "rev-parse", "--git-common-dir", "--show-toplevel", "--abbrev-ref", "HEAD").Output()
	if err != nil {
		return info
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) < 2 {
		return info
	}

	commonDir := strings.TrimSpace(lines[0])
	topLevel := strings.TrimSpace(lines[1])
	if !filepath.IsAbs(commonDir) {
		commonDir = filepath.Join(clean, commonDir)
	}
	commonDir = filepath.Clean(commonDir)
	if resolved, err := filepath.EvalSymlinks(commonDir); err == nil {
		commonDir = resolved
	}
	if resolved, err := filepath.EvalSymlinks(topLevel); err == nil {
		topLevel = resolved
	}

	// For standard repos and worktrees, commonDir is <repo_root>/.git.
	repoRoot := commonDir
	if filepath.Base(commonDir) == ".git" {
		repoRoot = filepath.Dir(commonDir)
	}

	info.Root = repoRoot
	info.Name = filepath.Base(repoRoot)
	info.IsWorktree = topLevel != "" && topLevel != repoRoot
	if len(lines) >= 3 {
		branch := strings.TrimSpace(lines[2])
		if branch != "" && branch != "HEAD" {
			info.Branch = branch
		}
	}
	return info
}
