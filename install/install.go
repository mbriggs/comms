package install

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mbriggs/comms/skills"
)

// Options configures where comms installs its harness integrations.
type Options struct {
	HomeDir string
	BinPath string
	DryRun  bool
}

// Install configures Antigravity (agy) and Codex CLI globally so comms appears native in both.
// Claude Code requires no installation because comms speaks its native peerProtocol:1 UDS format.
func Install(opts Options) ([]string, error) {
	if opts.HomeDir == "" {
		return nil, errors.New("HomeDir is required")
	}
	if opts.BinPath == "" {
		return nil, errors.New("BinPath is required")
	}

	var actions []string

	agyActions, err := installAgy(opts)
	if err != nil {
		return nil, fmt.Errorf("install agy plugin: %w", err)
	}
	actions = append(actions, agyActions...)

	codexActions, err := installCodex(opts)
	if err != nil {
		return nil, fmt.Errorf("install codex integration: %w", err)
	}
	actions = append(actions, codexActions...)

	claudeActions, err := installClaude(opts)
	if err != nil {
		return nil, fmt.Errorf("install claude hook: %w", err)
	}
	actions = append(actions, claudeActions...)
	return actions, nil
}

func installAgy(opts Options) ([]string, error) {
	pluginRoot := filepath.Join(opts.HomeDir, ".gemini", "config", "plugins", "comms")
	files := map[string]string{
		filepath.Join(pluginRoot, "plugin.json"):                 mustJSON(map[string]any{"name": "comms", "version": "0.1.0"}),
		filepath.Join(pluginRoot, "mcp_config.json"):             agyMCPConfig(opts.BinPath),
		filepath.Join(pluginRoot, "hooks.json"):                  agyHooksConfig(opts.BinPath),
		filepath.Join(pluginRoot, "rules", "AGENTS.md"):          agyRulesContent(opts.BinPath),
		filepath.Join(pluginRoot, "skills", "comms", "SKILL.md"): skills.CommsSkillMD,
	}

	var actions []string
	for path, content := range files {
		if opts.DryRun {
			actions = append(actions, fmt.Sprintf("[dry-run] write %s", path))
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return nil, err
		}
		actions = append(actions, fmt.Sprintf("agy: wrote %s", path))
	}
	return actions, nil
}

func agyRulesContent(binPath string) string {
	return strings.ReplaceAll(skills.AgyRulesMD, "`comms watch --once --agy`", fmt.Sprintf("`%s watch --once --agy`", binPath))
}

func agyMCPConfig(binPath string) string {
	return mustJSON(map[string]any{
		"mcpServers": map[string]any{
			"comms": map[string]any{
				"command": binPath,
				"args":    []string{"mcp", "--harness", "agy"},
			},
		},
	})
}

func agyHooksConfig(binPath string) string {
	hookCmd := func(event string) map[string]any {
		return map[string]any{
			"type":    "command",
			"command": fmt.Sprintf("%q hook agy %s", binPath, event),
			"timeout": 5,
		}
	}
	return mustJSON(map[string]any{
		"comms": map[string]any{
			"SessionStart":  []any{hookCmd("session-start")},
			"PreInvocation": []any{hookCmd("pre-invocation")},
			"Stop":          []any{hookCmd("stop")},
		},
	})
}

func installCodex(opts Options) ([]string, error) {
	codexDir := filepath.Join(opts.HomeDir, ".codex")
	var actions []string

	// 1. Skill
	skillPath := filepath.Join(codexDir, "skills", "comms", "SKILL.md")
	if opts.DryRun {
		actions = append(actions, fmt.Sprintf("[dry-run] write %s", skillPath))
	} else {
		if err := os.MkdirAll(filepath.Dir(skillPath), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(skillPath, []byte(skills.CommsSkillMD), 0o644); err != nil {
			return nil, err
		}
		actions = append(actions, fmt.Sprintf("codex: wrote %s", skillPath))
	}

	// 2. Hooks (~/.codex/hooks.json, preserving symlinks and existing hooks)
	hooksPath := resolveSymlinkTarget(filepath.Join(codexDir, "hooks.json"))
	if err := mergeCodexHooks(hooksPath, opts.BinPath, opts.DryRun); err != nil {
		return nil, fmt.Errorf("merge %s: %w", hooksPath, err)
	}
	if opts.DryRun {
		actions = append(actions, fmt.Sprintf("[dry-run] update %s", hooksPath))
	} else {
		actions = append(actions, fmt.Sprintf("codex: updated %s", hooksPath))
	}

	// 3. MCP server in ~/.codex/config.toml (preserving symlinks and existing sections)
	configPath := resolveSymlinkTarget(filepath.Join(codexDir, "config.toml"))
	if err := mergeCodexConfigTOML(configPath, opts.BinPath, opts.DryRun); err != nil {
		return nil, fmt.Errorf("merge %s: %w", configPath, err)
	}
	if opts.DryRun {
		actions = append(actions, fmt.Sprintf("[dry-run] update %s", configPath))
	} else {
		actions = append(actions, fmt.Sprintf("codex: updated %s", configPath))
	}

	return actions, nil
}

func mergeCodexHooks(path, binPath string, dryRun bool) error {
	doc := map[string]any{"hooks": map[string]any{}}
	if data, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(data))) > 0 {
		if err := json.Unmarshal(data, &doc); err != nil {
			return fmt.Errorf("parse existing hooks.json: %w", err)
		}
	}

	hooksMap, ok := doc["hooks"].(map[string]any)
	if !ok || hooksMap == nil {
		hooksMap = map[string]any{}
		doc["hooks"] = hooksMap
	}

	events := map[string]string{
		"SessionStart":     "session-start",
		"UserPromptSubmit": "user-prompt-submit",
		"Stop":             "stop",
	}

	for eventName, subEvent := range events {
		cmd := fmt.Sprintf("%q hook codex %s", binPath, subEvent)
		entry := map[string]any{
			"hooks": []any{
				map[string]any{
					"type":    "command",
					"command": cmd,
					"timeout": 5,
				},
			},
		}

		var list []any
		if existing, ok := hooksMap[eventName].([]any); ok {
			// Remove any prior comms hook entry for idempotency while preserving other hooks (e.g. rex).
			for _, item := range existing {
				if isCommsHookEntry(item) {
					continue
				}
				list = append(list, item)
			}
		}
		list = append(list, entry)
		hooksMap[eventName] = list
	}

	if dryRun {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(mustJSON(doc)), 0o644)
}

func isCommsHookEntry(item any) bool {
	m, ok := item.(map[string]any)
	if !ok {
		return false
	}
	hs, ok := m["hooks"].([]any)
	if !ok {
		return false
	}
	for _, h := range hs {
		hm, ok := h.(map[string]any)
		if !ok {
			continue
		}
		if cmd, ok := hm["command"].(string); ok &&
			(strings.Contains(cmd, "hook codex ") || strings.Contains(cmd, "hook claude ")) {
			return true
		}
	}
	return false
}

func installClaude(opts Options) ([]string, error) {
	settingsPath := resolveSymlinkTarget(filepath.Join(opts.HomeDir, ".claude", "settings.json"))
	doc := map[string]any{}
	if data, err := os.ReadFile(settingsPath); err == nil && len(strings.TrimSpace(string(data))) > 0 {
		if err := json.Unmarshal(data, &doc); err != nil {
			return nil, fmt.Errorf("parse %s: %w", settingsPath, err)
		}
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	hooksMap, ok := doc["hooks"].(map[string]any)
	if !ok || hooksMap == nil {
		hooksMap = map[string]any{}
		doc["hooks"] = hooksMap
	}

	cmd := fmt.Sprintf("%q hook claude user-prompt-submit", opts.BinPath)
	entry := map[string]any{
		"hooks": []any{
			map[string]any{
				"type":    "command",
				"command": cmd,
				"timeout": 5,
			},
		},
	}

	var list []any
	if existing, ok := hooksMap["UserPromptSubmit"].([]any); ok {
		for _, item := range existing {
			if isCommsHookEntry(item) {
				continue
			}
			list = append(list, item)
		}
	}
	list = append(list, entry)
	hooksMap["UserPromptSubmit"] = list

	if opts.DryRun {
		return []string{fmt.Sprintf("[dry-run] update %s (add UserPromptSubmit task-detail hook)", settingsPath)}, nil
	}
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(settingsPath, []byte(mustJSON(doc)), 0o644); err != nil {
		return nil, err
	}
	return []string{fmt.Sprintf("claude: updated %s (added UserPromptSubmit task-detail hook)", settingsPath)}, nil
}

func mergeCodexConfigTOML(path, binPath string, dryRun bool) error {
	var existing string
	if data, err := os.ReadFile(path); err == nil {
		existing = string(data)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	section := fmt.Sprintf("[mcp_servers.comms]\ncommand = %q\nargs = [\"mcp\", \"--harness\", \"codex\"]\n", binPath)
	updated := upsertTOMLSection(existing, "[mcp_servers.comms]", section)

	if dryRun {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(updated), 0o644)
}

func upsertTOMLSection(doc, header, newSection string) string {
	lines := strings.Split(doc, "\n")
	start := -1
	end := len(lines)
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if start == -1 {
			if trimmed == header {
				start = i
			}
		} else if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			end = i
			break
		}
	}

	if start != -1 {
		before := strings.TrimRight(strings.Join(lines[:start], "\n"), "\n")
		after := strings.TrimLeft(strings.Join(lines[end:], "\n"), "\n")
		var parts []string
		if before != "" {
			parts = append(parts, before)
		}
		parts = append(parts, strings.TrimRight(newSection, "\n"))
		if after != "" {
			parts = append(parts, after)
		}
		return strings.Join(parts, "\n\n") + "\n"
	}

	trimmed := strings.TrimRight(doc, "\n")
	if trimmed == "" {
		return newSection
	}
	return trimmed + "\n\n" + newSection
}

// resolveSymlinkTarget follows symlinks so edits update the underlying file rather than clobbering the symlink.
func resolveSymlinkTarget(path string) string {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return path
	}
	return resolved
}

func mustJSON(v any) string {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		panic(err)
	}
	return string(b) + "\n"
}
