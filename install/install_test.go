package install

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallIdempotentAndPreservesSymlinks(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	dots := filepath.Join(home, "dots")
	codexDir := filepath.Join(home, ".codex")
	if err := os.MkdirAll(dots, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(codexDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Simulate symlinked ~/.codex/hooks.json, ~/.codex/config.toml, and ~/.claude/settings.json.
	claudeDir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	realHooks := filepath.Join(dots, "hooks.json")
	realConfig := filepath.Join(dots, "config.toml")
	realClaudeSettings := filepath.Join(dots, "claude-settings.json")
	initialHooks := `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"rex session-start"}]}]}}`
	initialConfig := "[features]\nhooks = true\n"
	initialClaude := `{"model":"opus","hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"rex claude"}]}]}}`
	if err := os.WriteFile(realHooks, []byte(initialHooks), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(realConfig, []byte(initialConfig), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(realClaudeSettings, []byte(initialClaude), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realHooks, filepath.Join(codexDir, "hooks.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realConfig, filepath.Join(codexDir, "config.toml")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realClaudeSettings, filepath.Join(claudeDir, "settings.json")); err != nil {
		t.Fatal(err)
	}

	opts := Options{HomeDir: home, BinPath: "/usr/local/bin/comms"}
	if _, err := Install(opts); err != nil {
		t.Fatalf("first Install: %v", err)
	}
	// Run twice to verify idempotency.
	if _, err := Install(opts); err != nil {
		t.Fatalf("second Install: %v", err)
	}

	// Symlinks must still be symlinks.
	fi, err := os.Lstat(filepath.Join(codexDir, "hooks.json"))
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("hooks.json symlink was clobbered")
	}
	fi, err = os.Lstat(filepath.Join(codexDir, "config.toml"))
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("config.toml symlink was clobbered")
	}
	fi, err = os.Lstat(filepath.Join(claudeDir, "settings.json"))
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("claude settings.json symlink was clobbered")
	}

	// Claude settings.json must preserve model + SessionStart and have exactly 1 UserPromptSubmit comms hook.
	claudeData, err := os.ReadFile(realClaudeSettings)
	if err != nil {
		t.Fatal(err)
	}
	var claudeParsed map[string]any
	if err := json.Unmarshal(claudeData, &claudeParsed); err != nil {
		t.Fatal(err)
	}
	if claudeParsed["model"] != "opus" {
		t.Fatalf("claude model key lost: %+v", claudeParsed)
	}
	ups := claudeParsed["hooks"].(map[string]any)["UserPromptSubmit"].([]any)
	if len(ups) != 1 {
		t.Fatalf("expected 1 UserPromptSubmit hook, got %d: %s", len(ups), string(claudeData))
	}

	// Existing rex hook must be preserved and comms hook must not be duplicated.
	hooksData, err := os.ReadFile(realHooks)
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(hooksData, &parsed); err != nil {
		t.Fatal(err)
	}
	ss := parsed["hooks"].(map[string]any)["SessionStart"].([]any)
	if len(ss) != 2 {
		t.Fatalf("expected 2 SessionStart hooks (rex + comms), got %d: %s", len(ss), string(hooksData))
	}

	// config.toml must have exactly one [mcp_servers.comms] section with portable command="comms" (symlinked dotfile).
	cfgData, err := os.ReadFile(realConfig)
	if err != nil {
		t.Fatal(err)
	}
	if count := strings.Count(string(cfgData), "[mcp_servers.comms]"); count != 1 {
		t.Fatalf("expected 1 [mcp_servers.comms] section, got %d:\n%s", count, string(cfgData))
	}
	if !strings.Contains(string(cfgData), `command = "comms"`) {
		t.Fatalf("expected portable command = \"comms\" in symlinked config.toml:\n%s", string(cfgData))
	}
	if strings.Contains(string(hooksData), "/usr/local/bin/comms") {
		t.Fatalf("expected portable comms command in symlinked hooks.json:\n%s", string(hooksData))
	}
	if strings.Contains(string(claudeData), "/usr/local/bin/comms") {
		t.Fatalf("expected portable comms command in symlinked claude settings.json:\n%s", string(claudeData))
	}

	// Agy plugin files must all exist.
	for _, rel := range []string{
		".gemini/config/plugins/comms/plugin.json",
		".gemini/config/plugins/comms/mcp_config.json",
		".gemini/config/plugins/comms/hooks.json",
		".gemini/config/plugins/comms/rules/AGENTS.md",
		".gemini/config/plugins/comms/skills/comms/SKILL.md",
		".codex/skills/comms/SKILL.md",
	} {
		if _, err := os.Stat(filepath.Join(home, rel)); err != nil {
			t.Fatalf("missing installed file %s: %v", rel, err)
		}
	}
	rulesData, err := os.ReadFile(filepath.Join(home, ".gemini/config/plugins/comms/rules/AGENTS.md"))
	if err != nil || !strings.Contains(string(rulesData), "/usr/local/bin/comms watch --once --agy") {
		t.Fatalf("unexpected agy rules/AGENTS.md: %q (err=%v)", string(rulesData), err)
	}
}
