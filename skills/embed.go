package skills

import _ "embed"

// CommsSkillMD is the canonical SKILL.md installed into agy and codex.
//
//go:embed comms/SKILL.md
var CommsSkillMD string

// AgyRulesMD is the plugin rule installed into ~/.gemini/config/plugins/comms/rules/AGENTS.md.
//
//go:embed agy/AGENTS.md
var AgyRulesMD string
