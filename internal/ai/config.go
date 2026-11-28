package ai

import (
	"os"
	"strings"
	"time"
)

const (
	DefaultBaseURL = "https://api.openai.com/v1"
	DefaultModel   = "gpt-4o-mini"
	DefaultTimeout = 20 * time.Second
)

// Config configures OpenAI-compatible LLM integration for GatePilot's Planner and Synthesizer.
// When APIKey is empty, GatePilot automatically falls back to deterministic rule-based execution.
type Config struct {
	BaseURL string
	APIKey  string
	Model   string
	Timeout time.Duration
}

// LoadConfig reads GATEPILOT_LLM_* environment variables with safe defaults.
func LoadConfig() Config {
	baseURL := strings.TrimRight(strings.TrimSpace(os.Getenv("GATEPILOT_LLM_BASE_URL")), "/")
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	model := strings.TrimSpace(os.Getenv("GATEPILOT_LLM_MODEL"))
	if model == "" {
		model = DefaultModel
	}
	return Config{
		BaseURL: baseURL,
		APIKey:  strings.TrimSpace(os.Getenv("GATEPILOT_LLM_API_KEY")),
		Model:   model,
		Timeout: DefaultTimeout,
	}
}

// Enabled reports whether an external OpenAI-compatible API key is configured.
func (c Config) Enabled() bool {
	return strings.TrimSpace(c.APIKey) != ""
}
