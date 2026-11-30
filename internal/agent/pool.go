package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/smileboywtu/gatepilot/internal/netproxy"
)

const (
	RoleMainAgent = "mainagent"
	RoleGoals     = "goals"
	RolePlanner   = "planner"
	RoleWorker    = "worker"
	RoleRetester  = "retester"

	DefaultProfileCooldown  = 60 * time.Second
	DefaultTransientBackoff = 200 * time.Millisecond
)

// LLMErrorClass categorizes an LLM invocation error to guide LLMPool failover policy.
type LLMErrorClass string

const (
	// ErrClassTransient indicates rate-limiting (429), upstream server errors (5xx/529),
	// timeouts, or EOF/network resets that warrant brief backoff + cooldown + failover.
	ErrClassTransient LLMErrorClass = "transient"
	// ErrClassAuthOrQuota indicates authentication/authorization failures (401/403)
	// or exhausted quota (insufficient_quota) that warrant immediate cooldown + failover.
	ErrClassAuthOrQuota LLMErrorClass = "auth_or_quota"
	// ErrClassBadRequest indicates a client-side 400 invalid schema/parameter error;
	// LLMPool fast-fails instead of burning through identical-protocol fallback profiles
	// unless a different provider is available in the fallback chain.
	ErrClassBadRequest LLMErrorClass = "bad_request"
)

// ClassifyLLMError inspects an LLM error (from Eino OpenAI/Claude SDKs or HTTP transport)
// and classifies it into ErrClassTransient, ErrClassAuthOrQuota, or ErrClassBadRequest.
func ClassifyLLMError(err error) LLMErrorClass {
	if err == nil {
		return ErrClassTransient
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, context.DeadlineExceeded) {
		return ErrClassTransient
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return ErrClassTransient
	}

	msg := strings.ToLower(err.Error())

	// 1. Auth or quota errors (check before 429 because some providers return 429 with insufficient_quota).
	if containsAny(msg,
		"insufficient_quota",
		"exceeded your current quota",
		"quota exceeded",
		"billing_hard_limit",
		"credit balance is too low",
		"invalid_api_key",
		"incorrect api key",
		"authentication_error",
		"permission_error",
		"unauthorized",
		"forbidden",
		"status 401",
		"status code: 401",
		"401 unauthorized",
		"401 ",
		"status 403",
		"status code: 403",
		"403 forbidden",
		"403 ",
	) {
		return ErrClassAuthOrQuota
	}

	// 2. Transient errors: 429, 5xx, 529 overloaded, timeouts, EOF, connection resets.
	if containsAny(msg,
		"status 429",
		"status code: 429",
		"429 too many requests",
		"429 ",
		"rate_limit",
		"rate limit",
		"too many requests",
		"status 500",
		"status code: 500",
		"500 internal",
		"500 ",
		"status 502",
		"status code: 502",
		"502 bad gateway",
		"status 503",
		"status code: 503",
		"503 service",
		"status 504",
		"status code: 504",
		"504 gateway",
		"status 529",
		"status code: 529",
		"529 ",
		"overloaded",
		"server_error",
		"service unavailable",
		"bad gateway",
		"gateway timeout",
		"timeout",
		"timed out",
		"connection reset",
		"connection refused",
		"broken pipe",
		"unexpected eof",
		"eof",
	) {
		return ErrClassTransient
	}

	// 3. Bad request / invalid schema or parameter errors (400 / 422).
	if containsAny(msg,
		"status 400",
		"status code: 400",
		"400 bad request",
		"400 ",
		"status 422",
		"status code: 422",
		"422 unprocessable",
		"invalid_request_error",
		"bad request",
		"invalid schema",
		"invalid parameter",
		"invalid_argument",
		"malformed",
		"unsupported parameter",
	) {
		return ErrClassBadRequest
	}

	return ErrClassTransient
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// LLMProfile describes a single named LLM provider entry in LLMPool.
// APIKey is excluded from JSON serialization via `json:"-"` so secrets never leak.
type LLMProfile struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	Provider        string     `json:"provider"` // "openai" | "anthropic"
	BaseURL         string     `json:"base_url"`
	APIKey          string     `json:"-"`
	MaskedKey       string     `json:"masked_key"`
	ProxyURL        string     `json:"proxy_url,omitempty"`
	Model           string     `json:"model"`
	MaxTokens       int        `json:"max_tokens"`
	ContextWindow   int        `json:"context_window,omitempty"`
	ThinkingEnabled bool       `json:"thinking_enabled"`
	ReasoningEffort string     `json:"reasoning_effort"` // "default" | "off" | "low" | "medium" | "high" | "max"
	Enabled         bool       `json:"enabled"`
	Priority        int        `json:"priority"`
	Healthy         bool       `json:"healthy"`
	CooldownUntil   *time.Time `json:"cooldown_until,omitempty"`
	LastError       string     `json:"last_error,omitempty"`
}

// ToLLMConfig converts a profile into a normalized LLMConfig.
func (p LLMProfile) ToLLMConfig() LLMConfig {
	return LLMConfig{
		Provider:        p.Provider,
		BaseURL:         p.BaseURL,
		APIKey:          p.APIKey,
		ProxyURL:        p.ProxyURL,
		Model:           p.Model,
		MaxTokens:       p.MaxTokens,
		ContextWindow:   p.ContextWindow,
		ThinkingEnabled: p.ThinkingEnabled,
		ReasoningEffort: p.ReasoningEffort,
	}.Normalize()
}

// Normalize canonicalizes provider defaults, reasoning effort, and masked key.
func (p LLMProfile) Normalize() LLMProfile {
	cfg := p.ToLLMConfig()
	out := p
	out.ID = strings.TrimSpace(out.ID)
	out.Name = strings.TrimSpace(out.Name)
	out.Provider = cfg.Provider
	out.BaseURL = cfg.BaseURL
	out.APIKey = cfg.APIKey
	out.MaskedKey = MaskAPIKey(cfg.APIKey)
	out.ProxyURL = cfg.ProxyURL
	out.Model = cfg.Model
	out.MaxTokens = cfg.MaxTokens
	out.ContextWindow = cfg.ContextWindow
	out.ThinkingEnabled = cfg.ThinkingEnabled
	out.ReasoningEffort = cfg.ReasoningEffort
	if out.Name == "" {
		out.Name = fmt.Sprintf("%s / %s", out.Provider, out.Model)
	}
	return out
}

// LLMRouting defines the default fallback chain, active default profile, and per-role profile bindings.
type LLMRouting struct {
	DefaultChain      []string `json:"default_chain"`
	ActiveProfileID   string   `json:"active_profile_id,omitempty"`
	PlannerProfileID  string   `json:"planner_profile_id,omitempty"`
	WorkerProfileID   string   `json:"worker_profile_id,omitempty"`
	RetesterProfileID string   `json:"retester_profile_id,omitempty"`
}

// FailoverFunc is invoked when LLMPool fails over from one profile to the next candidate.
type FailoverFunc func(fromProfile, toProfile LLMProfile, err error)

// UsageSummary aggregates total LLM request and token counters.
type UsageSummary struct {
	Requests         int64 `json:"requests"`
	FailedRequests   int64 `json:"failed_requests"`
	PromptTokens     int64 `json:"prompt_tokens"`
	CompletionTokens int64 `json:"completion_tokens"`
	TotalTokens      int64 `json:"total_tokens"`
}

// ModelUsageStat aggregates LLM usage and average latency per profile/model.
type ModelUsageStat struct {
	ProfileID        string `json:"profile_id"`
	ProfileName      string `json:"profile_name"`
	Provider         string `json:"provider"`
	Model            string `json:"model"`
	Requests         int64  `json:"requests"`
	FailedRequests   int64  `json:"failed_requests"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	TotalTokens      int64  `json:"total_tokens"`
	AvgLatencyMs     int64  `json:"avg_latency_ms"`
}

// RoleUsageStat aggregates LLM usage and average latency per agent role.
type RoleUsageStat struct {
	Role             string `json:"role"`
	Requests         int64  `json:"requests"`
	FailedRequests   int64  `json:"failed_requests"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	TotalTokens      int64  `json:"total_tokens"`
	AvgLatencyMs     int64  `json:"avg_latency_ms"`
}

// DailyUsageStat aggregates LLM token & request usage for a single calendar day (YYYY-MM-DD).
type DailyUsageStat struct {
	Date             string `json:"date"`
	Requests         int64  `json:"requests"`
	FailedRequests   int64  `json:"failed_requests"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	TotalTokens      int64  `json:"total_tokens"`
}

// LLMUsageSnapshot is returned by GET /api/v1/llm/usage.
type LLMUsageSnapshot struct {
	Total   UsageSummary     `json:"total"`
	ByModel []ModelUsageStat `json:"by_model"`
	ByRole  []RoleUsageStat  `json:"by_role"`
	ByDay   []DailyUsageStat `json:"by_day"`
}

type usageCounter struct {
	profileID        string
	profileName      string
	provider         string
	model            string
	role             string
	requests         int64
	failedRequests   int64
	promptTokens     int64
	completionTokens int64
	totalTokens      int64
	totalLatencyMs   int64
}

// LLMPool manages multiple LLM profiles, role bindings, health/cooldown state, usage stats, and automatic failover.
type LLMPool struct {
	mu               sync.RWMutex
	profiles         map[string]*LLMProfile
	order            []string
	routing          LLMRouting
	cooldownDuration time.Duration
	transientBackoff time.Duration
	httpClient       *http.Client
	noProxy          string
	clientFactory    func(LLMProfile) (LLMClient, error)
	nowFn            func() time.Time

	totalUsage  UsageSummary
	modelUsage  map[string]*usageCounter
	modelOrder  []string
	roleUsage   map[string]*usageCounter
	roleOrder   []string
	dailyUsage  map[string]*usageCounter
}

// NewLLMPool creates an empty thread-safe LLMPool.
func NewLLMPool() *LLMPool {
	p := &LLMPool{
		profiles:         make(map[string]*LLMProfile),
		order:            make([]string, 0),
		routing:          LLMRouting{DefaultChain: make([]string, 0)},
		cooldownDuration: DefaultProfileCooldown,
		transientBackoff: DefaultTransientBackoff,
		nowFn:            func() time.Time { return time.Now().UTC() },
		modelUsage:       make(map[string]*usageCounter),
		modelOrder:       make([]string, 0),
		roleUsage:        make(map[string]*usageCounter),
		roleOrder:        make([]string, 0),
		dailyUsage:       make(map[string]*usageCounter),
	}
	p.clientFactory = func(prof LLMProfile) (LLMClient, error) {
		p.mu.RLock()
		hc := p.httpClient
		noProxy := p.noProxy
		p.mu.RUnlock()
		if hc != nil {
			return NewLLMClient(prof.ToLLMConfig(), hc)
		}
		return NewLLMClientWithProxy(prof.ToLLMConfig(), prof.ProxyURL, noProxy)
	}
	return p
}

// NewLLMPoolFromConfig initializes an LLMPool seeded with a single default profile if cfg has an APIKey.
func NewLLMPoolFromConfig(cfg LLMConfig) *LLMPool {
	pool := NewLLMPool()
	norm := cfg.Normalize()
	if norm.APIKey != "" {
		_, _ = pool.UpsertProfile(LLMProfile{
			ID:              "default",
			Name:            fmt.Sprintf("默认模型 (%s)", norm.Model),
			Provider:        norm.Provider,
			BaseURL:         norm.BaseURL,
			APIKey:          norm.APIKey,
			ProxyURL:        norm.ProxyURL,
			Model:           norm.Model,
			MaxTokens:       norm.MaxTokens,
			ContextWindow:   norm.ContextWindow,
			ThinkingEnabled: norm.ThinkingEnabled,
			ReasoningEffort: norm.ReasoningEffort,
			Enabled:         true,
			Priority:        1,
			Healthy:         true,
		})
	}
	return pool
}

// SetHTTPClient sets the HTTP client used to create provider clients (useful in tests).
func (p *LLMPool) SetHTTPClient(hc *http.Client) {
	p.mu.Lock()
	p.httpClient = hc
	p.mu.Unlock()
}

// SetNoProxy configures the NO_PROXY bypass rules respected by per-profile proxies.
func (p *LLMPool) SetNoProxy(noProxy string) {
	p.mu.Lock()
	p.noProxy = strings.TrimSpace(noProxy)
	p.mu.Unlock()
}

// GetNoProxy returns the currently configured NO_PROXY list.
func (p *LLMPool) GetNoProxy() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.noProxy
}

// SetCooldownDuration overrides the cooldown duration applied after a profile failure.
func (p *LLMPool) SetCooldownDuration(d time.Duration) {
	p.mu.Lock()
	if d > 0 {
		p.cooldownDuration = d
	}
	p.mu.Unlock()
}

// SetTransientBackoff overrides the brief backoff applied before failing over after a transient error.
func (p *LLMPool) SetTransientBackoff(d time.Duration) {
	p.mu.Lock()
	if d >= 0 {
		p.transientBackoff = d
	}
	p.mu.Unlock()
}

// ListProfiles returns all profiles ordered by priority then insertion order.
func (p *LLMPool) ListProfiles() []LLMProfile {
	p.mu.RLock()
	defer p.mu.RUnlock()

	now := p.nowFn()
	out := make([]LLMProfile, 0, len(p.order))
	for _, id := range p.order {
		prof, ok := p.profiles[id]
		if !ok {
			continue
		}
		out = append(out, p.snapshotProfileLocked(prof, now))
	}
	return out
}

// GetProfile returns a copy of the profile with the given ID.
func (p *LLMPool) GetProfile(id string) (LLMProfile, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	prof, ok := p.profiles[strings.TrimSpace(id)]
	if !ok {
		return LLMProfile{}, false
	}
	return p.snapshotProfileLocked(prof, p.nowFn()), true
}

// UpsertProfile creates or updates a profile in the pool.
// When updating an existing profile with an empty APIKey, the existing APIKey is preserved.
func (p *LLMPool) UpsertProfile(in LLMProfile) (LLMProfile, error) {
	provider := strings.ToLower(strings.TrimSpace(in.Provider))
	if provider != "" && provider != ProviderOpenAI && provider != ProviderAnthropic {
		return LLMProfile{}, fmt.Errorf("不支持的模型提供商: %s（仅支持 openai 或 anthropic）", provider)
	}
	if rawProxy := strings.TrimSpace(in.ProxyURL); rawProxy != "" {
		if _, err := netproxy.ValidateProxyURL(rawProxy); err != nil {
			return LLMProfile{}, fmt.Errorf("proxy_url: %w", err)
		}
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	id := strings.TrimSpace(in.ID)
	existing, isUpdate := p.profiles[id]
	if id == "" {
		id = newPoolID("prof")
		in.ID = id
	}

	if isUpdate {
		if strings.TrimSpace(in.APIKey) == "" {
			in.APIKey = existing.APIKey
		}
		if strings.TrimSpace(in.Provider) == "" {
			in.Provider = existing.Provider
		}
		if strings.TrimSpace(in.BaseURL) == "" && strings.EqualFold(in.Provider, existing.Provider) {
			in.BaseURL = existing.BaseURL
		}
		if strings.TrimSpace(in.Model) == "" && strings.EqualFold(in.Provider, existing.Provider) {
			in.Model = existing.Model
		}
		if in.MaxTokens <= 0 {
			in.MaxTokens = existing.MaxTokens
		}
		if in.ContextWindow <= 0 {
			in.ContextWindow = existing.ContextWindow
		}
		if in.Priority == 0 {
			in.Priority = existing.Priority
		}
	} else {
		if in.Priority == 0 {
			in.Priority = len(p.order) + 1
		}
		in.Healthy = true
	}

	norm := in.Normalize()
	if !isUpdate {
		norm.Healthy = true
	} else {
		norm.Healthy = existing.Healthy
		norm.CooldownUntil = existing.CooldownUntil
		norm.LastError = existing.LastError
	}

	stored := norm
	p.profiles[stored.ID] = &stored
	if !isUpdate {
		p.order = append(p.order, stored.ID)
		if stored.Enabled && !slices.Contains(p.routing.DefaultChain, stored.ID) {
			p.routing.DefaultChain = append(p.routing.DefaultChain, stored.ID)
		}
	}
	if stored.Enabled && p.routing.ActiveProfileID == "" {
		p.routing.ActiveProfileID = stored.ID
	} else if !stored.Enabled && p.routing.ActiveProfileID == stored.ID {
		p.routing.ActiveProfileID = p.firstEnabledProfileIDLocked()
	}

	return p.snapshotProfileLocked(&stored, p.nowFn()), nil
}

// DeleteProfile removes a profile by ID and cleans up routing references.
func (p *LLMPool) DeleteProfile(id string) bool {
	id = strings.TrimSpace(id)
	p.mu.Lock()
	defer p.mu.Unlock()

	if _, ok := p.profiles[id]; !ok {
		return false
	}
	delete(p.profiles, id)
	p.order = slices.DeleteFunc(p.order, func(s string) bool { return s == id })
	p.routing.DefaultChain = slices.DeleteFunc(p.routing.DefaultChain, func(s string) bool { return s == id })
	if p.routing.ActiveProfileID == id {
		p.routing.ActiveProfileID = p.firstEnabledProfileIDLocked()
	}
	if p.routing.PlannerProfileID == id {
		p.routing.PlannerProfileID = ""
	}
	if p.routing.WorkerProfileID == id {
		p.routing.WorkerProfileID = ""
	}
	if p.routing.RetesterProfileID == id {
		p.routing.RetesterProfileID = ""
	}
	return true
}

// GetActiveProfileID returns the currently active default LLM profile ID.
func (p *LLMPool) GetActiveProfileID() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.routing.ActiveProfileID
}

// ActivateProfile sets the active default LLM profile ID and ensures it is enabled.
func (p *LLMPool) ActivateProfile(id string) (LLMProfile, bool) {
	id = strings.TrimSpace(id)
	p.mu.Lock()
	defer p.mu.Unlock()

	prof, ok := p.profiles[id]
	if !ok {
		return LLMProfile{}, false
	}
	prof.Enabled = true
	p.routing.ActiveProfileID = prof.ID
	if !slices.Contains(p.routing.DefaultChain, prof.ID) {
		p.routing.DefaultChain = append([]string{prof.ID}, p.routing.DefaultChain...)
	}
	return p.snapshotProfileLocked(prof, p.nowFn()), true
}

func (p *LLMPool) firstEnabledProfileIDLocked() string {
	for _, pid := range p.order {
		if prof, ok := p.profiles[pid]; ok && prof.Enabled {
			return prof.ID
		}
	}
	return ""
}

// GetRouting returns a copy of the current LLMRouting.
func (p *LLMPool) GetRouting() LLMRouting {
	p.mu.RLock()
	defer p.mu.RUnlock()

	cp := p.routing
	if p.routing.DefaultChain != nil {
		cp.DefaultChain = slices.Clone(p.routing.DefaultChain)
	} else {
		cp.DefaultChain = make([]string, 0)
	}
	return cp
}

// SetRouting updates the pool's LLMRouting, deduplicating DefaultChain and trimming IDs.
func (p *LLMPool) SetRouting(in LLMRouting) LLMRouting {
	p.mu.Lock()
	defer p.mu.Unlock()

	chain := make([]string, 0, len(in.DefaultChain))
	seen := make(map[string]struct{}, len(in.DefaultChain))
	for _, raw := range in.DefaultChain {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		if _, exists := p.profiles[id]; !exists {
			continue
		}
		seen[id] = struct{}{}
		chain = append(chain, id)
	}

	validOrEmpty := func(id string) string {
		id = strings.TrimSpace(id)
		if id == "" {
			return ""
		}
		if _, exists := p.profiles[id]; !exists {
			return ""
		}
		return id
	}

	activeID := validOrEmpty(in.ActiveProfileID)
	if activeID == "" {
		activeID = validOrEmpty(p.routing.ActiveProfileID)
	}
	p.routing = LLMRouting{
		DefaultChain:      chain,
		ActiveProfileID:   activeID,
		PlannerProfileID:  validOrEmpty(in.PlannerProfileID),
		WorkerProfileID:   validOrEmpty(in.WorkerProfileID),
		RetesterProfileID: validOrEmpty(in.RetesterProfileID),
	}
	return LLMRouting{
		DefaultChain:      slices.Clone(p.routing.DefaultChain),
		ActiveProfileID:   p.routing.ActiveProfileID,
		PlannerProfileID:  p.routing.PlannerProfileID,
		WorkerProfileID:   p.routing.WorkerProfileID,
		RetesterProfileID: p.routing.RetesterProfileID,
	}
}

// HasConfiguredProfile reports whether at least one enabled profile has an API key configured.
func (p *LLMPool) HasConfiguredProfile() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()

	for _, prof := range p.profiles {
		if prof.Enabled && strings.TrimSpace(prof.APIKey) != "" {
			return true
		}
	}
	return false
}

// MinContextWindow returns the smallest ContextWindow among the candidate LLM profiles for a task
// (considering any explicit role overrides, taskChain, and falling back to routing defaults if none match).
// Returns DefaultContextWindow (128000) when no candidate profiles exist or none specify a positive ContextWindow.
func (p *LLMPool) MinContextWindow(taskChain []string, overrides ...string) int {
	if p == nil {
		return DefaultContextWindow
	}
	p.mu.RLock()
	defer p.mu.RUnlock()

	minWin := 0
	seen := make(map[string]struct{})
	consider := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		if _, dup := seen[id]; dup {
			return
		}
		prof, ok := p.profiles[id]
		if !ok || !prof.Enabled {
			return
		}
		seen[id] = struct{}{}
		cw := prof.ContextWindow
		if cw <= 0 {
			cw = DefaultContextWindow
		}
		if minWin == 0 || cw < minWin {
			minWin = cw
		}
	}

	for _, ov := range overrides {
		consider(ov)
	}
	for _, id := range taskChain {
		consider(id)
	}

	// If explicit task overrides/chain matched nothing, fall back to active/default routing profiles.
	if minWin == 0 {
		consider(p.routing.ActiveProfileID)
		for _, id := range p.routing.DefaultChain {
			consider(id)
		}
		if minWin == 0 {
			for _, id := range p.order {
				consider(id)
			}
		}
	}

	if minWin <= 0 {
		return DefaultContextWindow
	}
	return minWin
}

// GetDefaultConfig returns the active or first enabled/default profile as a legacy LLMConfig.
func (p *LLMPool) GetDefaultConfig() LLMConfig {
	p.mu.RLock()
	defer p.mu.RUnlock()

	if p.routing.ActiveProfileID != "" {
		if prof, ok := p.profiles[p.routing.ActiveProfileID]; ok {
			return prof.ToLLMConfig()
		}
	}
	if prof, ok := p.profiles["default"]; ok {
		return prof.ToLLMConfig()
	}
	for _, id := range p.routing.DefaultChain {
		if prof, ok := p.profiles[id]; ok {
			return prof.ToLLMConfig()
		}
	}
	for _, id := range p.order {
		if prof, ok := p.profiles[id]; ok {
			return prof.ToLLMConfig()
		}
	}
	return LLMConfig{}.Normalize()
}

// SetDefaultConfig updates (or creates) the first/default profile from a legacy LLMConfig.
func (p *LLMPool) SetDefaultConfig(cfg LLMConfig) {
	p.mu.RLock()
	targetID := "default"
	if _, ok := p.profiles["default"]; !ok && len(p.order) > 0 {
		targetID = p.order[0]
	}
	existing, exists := p.profiles[targetID]
	var existingCopy LLMProfile
	if exists {
		existingCopy = *existing
	}
	p.mu.RUnlock()

	if exists && strings.TrimSpace(cfg.APIKey) == "" && existingCopy.APIKey != "" && cfg.Configured {
		cfg.APIKey = existingCopy.APIKey
	}
	norm := cfg.Normalize()

	prof := LLMProfile{
		ID:              targetID,
		Name:            existingCopy.Name,
		Provider:        norm.Provider,
		BaseURL:         norm.BaseURL,
		APIKey:          norm.APIKey,
		ProxyURL:        norm.ProxyURL,
		Model:           norm.Model,
		MaxTokens:       norm.MaxTokens,
		ContextWindow:   norm.ContextWindow,
		ThinkingEnabled: norm.ThinkingEnabled,
		ReasoningEffort: norm.ReasoningEffort,
		Enabled:         true,
		Priority:        existingCopy.Priority,
	}
	if prof.Name == "" {
		prof.Name = fmt.Sprintf("默认模型 (%s)", norm.Model)
	}
	_, _ = p.UpsertProfile(prof)
}

// TestProfile tests connectivity for a specific profile ID and updates its health state.
func (p *LLMPool) TestProfile(ctx context.Context, id string) error {
	prof, ok := p.GetProfile(id)
	if !ok {
		return fmt.Errorf("未找到模型配置: %s", id)
	}
	p.mu.RLock()
	factory := p.clientFactory
	p.mu.RUnlock()

	client, err := factory(prof)
	if err != nil {
		return err
	}
	if err := client.TestConnection(ctx); err != nil {
		p.markFailure(prof.ID, err)
		return err
	}
	p.markSuccess(prof.ID)
	return nil
}

// ChatForRole resolves ordered candidates for a role and executes ChatWithTools with automatic failover.
// Candidate priority order:
//  1. taskRoleOverride (if set) else global role override (PlannerProfileID / WorkerProfileID / RetesterProfileID)
//  2. taskChain (if set)
//  3. routing.DefaultChain
//  4. any remaining enabled profiles sorted by Priority
func (p *LLMPool) ChatForRole(
	ctx context.Context,
	role string,
	taskChain []string,
	taskRoleOverride string,
	req ChatRequest,
	onFailover FailoverFunc,
) (ChatResponse, LLMProfile, error) {
	candidates := p.resolveCandidates(role, taskChain, taskRoleOverride)
	if len(candidates) == 0 {
		return ChatResponse{}, LLMProfile{}, ErrLLMNotConfigured
	}

	p.mu.RLock()
	factory := p.clientFactory
	transientBackoff := p.transientBackoff
	p.mu.RUnlock()

	var lastErr error
	skippedProviders := make(map[string]struct{})
	for i := 0; i < len(candidates); i++ {
		cand := candidates[i]
		if _, skip := skippedProviders[cand.Provider]; skip {
			continue
		}
		if ctx.Err() != nil {
			return ChatResponse{}, LLMProfile{}, ctx.Err()
		}
		client, err := factory(cand)
		if err != nil {
			lastErr = err
			p.markFailure(cand.ID, err)
			if next, ok := nextEligibleCandidate(candidates, i+1, skippedProviders); ok && onFailover != nil {
				onFailover(cand, next, err)
			}
			continue
		}

		start := time.Now()
		resp, err := client.ChatWithTools(ctx, req)
		latencyMs := time.Since(start).Milliseconds()
		if err == nil {
			p.markSuccess(cand.ID)
			p.RecordUsage(cand, role, resp.Usage, latencyMs, false)
			return resp, cand, nil
		}
		if errors.Is(err, context.Canceled) || ctx.Err() != nil {
			return ChatResponse{}, LLMProfile{}, err
		}

		lastErr = err
		errClass := ClassifyLLMError(err)
		p.RecordUsage(cand, role, TokenUsage{}, latencyMs, true)

		switch errClass {
		case ErrClassBadRequest:
			// Do NOT put profile in cooldown and do NOT blindly burn through identical-protocol fallbacks.
			skippedProviders[cand.Provider] = struct{}{}
			next, ok := nextEligibleCandidate(candidates, i+1, skippedProviders)
			if !ok {
				return ChatResponse{}, LLMProfile{}, fmt.Errorf("llm bad request (%s/%s): %w", cand.Provider, cand.Model, err)
			}
			if onFailover != nil {
				onFailover(cand, next, err)
			}
		case ErrClassAuthOrQuota:
			// Immediate cooldown + failover to next candidate without backoff wait.
			p.markFailure(cand.ID, err)
			if next, ok := nextEligibleCandidate(candidates, i+1, skippedProviders); ok && onFailover != nil {
				onFailover(cand, next, err)
			}
		default: // ErrClassTransient
			p.markFailure(cand.ID, err)
			if next, ok := nextEligibleCandidate(candidates, i+1, skippedProviders); ok {
				if onFailover != nil {
					onFailover(cand, next, err)
				}
				if transientBackoff > 0 {
					timer := time.NewTimer(transientBackoff)
					select {
					case <-ctx.Done():
						timer.Stop()
						return ChatResponse{}, LLMProfile{}, ctx.Err()
					case <-timer.C:
					}
				}
			}
		}
	}

	if lastErr == nil {
		lastErr = ErrLLMNotConfigured
	}
	return ChatResponse{}, LLMProfile{}, lastErr
}

func nextEligibleCandidate(candidates []LLMProfile, start int, skippedProviders map[string]struct{}) (LLMProfile, bool) {
	for j := start; j < len(candidates); j++ {
		if _, skip := skippedProviders[candidates[j].Provider]; skip {
			continue
		}
		return candidates[j], true
	}
	return LLMProfile{}, false
}

func (p *LLMPool) resolveCandidates(role string, taskChain []string, taskRoleOverride string) []LLMProfile {
	p.mu.RLock()
	defer p.mu.RUnlock()

	now := p.nowFn()
	orderedIDs := make([]string, 0, len(p.order)+4)
	seen := make(map[string]struct{}, len(p.order)+4)

	addID := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		if _, dup := seen[id]; dup {
			return
		}
		prof, ok := p.profiles[id]
		if !ok || !prof.Enabled || strings.TrimSpace(prof.APIKey) == "" {
			return
		}
		seen[id] = struct{}{}
		orderedIDs = append(orderedIDs, id)
	}

	// 1. Role override (task-level overrides global role binding)
	roleTarget := strings.TrimSpace(taskRoleOverride)
	if roleTarget == "" {
		switch strings.ToLower(strings.TrimSpace(role)) {
		case RolePlanner:
			roleTarget = p.routing.PlannerProfileID
		case RoleWorker:
			roleTarget = p.routing.WorkerProfileID
		case RoleRetester:
			roleTarget = p.routing.RetesterProfileID
		}
	}
	addID(roleTarget)

	// 2. Task-level fallback chain
	for _, id := range taskChain {
		addID(id)
	}

	// 3. Active default profile (prioritized first when no task/role override is set)
	addID(p.routing.ActiveProfileID)

	// 4. Global default chain
	for _, id := range p.routing.DefaultChain {
		addID(id)
	}

	// 4. Remaining enabled profiles sorted by Priority (ascending), then insertion order
	remaining := make([]*LLMProfile, 0, len(p.order))
	for _, id := range p.order {
		if _, ok := seen[id]; ok {
			continue
		}
		if prof, exists := p.profiles[id]; exists && prof.Enabled && strings.TrimSpace(prof.APIKey) != "" {
			remaining = append(remaining, prof)
		}
	}
	sort.SliceStable(remaining, func(i, j int) bool {
		return remaining[i].Priority < remaining[j].Priority
	})
	for _, prof := range remaining {
		addID(prof.ID)
	}

	// Partition into healthy/ready first, cooling-down second (preserving relative order).
	ready := make([]LLMProfile, 0, len(orderedIDs))
	cooling := make([]LLMProfile, 0)
	for _, id := range orderedIDs {
		prof := p.profiles[id]
		snap := p.snapshotProfileLocked(prof, now)
		if prof.CooldownUntil != nil && now.Before(*prof.CooldownUntil) {
			cooling = append(cooling, snap)
		} else {
			ready = append(ready, snap)
		}
	}
	return append(ready, cooling...)
}

func (p *LLMPool) markSuccess(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if prof, ok := p.profiles[id]; ok {
		prof.Healthy = true
		prof.CooldownUntil = nil
		prof.LastError = ""
	}
}

func (p *LLMPool) markFailure(id string, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if prof, ok := p.profiles[id]; ok {
		until := p.nowFn().Add(p.cooldownDuration)
		prof.Healthy = false
		prof.CooldownUntil = &until
		if err != nil {
			prof.LastError = err.Error()
		}
	}
}

func (p *LLMPool) snapshotProfileLocked(prof *LLMProfile, now time.Time) LLMProfile {
	cp := *prof
	cp.MaskedKey = MaskAPIKey(prof.APIKey)
	if prof.CooldownUntil != nil {
		if now.Before(*prof.CooldownUntil) {
			t := *prof.CooldownUntil
			cp.CooldownUntil = &t
			cp.Healthy = false
		} else {
			cp.CooldownUntil = nil
			cp.Healthy = true
		}
	}
	return cp
}

// RecordUsage records token usage, latency, and error status for a profile and role.
func usageModelKey(profileID, provider, model string) string {
	if id := strings.TrimSpace(profileID); id != "" {
		return id
	}
	return strings.TrimSpace(provider) + ":" + strings.TrimSpace(model)
}

func (p *LLMPool) RecordUsage(prof LLMProfile, role string, usage TokenUsage, latencyMs int64, failed bool) {
	roleKey := strings.ToLower(strings.TrimSpace(role))
	if roleKey == "" {
		roleKey = "default"
	}
	modelKey := usageModelKey(prof.ID, prof.Provider, prof.Model)
	totalTok := int64(usage.TotalTokens)
	if totalTok == 0 && (usage.PromptTokens > 0 || usage.CompletionTokens > 0) {
		totalTok = int64(usage.PromptTokens + usage.CompletionTokens)
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	p.totalUsage.Requests++
	if failed {
		p.totalUsage.FailedRequests++
	}
	p.totalUsage.PromptTokens += int64(usage.PromptTokens)
	p.totalUsage.CompletionTokens += int64(usage.CompletionTokens)
	p.totalUsage.TotalTokens += totalTok

	mc, ok := p.modelUsage[modelKey]
	if !ok {
		mc = &usageCounter{
			profileID:   prof.ID,
			profileName: prof.Name,
			provider:    prof.Provider,
			model:       prof.Model,
		}
		p.modelUsage[modelKey] = mc
		p.modelOrder = append(p.modelOrder, modelKey)
	} else {
		if prof.Name != "" {
			mc.profileName = prof.Name
		}
		if prof.Model != "" {
			mc.model = prof.Model
		}
	}
	mc.requests++
	if failed {
		mc.failedRequests++
	}
	mc.promptTokens += int64(usage.PromptTokens)
	mc.completionTokens += int64(usage.CompletionTokens)
	mc.totalTokens += totalTok
	mc.totalLatencyMs += latencyMs

	rc, ok := p.roleUsage[roleKey]
	if !ok {
		rc = &usageCounter{role: roleKey}
		p.roleUsage[roleKey] = rc
		p.roleOrder = append(p.roleOrder, roleKey)
	}
	rc.requests++
	if failed {
		rc.failedRequests++
	}
	rc.promptTokens += int64(usage.PromptTokens)
	rc.completionTokens += int64(usage.CompletionTokens)
	rc.totalTokens += totalTok
	rc.totalLatencyMs += latencyMs

	if p.dailyUsage == nil {
		p.dailyUsage = make(map[string]*usageCounter)
	}
	nowTime := time.Now()
	if p.nowFn != nil {
		nowTime = p.nowFn()
	}
	dayKey := nowTime.Local().Format("2006-01-02")
	dc, ok := p.dailyUsage[dayKey]
	if !ok {
		dc = &usageCounter{}
		p.dailyUsage[dayKey] = dc
	}
	dc.requests++
	if failed {
		dc.failedRequests++
	}
	dc.promptTokens += int64(usage.PromptTokens)
	dc.completionTokens += int64(usage.CompletionTokens)
	dc.totalTokens += totalTok
}

// GetUsage returns a snapshot of aggregated LLM usage statistics across models and roles.
func (p *LLMPool) GetUsage() LLMUsageSnapshot {
	p.mu.RLock()
	defer p.mu.RUnlock()

	byModel := make([]ModelUsageStat, 0, len(p.modelOrder))
	for _, k := range p.modelOrder {
		c := p.modelUsage[k]
		avg := int64(0)
		if c.requests > 0 {
			avg = c.totalLatencyMs / c.requests
		}
		byModel = append(byModel, ModelUsageStat{
			ProfileID:        c.profileID,
			ProfileName:      c.profileName,
			Provider:         c.provider,
			Model:            c.model,
			Requests:         c.requests,
			FailedRequests:   c.failedRequests,
			PromptTokens:     c.promptTokens,
			CompletionTokens: c.completionTokens,
			TotalTokens:      c.totalTokens,
			AvgLatencyMs:     avg,
		})
	}

	byRole := make([]RoleUsageStat, 0, len(p.roleOrder))
	for _, k := range p.roleOrder {
		c := p.roleUsage[k]
		avg := int64(0)
		if c.requests > 0 {
			avg = c.totalLatencyMs / c.requests
		}
		byRole = append(byRole, RoleUsageStat{
			Role:             c.role,
			Requests:         c.requests,
			FailedRequests:   c.failedRequests,
			PromptTokens:     c.promptTokens,
			CompletionTokens: c.completionTokens,
			TotalTokens:      c.totalTokens,
			AvgLatencyMs:     avg,
		})
	}

	const dailyWindowDays = 30
	nowTime := time.Now()
	if p.nowFn != nil {
		nowTime = p.nowFn()
	}
	today := nowTime.Local()
	startDay := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, today.Location()).AddDate(0, 0, -(dailyWindowDays - 1))
	byDay := make([]DailyUsageStat, 0, dailyWindowDays)
	for i := 0; i < dailyWindowDays; i++ {
		dayStr := startDay.AddDate(0, 0, i).Format("2006-01-02")
		stat := DailyUsageStat{Date: dayStr}
		if c, ok := p.dailyUsage[dayStr]; ok && c != nil {
			stat.Requests = c.requests
			stat.FailedRequests = c.failedRequests
			stat.PromptTokens = c.promptTokens
			stat.CompletionTokens = c.completionTokens
			stat.TotalTokens = c.totalTokens
		}
		byDay = append(byDay, stat)
	}

	return LLMUsageSnapshot{
		Total:   p.totalUsage,
		ByModel: byModel,
		ByRole:  byRole,
		ByDay:   byDay,
	}
}

// RestoreUsage hydrates persisted token usage counters on startup so restarts never reset stats to zero.
func (p *LLMPool) RestoreUsage(snap LLMUsageSnapshot) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.totalUsage = snap.Total
	p.modelUsage = make(map[string]*usageCounter, len(snap.ByModel))
	p.modelOrder = make([]string, 0, len(snap.ByModel))
	for _, m := range snap.ByModel {
		key := usageModelKey(m.ProfileID, m.Provider, m.Model)
		if existing, ok := p.modelUsage[key]; ok {
			existing.requests += m.Requests
			existing.failedRequests += m.FailedRequests
			existing.promptTokens += m.PromptTokens
			existing.completionTokens += m.CompletionTokens
			existing.totalTokens += m.TotalTokens
			existing.totalLatencyMs += m.AvgLatencyMs * m.Requests
			if m.ProfileName != "" {
				existing.profileName = m.ProfileName
			}
			if m.Model != "" {
				existing.model = m.Model
			}
			continue
		}
		p.modelUsage[key] = &usageCounter{
			profileID:        m.ProfileID,
			profileName:      m.ProfileName,
			provider:         m.Provider,
			model:            m.Model,
			requests:         m.Requests,
			failedRequests:   m.FailedRequests,
			promptTokens:     m.PromptTokens,
			completionTokens: m.CompletionTokens,
			totalTokens:      m.TotalTokens,
			totalLatencyMs:   m.AvgLatencyMs * m.Requests,
		}
		p.modelOrder = append(p.modelOrder, key)
	}

	p.roleUsage = make(map[string]*usageCounter, len(snap.ByRole))
	p.roleOrder = make([]string, 0, len(snap.ByRole))
	for _, r := range snap.ByRole {
		p.roleUsage[r.Role] = &usageCounter{
			role:             r.Role,
			requests:         r.Requests,
			failedRequests:   r.FailedRequests,
			promptTokens:     r.PromptTokens,
			completionTokens: r.CompletionTokens,
			totalTokens:      r.TotalTokens,
			totalLatencyMs:   r.AvgLatencyMs * r.Requests,
		}
		p.roleOrder = append(p.roleOrder, r.Role)
	}

	p.dailyUsage = make(map[string]*usageCounter, len(snap.ByDay))
	for _, d := range snap.ByDay {
		dayKey := strings.TrimSpace(d.Date)
		if dayKey == "" {
			continue
		}
		if d.Requests == 0 && d.FailedRequests == 0 && d.PromptTokens == 0 && d.CompletionTokens == 0 && d.TotalTokens == 0 {
			continue
		}
		p.dailyUsage[dayKey] = &usageCounter{
			requests:         d.Requests,
			failedRequests:   d.FailedRequests,
			promptTokens:     d.PromptTokens,
			completionTokens: d.CompletionTokens,
			totalTokens:      d.TotalTokens,
		}
	}
}

func newPoolID(prefix string) string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}
