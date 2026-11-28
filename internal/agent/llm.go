package agent

import (
	"bytes"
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

	DefaultOpenAIBaseURL    = "https://api.openai.com/v1"
	DefaultOpenAIModel      = "gpt-4o-mini"
	DefaultAnthropicBaseURL = "https://api.anthropic.com"
	DefaultAnthropicModel   = "claude-3-5-sonnet-latest"
	DefaultAnthropicVersion = "2023-06-01"
	DefaultMaxTokens        = 16384
	DefaultLLMTimeout       = 45 * time.Second

	ReasoningEffortOff    = "off"
	ReasoningEffortLow    = "low"
	ReasoningEffortMedium = "medium"
	ReasoningEffortHigh   = "high"
	ReasoningEffortMax    = "max"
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
	ThinkingEnabled bool   `json:"thinking_enabled"`
	ReasoningEffort string `json:"reasoning_effort,omitempty"` // "off" | "low" | "medium" | "high" | "max"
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
func NormalizeReasoningEffort(effort string, thinkingEnabled bool) string {
	e := strings.ToLower(strings.TrimSpace(effort))
	switch e {
	case ReasoningEffortOff, ReasoningEffortLow, ReasoningEffortMedium, ReasoningEffortHigh, ReasoningEffortMax:
		return e
	default:
		if thinkingEnabled {
			return ReasoningEffortMedium
		}
		return ReasoningEffortOff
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

	if out.MaxTokens <= 0 {
		out.MaxTokens = DefaultMaxTokens
	}
	out.ReasoningEffort = NormalizeReasoningEffort(out.ReasoningEffort, out.ThinkingEnabled)
	out.Configured = out.APIKey != ""
	return out
}

// LoadLLMConfigFromEnv reads GATEPILOT_LLM_* environment variables with safe defaults.
func LoadLLMConfigFromEnv() LLMConfig {
	maxTokens := DefaultMaxTokens
	if raw := strings.TrimSpace(os.Getenv("GATEPILOT_LLM_MAX_TOKENS")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			maxTokens = v
		}
	}
	cfg := LLMConfig{
		Provider:  os.Getenv("GATEPILOT_LLM_PROVIDER"),
		BaseURL:   os.Getenv("GATEPILOT_LLM_BASE_URL"),
		APIKey:    os.Getenv("GATEPILOT_LLM_API_KEY"),
		Model:     os.Getenv("GATEPILOT_LLM_MODEL"),
		MaxTokens: maxTokens,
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
	Role       string     `json:"role"` // "system" | "user" | "assistant" | "tool"
	Content    string     `json:"content,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	Name       string     `json:"name,omitempty"`
}

// ChatRequest is the provider-agnostic input for ChatWithTools.
type ChatRequest struct {
	SystemPrompt string
	Messages     []Message
	Tools        []ToolDefinition
	Temperature  float64
	MaxTokens    int
}

// TokenUsage tracks token consumption reported by the LLM provider.
type TokenUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// ChatResponse is the provider-agnostic result of ChatWithTools.
type ChatResponse struct {
	Content      string     `json:"content"`
	ToolCalls    []ToolCall `json:"tool_calls,omitempty"`
	FinishReason string     `json:"finish_reason,omitempty"`
	Usage        TokenUsage `json:"usage,omitempty"`
}

// LLMClient abstracts tool-calling chat completion across OpenAI-compatible and Anthropic APIs.
type LLMClient interface {
	ChatWithTools(ctx context.Context, req ChatRequest) (ChatResponse, error)
	TestConnection(ctx context.Context) error
}

// NewLLMClient constructs an OpenAI-compatible or Anthropic native LLMClient for cfg.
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
	switch norm.Provider {
	case ProviderOpenAI:
		return &OpenAIClient{cfg: norm, httpClient: hc}, nil
	case ProviderAnthropic:
		return &AnthropicClient{cfg: norm, httpClient: hc}, nil
	default:
		return nil, fmt.Errorf("unsupported llm provider: %s (expected openai or anthropic)", norm.Provider)
	}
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

// --- OpenAI-compatible client ---

// OpenAIClient implements LLMClient against /chat/completions with function tool calling.
type OpenAIClient struct {
	cfg        LLMConfig
	httpClient *http.Client
}

type openAIRequest struct {
	Model           string          `json:"model"`
	Messages        []openAIMessage `json:"messages"`
	Tools           []openAITool    `json:"tools,omitempty"`
	Temperature     float64         `json:"temperature,omitempty"`
	MaxTokens       int             `json:"max_tokens,omitempty"`
	ReasoningEffort string          `json:"reasoning_effort,omitempty"`
}

type openAIMessage struct {
	Role       string           `json:"role"`
	Content    any              `json:"content,omitempty"`
	ToolCalls  []openAIToolCall `json:"tool_calls,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
	Name       string           `json:"name,omitempty"`
}

type openAITool struct {
	Type     string         `json:"type"`
	Function openAIFunction `json:"function"`
}

type openAIFunction struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters,omitempty"`
}

type openAIToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type openAIResponse struct {
	Choices []struct {
		FinishReason string `json:"finish_reason"`
		Message      struct {
			Role      string           `json:"role"`
			Content   string           `json:"content"`
			ToolCalls []openAIToolCall `json:"tool_calls"`
		} `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func (c *OpenAIClient) ChatWithTools(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	if strings.TrimSpace(c.cfg.APIKey) == "" {
		return ChatResponse{}, ErrLLMNotConfigured
	}

	msgs := make([]openAIMessage, 0, len(req.Messages)+1)
	if strings.TrimSpace(req.SystemPrompt) != "" {
		msgs = append(msgs, openAIMessage{
			Role:    "system",
			Content: req.SystemPrompt,
		})
	}
	for _, m := range req.Messages {
		om := openAIMessage{
			Role:       m.Role,
			ToolCallID: m.ToolCallID,
			Name:       m.Name,
		}
		if m.Content != "" || len(m.ToolCalls) == 0 {
			om.Content = m.Content
		}
		if len(m.ToolCalls) > 0 {
			om.ToolCalls = make([]openAIToolCall, 0, len(m.ToolCalls))
			for _, tc := range m.ToolCalls {
				var otc openAIToolCall
				otc.ID = tc.ID
				otc.Type = "function"
				otc.Function.Name = tc.Name
				otc.Function.Arguments = tc.Arguments
				if strings.TrimSpace(otc.Function.Arguments) == "" {
					otc.Function.Arguments = "{}"
				}
				om.ToolCalls = append(om.ToolCalls, otc)
			}
		}
		msgs = append(msgs, om)
	}

	var tools []openAITool
	if len(req.Tools) > 0 {
		tools = make([]openAITool, 0, len(req.Tools))
		for _, t := range req.Tools {
			params := t.Parameters
			if params == nil {
				params = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			tools = append(tools, openAITool{
				Type: "function",
				Function: openAIFunction{
					Name:        t.Name,
					Description: t.Description,
					Parameters:  params,
				},
			})
		}
	}

	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = c.cfg.MaxTokens
	}
	if maxTokens <= 0 {
		maxTokens = DefaultMaxTokens
	}

	reasoningEffort := ""
	if c.cfg.ThinkingEnabled {
		eff := NormalizeReasoningEffort(c.cfg.ReasoningEffort, true)
		if eff != "" && eff != ReasoningEffortOff {
			if eff == ReasoningEffortMax {
				eff = ReasoningEffortHigh
			}
			reasoningEffort = eff
		}
	}

	payload := openAIRequest{
		Model:           c.cfg.Model,
		Messages:        msgs,
		Tools:           tools,
		Temperature:     req.Temperature,
		MaxTokens:       maxTokens,
		ReasoningEffort: reasoningEffort,
	}

	rawReq, err := json.Marshal(payload)
	if err != nil {
		return ChatResponse{}, fmt.Errorf("marshal openai request: %w", err)
	}

	endpoint := strings.TrimRight(c.cfg.BaseURL, "/") + "/chat/completions"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawReq))
	if err != nil {
		return ChatResponse{}, fmt.Errorf("create openai request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return ChatResponse{}, fmt.Errorf("openai request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return ChatResponse{}, fmt.Errorf("read openai response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ChatResponse{}, fmt.Errorf("openai status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var parsed openAIResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return ChatResponse{}, fmt.Errorf("decode openai response: %w", err)
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return ChatResponse{}, errors.New(parsed.Error.Message)
	}
	if len(parsed.Choices) == 0 {
		return ChatResponse{}, errors.New("openai returned no choices")
	}

	choice := parsed.Choices[0]
	out := ChatResponse{
		Content:      strings.TrimSpace(choice.Message.Content),
		FinishReason: choice.FinishReason,
		Usage: TokenUsage{
			PromptTokens:     parsed.Usage.PromptTokens,
			CompletionTokens: parsed.Usage.CompletionTokens,
			TotalTokens:      parsed.Usage.TotalTokens,
		},
	}
	for _, tc := range choice.Message.ToolCalls {
		out.ToolCalls = append(out.ToolCalls, ToolCall{
			ID:        tc.ID,
			Name:      tc.Function.Name,
			Arguments: tc.Function.Arguments,
		})
	}
	return out, nil
}

func (c *OpenAIClient) TestConnection(ctx context.Context) error {
	_, err := c.ChatWithTools(ctx, ChatRequest{
		Messages: []Message{
			{Role: "user", Content: "ping"},
		},
		MaxTokens: 16,
	})
	return err
}

// --- Anthropic native client ---

// AnthropicClient implements LLMClient against /v1/messages with native tool_use/tool_result blocks.
type AnthropicClient struct {
	cfg        LLMConfig
	httpClient *http.Client
}

type anthropicThinking struct {
	Type         string `json:"type"`
	BudgetTokens int    `json:"budget_tokens"`
}

type anthropicRequest struct {
	Model       string             `json:"model"`
	MaxTokens   int                `json:"max_tokens"`
	System      string             `json:"system,omitempty"`
	Messages    []anthropicMessage `json:"messages"`
	Tools       []anthropicTool    `json:"tools,omitempty"`
	Temperature float64            `json:"temperature,omitempty"`
	Thinking    *anthropicThinking `json:"thinking,omitempty"`
}

type anthropicMessage struct {
	Role    string                  `json:"role"`
	Content []anthropicContentBlock `json:"content"`
}

type anthropicContentBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	ToolUseID string          `json:"tool_use_id,omitempty"`
	Content   string          `json:"content,omitempty"`
}

type anthropicTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"input_schema"`
}

type anthropicResponse struct {
	ID         string                  `json:"id"`
	StopReason string                  `json:"stop_reason"`
	Content    []anthropicContentBlock `json:"content"`
	Usage      struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func (c *AnthropicClient) ChatWithTools(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	if strings.TrimSpace(c.cfg.APIKey) == "" {
		return ChatResponse{}, ErrLLMNotConfigured
	}

	systemParts := make([]string, 0, 2)
	if strings.TrimSpace(req.SystemPrompt) != "" {
		systemParts = append(systemParts, strings.TrimSpace(req.SystemPrompt))
	}

	msgs := make([]anthropicMessage, 0, len(req.Messages))
	appendMsg := func(role string, blocks []anthropicContentBlock) {
		if len(blocks) == 0 {
			return
		}
		if len(msgs) > 0 && msgs[len(msgs)-1].Role == role {
			msgs[len(msgs)-1].Content = append(msgs[len(msgs)-1].Content, blocks...)
			return
		}
		msgs = append(msgs, anthropicMessage{Role: role, Content: blocks})
	}

	for _, m := range req.Messages {
		switch m.Role {
		case "system":
			if strings.TrimSpace(m.Content) != "" {
				systemParts = append(systemParts, strings.TrimSpace(m.Content))
			}
		case "user":
			appendMsg("user", []anthropicContentBlock{{Type: "text", Text: m.Content}})
		case "assistant":
			blocks := make([]anthropicContentBlock, 0, 1+len(m.ToolCalls))
			if strings.TrimSpace(m.Content) != "" {
				blocks = append(blocks, anthropicContentBlock{Type: "text", Text: m.Content})
			}
			for _, tc := range m.ToolCalls {
				raw := strings.TrimSpace(tc.Arguments)
				if raw == "" {
					raw = "{}"
				}
				if !json.Valid([]byte(raw)) {
					encoded, _ := json.Marshal(map[string]string{"raw": raw})
					raw = string(encoded)
				}
				blocks = append(blocks, anthropicContentBlock{
					Type:  "tool_use",
					ID:    tc.ID,
					Name:  tc.Name,
					Input: json.RawMessage(raw),
				})
			}
			appendMsg("assistant", blocks)
		case "tool":
			appendMsg("user", []anthropicContentBlock{{
				Type:      "tool_result",
				ToolUseID: m.ToolCallID,
				Content:   m.Content,
			}})
		}
	}

	var tools []anthropicTool
	if len(req.Tools) > 0 {
		tools = make([]anthropicTool, 0, len(req.Tools))
		for _, t := range req.Tools {
			schema := t.Parameters
			if schema == nil {
				schema = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			tools = append(tools, anthropicTool{
				Name:        t.Name,
				Description: t.Description,
				InputSchema: schema,
			})
		}
	}

	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = c.cfg.MaxTokens
	}
	if maxTokens <= 0 {
		maxTokens = DefaultMaxTokens
	}

	var thinking *anthropicThinking
	temp := req.Temperature
	if c.cfg.ThinkingEnabled && maxTokens >= 2048 {
		eff := NormalizeReasoningEffort(c.cfg.ReasoningEffort, true)
		if eff != "" && eff != ReasoningEffortOff {
			budget := anthropicThinkingBudget(eff, maxTokens)
			thinking = &anthropicThinking{
				Type:         "enabled",
				BudgetTokens: budget,
			}
			// Anthropic extended thinking requires temperature to be omitted (or 1).
			temp = 0
		}
	}

	payload := anthropicRequest{
		Model:       c.cfg.Model,
		MaxTokens:   maxTokens,
		System:      strings.Join(systemParts, "\n\n"),
		Messages:    msgs,
		Tools:       tools,
		Temperature: temp,
		Thinking:    thinking,
	}

	rawReq, err := json.Marshal(payload)
	if err != nil {
		return ChatResponse{}, fmt.Errorf("marshal anthropic request: %w", err)
	}

	base := strings.TrimRight(c.cfg.BaseURL, "/")
	endpoint := base + "/v1/messages"
	if strings.HasSuffix(base, "/v1") {
		endpoint = base + "/messages"
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawReq))
	if err != nil {
		return ChatResponse{}, fmt.Errorf("create anthropic request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-api-key", c.cfg.APIKey)
	httpReq.Header.Set("anthropic-version", DefaultAnthropicVersion)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return ChatResponse{}, fmt.Errorf("anthropic request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return ChatResponse{}, fmt.Errorf("read anthropic response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ChatResponse{}, fmt.Errorf("anthropic status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var parsed anthropicResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return ChatResponse{}, fmt.Errorf("decode anthropic response: %w", err)
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return ChatResponse{}, errors.New(parsed.Error.Message)
	}

	var textParts []string
	var toolCalls []ToolCall
	for _, block := range parsed.Content {
		switch block.Type {
		case "text":
			if strings.TrimSpace(block.Text) != "" {
				textParts = append(textParts, strings.TrimSpace(block.Text))
			}
		case "tool_use":
			args := strings.TrimSpace(string(block.Input))
			if args == "" {
				args = "{}"
			}
			toolCalls = append(toolCalls, ToolCall{
				ID:        block.ID,
				Name:      block.Name,
				Arguments: args,
			})
		}
	}

	return ChatResponse{
		Content:      strings.Join(textParts, "\n"),
		ToolCalls:    toolCalls,
		FinishReason: parsed.StopReason,
		Usage: TokenUsage{
			PromptTokens:     parsed.Usage.InputTokens,
			CompletionTokens: parsed.Usage.OutputTokens,
			TotalTokens:      parsed.Usage.InputTokens + parsed.Usage.OutputTokens,
		},
	}, nil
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

func (c *AnthropicClient) TestConnection(ctx context.Context) error {
	_, err := c.ChatWithTools(ctx, ChatRequest{
		Messages: []Message{
			{Role: "user", Content: "ping"},
		},
		MaxTokens: 16,
	})
	return err
}
