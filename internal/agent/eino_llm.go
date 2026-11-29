package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/cloudwego/eino-ext/components/model/claude"
	"github.com/cloudwego/eino-ext/components/model/openai"
	"github.com/cloudwego/eino/callbacks"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// LLMUsageTracker records token usage and latency observed via Eino callbacks.
type LLMUsageTracker struct {
	mu               sync.Mutex
	requests         int64
	failedRequests   int64
	promptTokens     int64
	completionTokens int64
	totalTokens      int64
	totalLatencyMs   int64
	lastUsage        TokenUsage
	lastLatencyMs    int64
}

// LLMUsageTrackerSnapshot is a point-in-time snapshot of LLMUsageTracker.
type LLMUsageTrackerSnapshot struct {
	Requests         int64      `json:"requests"`
	FailedRequests   int64      `json:"failed_requests"`
	PromptTokens     int64      `json:"prompt_tokens"`
	CompletionTokens int64      `json:"completion_tokens"`
	TotalTokens      int64      `json:"total_tokens"`
	TotalLatencyMs   int64      `json:"total_latency_ms"`
	LastUsage        TokenUsage `json:"last_usage"`
	LastLatencyMs    int64      `json:"last_latency_ms"`
}

// NewLLMUsageTracker creates a new thread-safe LLMUsageTracker.
func NewLLMUsageTracker() *LLMUsageTracker {
	return &LLMUsageTracker{}
}

// Record records a single LLM invocation's token usage, latency, and error status.
func (t *LLMUsageTracker) Record(usage TokenUsage, latencyMs int64, failed bool) {
	if t == nil {
		return
	}
	if sum := usage.PromptTokens + usage.CompletionTokens; sum > usage.TotalTokens {
		usage.TotalTokens = sum
	}
	if latencyMs < 0 {
		latencyMs = 0
	}
	t.mu.Lock()
	t.requests++
	if failed {
		t.failedRequests++
	}
	t.promptTokens += int64(usage.PromptTokens)
	t.completionTokens += int64(usage.CompletionTokens)
	t.totalTokens += int64(usage.TotalTokens)
	t.totalLatencyMs += latencyMs
	t.lastUsage = usage
	t.lastLatencyMs = latencyMs
	t.mu.Unlock()
}

// Snapshot returns a thread-safe copy of the recorded metrics.
func (t *LLMUsageTracker) Snapshot() LLMUsageTrackerSnapshot {
	if t == nil {
		return LLMUsageTrackerSnapshot{}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return LLMUsageTrackerSnapshot{
		Requests:         t.requests,
		FailedRequests:   t.failedRequests,
		PromptTokens:     t.promptTokens,
		CompletionTokens: t.completionTokens,
		TotalTokens:      t.totalTokens,
		TotalLatencyMs:   t.totalLatencyMs,
		LastUsage:        t.lastUsage,
		LastLatencyMs:    t.lastLatencyMs,
	}
}

type cbStartTimeKey struct{}

// usageCallbackCapture holds per-call token usage and latency observed by the Eino callback handler.
type usageCallbackCapture struct {
	mu        sync.Mutex
	usage     TokenUsage
	latencyMs int64
	wg        sync.WaitGroup
}

func (c *usageCallbackCapture) mergeUsage(u *model.TokenUsage) {
	if u == nil {
		return
	}
	c.mu.Lock()
	if u.PromptTokens > c.usage.PromptTokens {
		c.usage.PromptTokens = u.PromptTokens
	}
	if u.CompletionTokens > c.usage.CompletionTokens {
		c.usage.CompletionTokens = u.CompletionTokens
	}
	if u.TotalTokens > c.usage.TotalTokens {
		c.usage.TotalTokens = u.TotalTokens
	}
	if sum := c.usage.PromptTokens + c.usage.CompletionTokens; sum > c.usage.TotalTokens {
		c.usage.TotalTokens = sum
	}
	c.mu.Unlock()
}

func (c *usageCallbackCapture) setLatency(ms int64) {
	c.mu.Lock()
	c.latencyMs = ms
	c.mu.Unlock()
}

func (c *usageCallbackCapture) result() (TokenUsage, int64) {
	c.wg.Wait()
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.usage, c.latencyMs
}

// NewUsageCallbackHandler builds an Eino callbacks.Handler using callbacks.HandlerBuilder
// to record PromptTokens, CompletionTokens, TotalTokens, and latency into tracker.
// The returned wait function blocks until any asynchronous stream-callback goroutine completes.
func NewUsageCallbackHandler(tracker *LLMUsageTracker) (callbacks.Handler, func() (TokenUsage, int64)) {
	cap := &usageCallbackCapture{}

	handler := callbacks.NewHandlerBuilder().
		OnStartFn(func(ctx context.Context, _ *callbacks.RunInfo, _ callbacks.CallbackInput) context.Context {
			return context.WithValue(ctx, cbStartTimeKey{}, time.Now())
		}).
		OnEndFn(func(ctx context.Context, _ *callbacks.RunInfo, output callbacks.CallbackOutput) context.Context {
			latencyMs := elapsedMsFromCtx(ctx)
			cap.setLatency(latencyMs)
			if mo := model.ConvCallbackOutput(output); mo != nil {
				if mo.TokenUsage != nil {
					cap.mergeUsage(mo.TokenUsage)
				} else if mo.Message != nil && mo.Message.ResponseMeta != nil && mo.Message.ResponseMeta.Usage != nil {
					u := mo.Message.ResponseMeta.Usage
					cap.mergeUsage(&model.TokenUsage{
						PromptTokens:     u.PromptTokens,
						CompletionTokens: u.CompletionTokens,
						TotalTokens:      u.TotalTokens,
					})
				}
			}
			u, ms := cap.snapshotNoWait()
			tracker.Record(u, ms, false)
			return ctx
		}).
		OnEndWithStreamOutputFn(func(ctx context.Context, _ *callbacks.RunInfo, output *schema.StreamReader[callbacks.CallbackOutput]) context.Context {
			start, _ := ctx.Value(cbStartTimeKey{}).(time.Time)
			cap.wg.Add(1)
			go func() {
				defer cap.wg.Done()
				defer output.Close()
				var streamErr error
				for {
					item, err := output.Recv()
					if errors.Is(err, io.EOF) {
						break
					}
					if err != nil {
						streamErr = err
						break
					}
					if mo := model.ConvCallbackOutput(item); mo != nil {
						if mo.TokenUsage != nil {
							cap.mergeUsage(mo.TokenUsage)
						} else if mo.Message != nil && mo.Message.ResponseMeta != nil && mo.Message.ResponseMeta.Usage != nil {
							u := mo.Message.ResponseMeta.Usage
							cap.mergeUsage(&model.TokenUsage{
								PromptTokens:     u.PromptTokens,
								CompletionTokens: u.CompletionTokens,
								TotalTokens:      u.TotalTokens,
							})
						}
					}
				}
				var latencyMs int64
				if !start.IsZero() {
					latencyMs = time.Since(start).Milliseconds()
				}
				cap.setLatency(latencyMs)
				u, ms := cap.snapshotNoWait()
				tracker.Record(u, ms, streamErr != nil)
			}()
			return ctx
		}).
		OnErrorFn(func(ctx context.Context, _ *callbacks.RunInfo, _ error) context.Context {
			latencyMs := elapsedMsFromCtx(ctx)
			cap.setLatency(latencyMs)
			tracker.Record(TokenUsage{}, latencyMs, true)
			return ctx
		}).
		Build()

	return handler, cap.result
}

func (c *usageCallbackCapture) snapshotNoWait() (TokenUsage, int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.usage, c.latencyMs
}

func elapsedMsFromCtx(ctx context.Context) int64 {
	if start, ok := ctx.Value(cbStartTimeKey{}).(time.Time); ok && !start.IsZero() {
		return time.Since(start).Milliseconds()
	}
	return 0
}

const (
	defaultLLMConnectRetries = 2
	defaultLLMEmptyRetries   = 2
	defaultLLMRetryBackoff   = 400 * time.Millisecond
)

// EinoChatClient implements LLMClient on top of CloudWeGo Eino's official
// ToolCallingChatModel implementations (openai.NewChatModel and claude.NewChatModel).
type EinoChatClient struct {
	cfg            LLMConfig
	httpClient     *http.Client
	chatModel      model.ToolCallingChatModel
	usageTracker   *LLMUsageTracker
	connectRetries int
	emptyRetries   int
	retryBackoff   time.Duration
}

// Compile-time assertion that EinoChatClient satisfies LLMClient.
var _ LLMClient = (*EinoChatClient)(nil)

// NewEinoChatClient constructs an Eino-backed ToolCallingChatModel client for cfg.
func NewEinoChatClient(cfg LLMConfig, hc *http.Client) (*EinoChatClient, error) {
	norm := cfg.Normalize()
	if norm.APIKey == "" {
		return nil, ErrLLMNotConfigured
	}
	if hc == nil {
		hc = &http.Client{Timeout: DefaultLLMTimeout}
	}

	compatHC := wrapHTTPClientForSSECompat(hc, norm.Provider)

	var (
		cm  model.ToolCallingChatModel
		err error
	)
	switch norm.Provider {
	case ProviderOpenAI:
		cm, err = newEinoOpenAIModel(norm, compatHC)
	case ProviderAnthropic:
		cm, err = newEinoClaudeModel(norm, compatHC)
	default:
		return nil, fmt.Errorf("unsupported llm provider: %s (expected openai or anthropic)", norm.Provider)
	}
	if err != nil {
		return nil, err
	}

	return &EinoChatClient{
		cfg:            norm,
		httpClient:     compatHC,
		chatModel:      cm,
		usageTracker:   NewLLMUsageTracker(),
		connectRetries: defaultLLMConnectRetries,
		emptyRetries:   defaultLLMEmptyRetries,
		retryBackoff:   defaultLLMRetryBackoff,
	}, nil
}

// ChatModel returns the underlying CloudWeGo Eino ToolCallingChatModel.
func (c *EinoChatClient) ChatModel() model.ToolCallingChatModel {
	return c.chatModel
}

// UsageTracker returns the Eino callback-backed usage tracker for this client.
func (c *EinoChatClient) UsageTracker() *LLMUsageTracker {
	return c.usageTracker
}

// SetUsageTracker replaces the usage tracker used by Eino callbacks.
func (c *EinoChatClient) SetUsageTracker(tracker *LLMUsageTracker) {
	if tracker != nil {
		c.usageTracker = tracker
	}
}

func newEinoOpenAIModel(cfg LLMConfig, hc *http.Client) (model.ToolCallingChatModel, error) {
	ocfg := &openai.ChatModelConfig{
		APIKey:     cfg.APIKey,
		BaseURL:    cfg.BaseURL,
		Model:      cfg.Model,
		HTTPClient: hc,
	}
	// MaxTokens == 0 means omit max_tokens so the provider/model uses its native default limit.
	if cfg.MaxTokens > 0 {
		maxTokens := cfg.MaxTokens
		ocfg.MaxTokens = &maxTokens
	}
	if cfg.ThinkingEnabled {
		eff := NormalizeReasoningEffort(cfg.ReasoningEffort, true)
		switch eff {
		case ReasoningEffortLow:
			ocfg.ReasoningEffort = openai.ReasoningEffortLevelLow
		case ReasoningEffortMedium:
			ocfg.ReasoningEffort = openai.ReasoningEffortLevelMedium
		case ReasoningEffortHigh, ReasoningEffortMax:
			ocfg.ReasoningEffort = openai.ReasoningEffortLevelHigh
		}
	}
	return openai.NewChatModel(context.Background(), ocfg)
}

func newEinoClaudeModel(cfg LLMConfig, hc *http.Client) (model.ToolCallingChatModel, error) {
	maxTokens := cfg.MaxTokens
	if maxTokens <= 0 {
		// Anthropic Messages API requires max_tokens; fall back to 32K when configured as 0 (unlimited).
		maxTokens = DefaultAnthropicMaxTokens
	}
	// anthropic-sdk-go appends /v1/messages to BaseURL; strip trailing /v1 if configured.
	base := strings.TrimRight(cfg.BaseURL, "/")
	base = strings.TrimSuffix(base, "/v1")

	ccfg := &claude.Config{
		APIKey:     cfg.APIKey,
		BaseURL:    &base,
		Model:      cfg.Model,
		MaxTokens:  maxTokens,
		HTTPClient: hc,
	}
	eff := NormalizeReasoningEffort(cfg.ReasoningEffort, cfg.ThinkingEnabled)
	switch eff {
	case ReasoningEffortDefault:
		// Leave Thinking/ThinkingConfig nil so the thinking field is completely omitted (provider default).
	case ReasoningEffortOff:
		// Explicitly disable extended thinking for Anthropic.
		disabled := anthropic.ThinkingConfigParamUnion{
			OfDisabled: &anthropic.ThinkingConfigDisabledParam{
				Type: "disabled",
			},
		}
		ccfg.ThinkingConfig = &disabled
	default:
		if cfg.ThinkingEnabled && maxTokens >= 2048 {
			budget := anthropicThinkingBudget(eff, maxTokens)
			ccfg.Thinking = &claude.Thinking{
				Enable:       true,
				BudgetTokens: budget,
			}
		}
	}
	return claude.NewChatModel(context.Background(), ccfg)
}

// ChatWithTools executes a streaming tool-calling chat completion via Eino's
// ToolCallingChatModel.Stream(), aggregating chunks with schema.ConcatMessages,
// recording usage & latency via Eino callbacks, and applying automatic connect/transient
// retry + empty-response retry (ARTEX-style resilience).
func (c *EinoChatClient) ChatWithTools(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	if strings.TrimSpace(c.cfg.APIKey) == "" {
		return ChatResponse{}, ErrLLMNotConfigured
	}

	einoMsgs := buildEinoMessages(req.SystemPrompt, req.Messages)

	activeModel := c.chatModel
	if len(req.Tools) > 0 {
		toolInfos, err := ToolDefinitionsToEino(req.Tools)
		if err != nil {
			return ChatResponse{}, fmt.Errorf("convert tools to eino: %w", err)
		}
		bound, err := activeModel.WithTools(toolInfos)
		if err != nil {
			return ChatResponse{}, fmt.Errorf("bind eino tools: %w", err)
		}
		activeModel = bound
	}

	opts := c.buildModelOptions(req)

	connectRetries := c.connectRetries
	if connectRetries < 0 {
		connectRetries = 0
	}
	emptyRetries := c.emptyRetries
	if emptyRetries < 0 {
		emptyRetries = 0
	}
	baseBackoff := c.retryBackoff
	if baseBackoff <= 0 {
		baseBackoff = defaultLLMRetryBackoff
	}

	connectAttempt := 0
	emptyAttempt := 0

	for {
		resp, err := c.chatWithToolsOnce(ctx, activeModel, einoMsgs, opts, req)
		if err != nil {
			if ctx.Err() != nil || ClassifyLLMError(err) != ErrClassTransient || connectAttempt >= connectRetries {
				return ChatResponse{}, err
			}
			wait := baseBackoff * time.Duration(1<<connectAttempt)
			connectAttempt++
			if !sleepWithContext(ctx, wait) {
				return ChatResponse{}, ctx.Err()
			}
			continue
		}

		// Empty-response retry: upstream returned HTTP 200 with neither text content nor tool calls.
		if strings.TrimSpace(resp.Content) == "" && len(resp.ToolCalls) == 0 && emptyAttempt < emptyRetries {
			wait := baseBackoff * time.Duration(1<<emptyAttempt)
			emptyAttempt++
			if !sleepWithContext(ctx, wait) {
				return ChatResponse{}, ctx.Err()
			}
			continue
		}

		return resp, nil
	}
}

func sleepWithContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (c *EinoChatClient) chatWithToolsOnce(
	ctx context.Context,
	activeModel model.ToolCallingChatModel,
	einoMsgs []*schema.Message,
	opts []model.Option,
	req ChatRequest,
) (ChatResponse, error) {
	cbHandler, waitUsage := NewUsageCallbackHandler(c.usageTracker)
	runInfo := &callbacks.RunInfo{
		Name:      c.cfg.Provider + ":" + c.cfg.Model,
		Type:      c.cfg.Provider,
		Component: "ChatModel",
	}
	cbCtx := callbacks.InitCallbacks(ctx, runInfo, cbHandler)

	// Guard against upstream eino-ext/components/model/claude v0.1.26 Stream() goroutine
	// writing to the outer named return `err` before Stream() returns: release the response
	// body reader via a channel close strictly after Stream() returns (formal happens-before).
	var releaseGate func()
	if c.cfg.Provider == ProviderAnthropic {
		gate := make(chan struct{})
		var once sync.Once
		releaseGate = func() { once.Do(func() { close(gate) }) }
		defer releaseGate()
		cbCtx = context.WithValue(cbCtx, streamStartGateKey{}, gate)
	}

	sr, err := activeModel.Stream(cbCtx, einoMsgs, opts...)
	if releaseGate != nil {
		releaseGate()
	}
	if err != nil {
		_, _ = waitUsage()
		return ChatResponse{}, fmt.Errorf("%s stream failed: %w", c.cfg.Provider, err)
	}
	defer sr.Close()

	chunks := make([]*schema.Message, 0, 16)
	for {
		chunk, recvErr := sr.Recv()
		if errors.Is(recvErr, io.EOF) {
			break
		}
		if recvErr != nil {
			_, _ = waitUsage()
			return ChatResponse{}, fmt.Errorf("%s stream recv failed: %w", c.cfg.Provider, recvErr)
		}
		if chunk == nil {
			continue
		}
		if req.OnStreamDelta != nil {
			if chunk.ReasoningContent != "" {
				req.OnStreamDelta("reasoning", chunk.ReasoningContent)
			}
			if chunk.Content != "" {
				req.OnStreamDelta("text", chunk.Content)
			}
			for _, tc := range chunk.ToolCalls {
				if tc.Function.Name != "" || tc.Function.Arguments != "" {
					req.OnStreamDelta("tool_call", tc.Function.Name+tc.Function.Arguments)
				}
			}
		}
		chunks = append(chunks, chunk)
	}

	cbUsage, _ := waitUsage()

	var merged *schema.Message
	if len(chunks) > 0 {
		var concatErr error
		merged, concatErr = schema.ConcatMessages(chunks)
		if concatErr != nil {
			// Fallback to manual aggregation if chunks have inconsistent metadata.
			merged = concatMessagesFallback(chunks)
		}
	}

	return einoMessageToChatResponse(merged, cbUsage), nil
}

// TestConnection verifies provider connectivity with a minimal streaming prompt.
func (c *EinoChatClient) TestConnection(ctx context.Context) error {
	_, err := c.ChatWithTools(ctx, ChatRequest{
		Messages: []Message{
			{Role: "user", Content: "ping"},
		},
		MaxTokens: 16,
	})
	return err
}

func (c *EinoChatClient) buildModelOptions(req ChatRequest) []model.Option {
	var opts []model.Option

	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = c.cfg.MaxTokens
	}
	if maxTokens <= 0 && c.cfg.Provider == ProviderAnthropic {
		maxTokens = DefaultAnthropicMaxTokens
	}
	if req.MaxTokens > 0 && req.MaxTokens != c.cfg.MaxTokens {
		opts = append(opts, model.WithMaxTokens(maxTokens))
	}

	thinkingActive := false
	if c.cfg.Provider == ProviderAnthropic && c.cfg.ThinkingEnabled {
		eff := NormalizeReasoningEffort(c.cfg.ReasoningEffort, true)
		if eff != "" && eff != ReasoningEffortDefault && eff != ReasoningEffortOff && maxTokens >= 2048 {
			thinkingActive = true
			if req.MaxTokens > 0 && req.MaxTokens != c.cfg.MaxTokens {
				budget := anthropicThinkingBudget(eff, maxTokens)
				opts = append(opts, claude.WithThinking(&claude.Thinking{
					Enable:       true,
					BudgetTokens: budget,
				}))
			}
		} else if eff != ReasoningEffortDefault {
			// Disable thinking when per-request max_tokens is too small (e.g. TestConnection with 16).
			opts = append(opts, claude.WithThinking(&claude.Thinking{Enable: false}))
		}
	}

	if req.Temperature > 0 && !thinkingActive {
		opts = append(opts, model.WithTemperature(float32(req.Temperature)))
	}

	return opts
}

func buildEinoMessages(systemPrompt string, messages []Message) []*schema.Message {
	systemMsgs := make([]*schema.Message, 0, 2)
	if sp := strings.TrimSpace(systemPrompt); sp != "" {
		systemMsgs = append(systemMsgs, schema.SystemMessage(sp))
	}

	convMsgs := make([]*schema.Message, 0, len(messages))
	for _, m := range messages {
		switch strings.ToLower(strings.TrimSpace(m.Role)) {
		case "system":
			if sp := strings.TrimSpace(m.Content); sp != "" {
				systemMsgs = append(systemMsgs, schema.SystemMessage(sp))
			}
		case "user":
			convMsgs = append(convMsgs, &schema.Message{
				Role:    schema.User,
				Content: m.Content,
				Name:    m.Name,
			})
		case "assistant":
			em := &schema.Message{
				Role:             schema.Assistant,
				Content:          m.Content,
				ReasoningContent: m.ReasoningContent,
				Name:             m.Name,
			}
			if len(m.ToolCalls) > 0 {
				em.ToolCalls = make([]schema.ToolCall, 0, len(m.ToolCalls))
				for idx, tc := range m.ToolCalls {
					args := strings.TrimSpace(tc.Arguments)
					if args == "" {
						args = "{}"
					}
					i := idx
					em.ToolCalls = append(em.ToolCalls, schema.ToolCall{
						Index: &i,
						ID:    tc.ID,
						Type:  "function",
						Function: schema.FunctionCall{
							Name:      tc.Name,
							Arguments: args,
						},
					})
				}
			}
			convMsgs = append(convMsgs, em)
		case "tool":
			em := &schema.Message{
				Role:       schema.Tool,
				Content:    m.Content,
				ToolCallID: m.ToolCallID,
				ToolName:   m.Name,
				Name:       m.Name,
			}
			convMsgs = append(convMsgs, em)
		default:
			convMsgs = append(convMsgs, &schema.Message{
				Role:    schema.User,
				Content: m.Content,
			})
		}
	}

	out := make([]*schema.Message, 0, len(systemMsgs)+len(convMsgs))
	out = append(out, systemMsgs...)
	out = append(out, convMsgs...)
	return out
}

func concatMessagesFallback(chunks []*schema.Message) *schema.Message {
	merged := &schema.Message{Role: schema.Assistant}
	var contentBuf, reasonBuf strings.Builder
	tcByKey := make(map[string]*schema.ToolCall)
	var tcOrder []string

	for _, ch := range chunks {
		if ch == nil {
			continue
		}
		if ch.Content != "" {
			contentBuf.WriteString(ch.Content)
		}
		if ch.ReasoningContent != "" {
			reasonBuf.WriteString(ch.ReasoningContent)
		}
		if ch.ResponseMeta != nil {
			if merged.ResponseMeta == nil {
				merged.ResponseMeta = &schema.ResponseMeta{}
			}
			if ch.ResponseMeta.FinishReason != "" {
				merged.ResponseMeta.FinishReason = ch.ResponseMeta.FinishReason
			}
			if ch.ResponseMeta.Usage != nil {
				if merged.ResponseMeta.Usage == nil {
					merged.ResponseMeta.Usage = &schema.TokenUsage{}
				}
				if ch.ResponseMeta.Usage.PromptTokens > merged.ResponseMeta.Usage.PromptTokens {
					merged.ResponseMeta.Usage.PromptTokens = ch.ResponseMeta.Usage.PromptTokens
				}
				if ch.ResponseMeta.Usage.CompletionTokens > merged.ResponseMeta.Usage.CompletionTokens {
					merged.ResponseMeta.Usage.CompletionTokens = ch.ResponseMeta.Usage.CompletionTokens
				}
				if ch.ResponseMeta.Usage.TotalTokens > merged.ResponseMeta.Usage.TotalTokens {
					merged.ResponseMeta.Usage.TotalTokens = ch.ResponseMeta.Usage.TotalTokens
				}
			}
		}
		for i, tc := range ch.ToolCalls {
			key := tc.ID
			if tc.Index != nil {
				key = fmt.Sprintf("idx_%d", *tc.Index)
			} else if key == "" {
				key = fmt.Sprintf("pos_%d", i)
			}
			existing, ok := tcByKey[key]
			if !ok {
				cp := tc
				tcByKey[key] = &cp
				tcOrder = append(tcOrder, key)
			} else {
				if tc.ID != "" {
					existing.ID = tc.ID
				}
				if tc.Function.Name != "" {
					existing.Function.Name += tc.Function.Name
				}
				if tc.Function.Arguments != "" {
					existing.Function.Arguments += tc.Function.Arguments
				}
			}
		}
	}
	merged.Content = contentBuf.String()
	merged.ReasoningContent = reasonBuf.String()
	for _, key := range tcOrder {
		merged.ToolCalls = append(merged.ToolCalls, *tcByKey[key])
	}
	return merged
}

func einoMessageToChatResponse(msg *schema.Message, cbUsage TokenUsage) ChatResponse {
	out := ChatResponse{
		Usage: cbUsage,
	}
	if msg == nil {
		return out
	}
	out.Content = strings.TrimSpace(msg.Content)
	out.ReasoningContent = strings.TrimSpace(msg.ReasoningContent)
	for _, tc := range msg.ToolCalls {
		args := strings.TrimSpace(tc.Function.Arguments)
		if args == "" {
			args = "{}"
		}
		out.ToolCalls = append(out.ToolCalls, ToolCall{
			ID:        tc.ID,
			Name:      tc.Function.Name,
			Arguments: args,
		})
	}
	if msg.ResponseMeta != nil {
		out.FinishReason = msg.ResponseMeta.FinishReason
		if msg.ResponseMeta.Usage != nil {
			u := msg.ResponseMeta.Usage
			if u.PromptTokens > out.Usage.PromptTokens {
				out.Usage.PromptTokens = u.PromptTokens
			}
			if u.CompletionTokens > out.Usage.CompletionTokens {
				out.Usage.CompletionTokens = u.CompletionTokens
			}
			if u.TotalTokens > out.Usage.TotalTokens {
				out.Usage.TotalTokens = u.TotalTokens
			}
		}
	}
	if sum := out.Usage.PromptTokens + out.Usage.CompletionTokens; sum > out.Usage.TotalTokens {
		out.Usage.TotalTokens = sum
	}
	return out
}

// --- Transparent SSE compatibility RoundTripper ---
// Real OpenAI/Anthropic streaming servers return Content-Type: text/event-stream and pass straight through
// untouched with zero buffering. If a proxy or test server ignores `"stream": true` and returns a single
// 2xx application/json completion payload, sseCompatRoundTripper converts it on-the-fly into standard SSE
// frames in a single HTTP round-trip so Eino's Stream() pipeline works seamlessly.

type streamStartGateKey struct{}

type gatedReadCloser struct {
	rc   io.ReadCloser
	gate <-chan struct{}
	once sync.Once
}

func (g *gatedReadCloser) Read(p []byte) (int, error) {
	g.once.Do(func() {
		if g.gate != nil {
			<-g.gate
		}
	})
	return g.rc.Read(p)
}

func (g *gatedReadCloser) Close() error {
	return g.rc.Close()
}

type sseCompatRoundTripper struct {
	base     http.RoundTripper
	provider string
}

func wrapHTTPClientForSSECompat(hc *http.Client, provider string) *http.Client {
	cp := *hc
	base := cp.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	if existing, ok := base.(*sseCompatRoundTripper); ok && existing.provider == provider {
		return &cp
	}
	cp.Transport = &sseCompatRoundTripper{
		base:     base,
		provider: provider,
	}
	return &cp
}

func (rt *sseCompatRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := rt.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp, nil
	}
	wrapGate := func(body io.ReadCloser) io.ReadCloser {
		if gate, ok := req.Context().Value(streamStartGateKey{}).(chan struct{}); ok && gate != nil {
			return &gatedReadCloser{rc: body, gate: gate}
		}
		return body
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "text/event-stream") || !strings.Contains(ct, "application/json") {
		resp.Body = wrapGate(resp.Body)
		return resp, nil
	}

	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
	_ = resp.Body.Close()
	if readErr != nil {
		return nil, readErr
	}

	var sseBytes []byte
	var convErr error
	switch rt.provider {
	case ProviderAnthropic:
		sseBytes, convErr = anthropicJSONToSSE(raw)
	default:
		sseBytes, convErr = openAIJSONToSSE(raw)
	}
	if convErr != nil {
		// If not a recognized JSON completion body, restore raw bytes untouched.
		resp.Body = wrapGate(io.NopCloser(bytes.NewReader(raw)))
		return resp, nil
	}

	resp.Header = resp.Header.Clone()
	resp.Header.Set("Content-Type", "text/event-stream")
	resp.Header.Del("Content-Length")
	resp.ContentLength = int64(len(sseBytes))
	resp.Body = wrapGate(io.NopCloser(bytes.NewReader(sseBytes)))
	return resp, nil
}

func openAIJSONToSSE(raw []byte) ([]byte, error) {
	var parsed struct {
		ID      string `json:"id"`
		Model   string `json:"model"`
		Choices []struct {
			Index        int    `json:"index"`
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Role             string `json:"role"`
				Content          string `json:"content"`
				ReasoningContent string `json:"reasoning_content"`
				ToolCalls        []struct {
					ID       string `json:"id"`
					Type     string `json:"type"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
		Usage *struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, err
	}
	if len(parsed.Choices) == 0 {
		return nil, errors.New("not an openai completion payload")
	}

	var buf bytes.Buffer
	id := parsed.ID
	if id == "" {
		id = "chatcmpl-compat"
	}

	choice := parsed.Choices[0]
	delta := map[string]any{
		"role": choice.Message.Role,
	}
	if delta["role"] == "" {
		delta["role"] = "assistant"
	}
	if choice.Message.Content != "" {
		delta["content"] = choice.Message.Content
	}
	if choice.Message.ReasoningContent != "" {
		delta["reasoning_content"] = choice.Message.ReasoningContent
	}
	if len(choice.Message.ToolCalls) > 0 {
		tcs := make([]map[string]any, 0, len(choice.Message.ToolCalls))
		for idx, tc := range choice.Message.ToolCalls {
			tcType := tc.Type
			if tcType == "" {
				tcType = "function"
			}
			tcs = append(tcs, map[string]any{
				"index": idx,
				"id":    tc.ID,
				"type":  tcType,
				"function": map[string]any{
					"name":      tc.Function.Name,
					"arguments": tc.Function.Arguments,
				},
			})
		}
		delta["tool_calls"] = tcs
	}

	chunk1 := map[string]any{
		"id":     id,
		"object": "chat.completion.chunk",
		"model":  parsed.Model,
		"choices": []map[string]any{
			{
				"index":         choice.Index,
				"delta":         delta,
				"finish_reason": choice.FinishReason,
			},
		},
	}
	if parsed.Usage != nil {
		chunk1["usage"] = parsed.Usage
	}
	b1, err := json.Marshal(chunk1)
	if err != nil {
		return nil, err
	}
	buf.WriteString("data: ")
	buf.Write(b1)
	buf.WriteString("\n\n")
	buf.WriteString("data: [DONE]\n\n")
	return buf.Bytes(), nil
}

func anthropicJSONToSSE(raw []byte) ([]byte, error) {
	var parsed struct {
		ID         string `json:"id"`
		Model      string `json:"model"`
		StopReason string `json:"stop_reason"`
		Content    []struct {
			Type     string          `json:"type"`
			Text     string          `json:"text"`
			Thinking string          `json:"thinking"`
			ID       string          `json:"id"`
			Name     string          `json:"name"`
			Input    json.RawMessage `json:"input"`
		} `json:"content"`
		Usage struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, err
	}
	if parsed.ID == "" && len(parsed.Content) == 0 {
		return nil, errors.New("not an anthropic message payload")
	}

	var buf bytes.Buffer
	writeEvent := func(event string, payload any) error {
		b, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		buf.WriteString("event: ")
		buf.WriteString(event)
		buf.WriteString("\ndata: ")
		buf.Write(b)
		buf.WriteString("\n\n")
		return nil
	}

	if err := writeEvent("message_start", map[string]any{
		"type": "message_start",
		"message": map[string]any{
			"id":            parsed.ID,
			"type":          "message",
			"role":          "assistant",
			"model":         parsed.Model,
			"content":       []any{},
			"stop_reason":   nil,
			"stop_sequence": nil,
			"usage": map[string]any{
				"input_tokens":  parsed.Usage.InputTokens,
				"output_tokens": 0,
			},
		},
	}); err != nil {
		return nil, err
	}

	for idx, block := range parsed.Content {
		switch block.Type {
		case "thinking":
			thought := block.Thinking
			if thought == "" {
				thought = block.Text
			}
			_ = writeEvent("content_block_start", map[string]any{
				"type":  "content_block_start",
				"index": idx,
				"content_block": map[string]any{
					"type":     "thinking",
					"thinking": "",
				},
			})
			if thought != "" {
				_ = writeEvent("content_block_delta", map[string]any{
					"type":  "content_block_delta",
					"index": idx,
					"delta": map[string]any{
						"type":     "thinking_delta",
						"thinking": thought,
					},
				})
			}
			_ = writeEvent("content_block_stop", map[string]any{
				"type":  "content_block_stop",
				"index": idx,
			})
		case "text":
			_ = writeEvent("content_block_start", map[string]any{
				"type":  "content_block_start",
				"index": idx,
				"content_block": map[string]any{
					"type": "text",
					"text": "",
				},
			})
			if block.Text != "" {
				_ = writeEvent("content_block_delta", map[string]any{
					"type":  "content_block_delta",
					"index": idx,
					"delta": map[string]any{
						"type": "text_delta",
						"text": block.Text,
					},
				})
			}
			_ = writeEvent("content_block_stop", map[string]any{
				"type":  "content_block_stop",
				"index": idx,
			})
		case "tool_use":
			_ = writeEvent("content_block_start", map[string]any{
				"type":  "content_block_start",
				"index": idx,
				"content_block": map[string]any{
					"type":  "tool_use",
					"id":    block.ID,
					"name":  block.Name,
					"input": map[string]any{},
				},
			})
			if len(block.Input) > 0 {
				_ = writeEvent("content_block_delta", map[string]any{
					"type":  "content_block_delta",
					"index": idx,
					"delta": map[string]any{
						"type":         "input_json_delta",
						"partial_json": string(block.Input),
					},
				})
			}
			_ = writeEvent("content_block_stop", map[string]any{
				"type":  "content_block_stop",
				"index": idx,
			})
		}
	}

	stopReason := parsed.StopReason
	if stopReason == "" {
		stopReason = "end_turn"
	}
	_ = writeEvent("message_delta", map[string]any{
		"type": "message_delta",
		"delta": map[string]any{
			"stop_reason":   stopReason,
			"stop_sequence": nil,
		},
		"usage": map[string]any{
			"output_tokens": parsed.Usage.OutputTokens,
		},
	})
	_ = writeEvent("message_stop", map[string]any{
		"type": "message_stop",
	})
	return buf.Bytes(), nil
}
