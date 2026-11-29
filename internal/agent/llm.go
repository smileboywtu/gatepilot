package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/smileboywtu/gatepilot/internal/netproxy"
)

const (
	ProviderOpenAI    = "openai"
	ProviderAnthropic = "anthropic"

	DefaultOpenAIBaseURL      = "https://api.openai.com/v1"
	DefaultOpenAIModel        = "gpt-4o-mini"
	DefaultAnthropicBaseURL   = "https://api.anthropic.com"
	DefaultAnthropicModel     = "claude-3-5-sonnet-latest"
	DefaultAnthropicVersion   = "2023-06-01"
	DefaultMaxTokens          = 0     // 0 = omit max_tokens (follow model default on OpenAI)
	DefaultAnthropicMaxTokens = 32768 // Anthropic Messages API requires max_tokens; used when MaxTokens == 0
	DefaultContextWindow      = 128000
	DefaultLLMTimeout         = 5 * time.Minute

	ReasoningEffortDefault = "default"
	ReasoningEffortOff     = "off"
	ReasoningEffortLow     = "low"
	ReasoningEffortMedium  = "medium"
	ReasoningEffortHigh    = "high"
	ReasoningEffortMax     = "max"
)

// ErrLLMNotConfigured is returned when no API key is configured for the LLM client.
var ErrLLMNotConfigured = errors.New("请先在「LLM 配置」页面配置可用的模型 API Key")

// LLMConfig holds model provider configuration.
// APIKey is excluded from JSON serialization via `json:"-"` so GET endpoints never leak raw secrets.
type LLMConfig struct {
	Provider        string `json:"provider"` // "openai" | "anthropic"
	BaseURL         string `json:"base_url"`
	APIKey          string `json:"-"`
	ProxyURL        string `json:"proxy_url,omitempty"`
	Model           string `json:"model"`
	MaxTokens       int    `json:"max_tokens"`
	ContextWindow   int    `json:"context_window,omitempty"`
	ThinkingEnabled bool   `json:"thinking_enabled"`
	ReasoningEffort string `json:"reasoning_effort,omitempty"` // "default" | "off" | "low" | "medium" | "high" | "max"
	Configured      bool   `json:"configured"`
}

// MaskAPIKey returns a safe display mask of a secret API key (never the raw secret).
func MaskAPIKey(raw string) string {
	key := strings.TrimSpace(raw)
	if key == "" {
		return ""
	}
	if len(key) <= 8 {
		return "****"
	}
	return key[:4] + "..." + key[len(key)-4:]
}

// MaskedKey returns a safe display mask of the configured API key (never the raw secret).
func (c LLMConfig) MaskedKey() string {
	return MaskAPIKey(c.APIKey)
}

// NormalizeReasoningEffort canonicalizes a reasoning effort string.
// "default" (or empty when thinking is disabled) omits thinking/reasoning parameters from API payloads.
func NormalizeReasoningEffort(effort string, thinkingEnabled bool) string {
	e := strings.ToLower(strings.TrimSpace(effort))
	switch e {
	case ReasoningEffortDefault, ReasoningEffortOff, ReasoningEffortLow, ReasoningEffortMedium, ReasoningEffortHigh, ReasoningEffortMax:
		return e
	default:
		if thinkingEnabled {
			return ReasoningEffortMedium
		}
		return ReasoningEffortDefault
	}
}

// Normalize fills in provider defaults and computes Configured.
func (c LLMConfig) Normalize() LLMConfig {
	out := c
	out.Provider = strings.ToLower(strings.TrimSpace(out.Provider))
	if out.Provider == "" {
		out.Provider = ProviderOpenAI
	}
	out.APIKey = strings.TrimSpace(out.APIKey)
	out.BaseURL = strings.TrimRight(strings.TrimSpace(out.BaseURL), "/")
	out.ProxyURL = strings.TrimSpace(out.ProxyURL)
	out.Model = strings.TrimSpace(out.Model)

	switch out.Provider {
	case ProviderAnthropic:
		if out.BaseURL == "" {
			out.BaseURL = DefaultAnthropicBaseURL
		}
		if out.Model == "" {
			out.Model = DefaultAnthropicModel
		}
	default:
		if out.BaseURL == "" {
			out.BaseURL = DefaultOpenAIBaseURL
		}
		if out.Model == "" {
			out.Model = DefaultOpenAIModel
		}
	}

	if out.MaxTokens < 0 {
		out.MaxTokens = 0
	}
	if out.ContextWindow <= 0 {
		out.ContextWindow = DefaultContextWindow
	}
	out.ReasoningEffort = NormalizeReasoningEffort(out.ReasoningEffort, out.ThinkingEnabled)
	if out.ReasoningEffort == ReasoningEffortDefault || out.ReasoningEffort == ReasoningEffortOff {
		out.ThinkingEnabled = false
	}
	out.Configured = out.APIKey != ""
	return out
}

// LoadLLMConfigFromEnv reads GATEPILOT_LLM_* environment variables with safe defaults.
func LoadLLMConfigFromEnv() LLMConfig {
	maxTokens := DefaultMaxTokens
	if raw := strings.TrimSpace(os.Getenv("GATEPILOT_LLM_MAX_TOKENS")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v >= 0 {
			maxTokens = v
		}
	}
	contextWindow := DefaultContextWindow
	if raw := strings.TrimSpace(os.Getenv("GATEPILOT_LLM_CONTEXT_WINDOW")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			contextWindow = v
		}
	}
	cfg := LLMConfig{
		Provider:      os.Getenv("GATEPILOT_LLM_PROVIDER"),
		BaseURL:       os.Getenv("GATEPILOT_LLM_BASE_URL"),
		APIKey:        os.Getenv("GATEPILOT_LLM_API_KEY"),
		Model:         os.Getenv("GATEPILOT_LLM_MODEL"),
		MaxTokens:     maxTokens,
		ContextWindow: contextWindow,
	}
	return cfg.Normalize()
}

// ToolDefinition describes a callable tool in JSON Schema format.
type ToolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// ToolCall represents a model-requested invocation of a tool.
type ToolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"` // JSON object string
}

// Message is a single turn in a tool-calling conversation.
type Message struct {
	Role             string     `json:"role"` // "system" | "user" | "assistant" | "tool"
	Content          string     `json:"content,omitempty"`
	ReasoningContent string     `json:"reasoning_content,omitempty"`
	ToolCalls        []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string     `json:"tool_call_id,omitempty"`
	Name             string     `json:"name,omitempty"`
}

// ChatRequest is the provider-agnostic input for ChatWithTools.
type ChatRequest struct {
	SystemPrompt  string
	Messages      []Message
	Tools         []ToolDefinition
	Temperature   float64
	MaxTokens     int
	OnStreamDelta func(kind, delta string)
}

// TokenUsage tracks token consumption reported by the LLM provider.
type TokenUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// ChatResponse is the provider-agnostic result of ChatWithTools.
type ChatResponse struct {
	Content          string     `json:"content"`
	ReasoningContent string     `json:"reasoning_content,omitempty"`
	ToolCalls        []ToolCall `json:"tool_calls,omitempty"`
	FinishReason     string     `json:"finish_reason,omitempty"`
	Usage            TokenUsage `json:"usage,omitempty"`
}

// LLMClient abstracts tool-calling chat completion across OpenAI-compatible and Anthropic APIs.
type LLMClient interface {
	ChatWithTools(ctx context.Context, req ChatRequest) (ChatResponse, error)
	TestConnection(ctx context.Context) error
}

// NewLLMClient constructs an Eino-backed OpenAI-compatible or Anthropic native LLMClient for cfg.
// When hc is nil and cfg.ProxyURL is set, an HTTP client routed through cfg.ProxyURL is created.
func NewLLMClient(cfg LLMConfig, hc *http.Client) (LLMClient, error) {
	norm := cfg.Normalize()
	if norm.APIKey == "" {
		return nil, ErrLLMNotConfigured
	}
	if hc == nil {
		if norm.ProxyURL != "" {
			tr, err := netproxy.NewHTTPTransport(norm.ProxyURL, "")
			if err != nil {
				return nil, fmt.Errorf("configure llm proxy: %w", err)
			}
			hc = &http.Client{
				Transport: tr,
				Timeout:   DefaultLLMTimeout,
			}
		} else {
			hc = &http.Client{Timeout: DefaultLLMTimeout}
		}
	}
	return NewEinoChatClient(norm, hc)
}

// NewLLMClientWithProxy constructs an LLMClient routed through proxyURL (or cfg.ProxyURL when proxyURL is empty), respecting noProxy.
func NewLLMClientWithProxy(cfg LLMConfig, proxyURL, noProxy string) (LLMClient, error) {
	effectiveProxy := strings.TrimSpace(proxyURL)
	if effectiveProxy == "" {
		effectiveProxy = strings.TrimSpace(cfg.ProxyURL)
	}
	tr, err := netproxy.NewHTTPTransport(effectiveProxy, noProxy)
	if err != nil {
		return nil, fmt.Errorf("configure llm proxy: %w", err)
	}
	return NewLLMClient(cfg, &http.Client{
		Transport: tr,
		Timeout:   DefaultLLMTimeout,
	})
}

// ModelInfo describes a model returned by a provider's /models endpoint.
type ModelInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ListProviderModels queries the provider's model listing API using optional per-profile proxyURL (or cfg.ProxyURL) and noProxy.
func ListProviderModels(ctx context.Context, cfg LLMConfig, proxyURL, noProxy string) ([]ModelInfo, error) {
	norm := cfg.Normalize()
	if norm.APIKey == "" {
		return nil, ErrLLMNotConfigured
	}
	effectiveProxy := strings.TrimSpace(proxyURL)
	if effectiveProxy == "" {
		effectiveProxy = norm.ProxyURL
	}
	tr, err := netproxy.NewHTTPTransport(effectiveProxy, noProxy)
	if err != nil {
		return nil, fmt.Errorf("configure llm proxy: %w", err)
	}
	hc := &http.Client{
		Transport: tr,
		Timeout:   DefaultLLMTimeout,
	}

	var endpoint string
	switch norm.Provider {
	case ProviderAnthropic:
		base := strings.TrimRight(norm.BaseURL, "/")
		if strings.HasSuffix(base, "/v1") {
			endpoint = base + "/models"
		} else {
			endpoint = base + "/v1/models"
		}
	case ProviderOpenAI:
		endpoint = strings.TrimRight(norm.BaseURL, "/") + "/models"
	default:
		return nil, fmt.Errorf("unsupported llm provider: %s (expected openai or anthropic)", norm.Provider)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("create models request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if norm.Provider == ProviderAnthropic {
		req.Header.Set("x-api-key", norm.APIKey)
		req.Header.Set("anthropic-version", DefaultAnthropicVersion)
	} else {
		req.Header.Set("Authorization", "Bearer "+norm.APIKey)
	}

	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s models request failed: %w", norm.Provider, err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, fmt.Errorf("read %s models response: %w", norm.Provider, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%s models status %d: %s", norm.Provider, resp.StatusCode, strings.TrimSpace(string(body)))
	}

	models := make([]ModelInfo, 0)
	if norm.Provider == ProviderAnthropic {
		var parsed struct {
			Data []struct {
				ID          string `json:"id"`
				DisplayName string `json:"display_name"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			return nil, fmt.Errorf("decode anthropic models response: %w", err)
		}
		for _, item := range parsed.Data {
			id := strings.TrimSpace(item.ID)
			if id == "" {
				continue
			}
			name := strings.TrimSpace(item.DisplayName)
			if name == "" {
				name = id
			}
			models = append(models, ModelInfo{ID: id, Name: name})
		}
	} else {
		var parsed struct {
			Data []struct {
				ID      string `json:"id"`
				OwnedBy string `json:"owned_by"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			return nil, fmt.Errorf("decode openai models response: %w", err)
		}
		for _, item := range parsed.Data {
			id := strings.TrimSpace(item.ID)
			if id == "" {
				continue
			}
			models = append(models, ModelInfo{ID: id, Name: id})
		}
	}

	sort.Slice(models, func(i, j int) bool {
		return models[i].ID < models[j].ID
	})
	return models, nil
}

func anthropicThinkingBudget(effort string, maxTokens int) int {
	var budget int
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case ReasoningEffortLow:
		budget = 2048
	case ReasoningEffortMedium:
		budget = 6144
	case ReasoningEffortHigh:
		budget = 12288
	case ReasoningEffortMax:
		budget = 24576
	default:
		budget = 6144
	}
	upper := maxTokens - 1024
	if upper < 1024 {
		upper = 1024
	}
	if budget > upper {
		budget = upper
	}
	if budget < 1024 {
		budget = 1024
	}
	return budget
}
