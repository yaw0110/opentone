package agent

import (
	_ "embed"
	"strings"
)

// The system prompt lives in prompt_zh.md so it can be tuned without touching code.
//
//go:embed prompt_zh.md
var systemPrompt string

// SystemPrompt is the text sent as the first message of every request.
func SystemPrompt() string { return strings.TrimSpace(systemPrompt) }
