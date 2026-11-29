package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/smileboywtu/gatepilot/internal/agent"
)

// apiLLMConfig matches web/src/api/types.ts LLMConfig and NEVER exposes raw api_key.
type apiLLMConfig struct {
	Provider        string `json:"provider"`
	BaseURL         string `json:"base_url"`
	MaskedKey       string `json:"masked_key"`
	ProxyURL        string `json:"proxy_url,omitempty"`
	Model           string `json:"model"`
	MaxTokens       int    `json:"max_tokens"`
	ContextWindow   int    `json:"context_window,omitempty"`
	ThinkingEnabled bool   `json:"thinking_enabled"`
	ReasoningEffort string `json:"reasoning_effort"`
	Configured      bool   `json:"configured"`
}

type updateLLMConfigPayload struct {
	Provider        string  `json:"provider"`
	BaseURL         string  `json:"base_url"`
	APIKey          string  `json:"api_key"`
	ProxyURL        *string `json:"proxy_url,omitempty"`
	Model           string  `json:"model"`
	MaxTokens       int     `json:"max_tokens"`
	ContextWindow   int     `json:"context_window,omitempty"`
	ThinkingEnabled *bool   `json:"thinking_enabled,omitempty"`
	ReasoningEffort string  `json:"reasoning_effort,omitempty"`
}

type upsertLLMProfilePayload struct {
	ID              string  `json:"id,omitempty"`
	Name            string  `json:"name"`
	Provider        string  `json:"provider"`
	BaseURL         string  `json:"base_url"`
	APIKey          string  `json:"api_key"`
	ProxyURL        *string `json:"proxy_url,omitempty"`
	Model           string  `json:"model"`
	MaxTokens       int     `json:"max_tokens"`
	ContextWindow   int     `json:"context_window,omitempty"`
	ThinkingEnabled *bool   `json:"thinking_enabled,omitempty"`
	ReasoningEffort string  `json:"reasoning_effort,omitempty"`
	Enabled         *bool   `json:"enabled,omitempty"`
	Priority        int     `json:"priority,omitempty"`
}

type apiLLMTestResult struct {
	OK        bool   `json:"ok"`
	Message   string `json:"message"`
	Model     string `json:"model,omitempty"`
	LatencyMs int64  `json:"latency_ms"`
}

func toAPILLMConfig(cfg agent.LLMConfig) apiLLMConfig {
	norm := cfg.Normalize()
	return apiLLMConfig{
		Provider:        norm.Provider,
		BaseURL:         norm.BaseURL,
		MaskedKey:       norm.MaskedKey(),
		ProxyURL:        norm.ProxyURL,
		Model:           norm.Model,
		MaxTokens:       norm.MaxTokens,
		ContextWindow:   norm.ContextWindow,
		ThinkingEnabled: norm.ThinkingEnabled,
		ReasoningEffort: norm.ReasoningEffort,
		Configured:      norm.Configured,
	}
}

func (s *Server) handleGetLLMConfig(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, toAPILLMConfig(s.engine.GetLLMConfig()))
}

func (s *Server) handleUpdateLLMConfig(w http.ResponseWriter, r *http.Request) {
	var in updateLLMConfigPayload
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体 JSON 格式无效"})
		return
	}

	provider := strings.ToLower(strings.TrimSpace(in.Provider))
	if provider != "" && provider != agent.ProviderOpenAI && provider != agent.ProviderAnthropic {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "不支持的模型提供商，仅支持 openai 或 anthropic"})
		return
	}

	existing := s.engine.GetLLMConfig()
	if provider == "" {
		provider = existing.Provider
	}
	baseURL := strings.TrimSpace(in.BaseURL)
	if baseURL == "" && provider == existing.Provider {
		baseURL = existing.BaseURL
	}
	model := strings.TrimSpace(in.Model)
	if model == "" && provider == existing.Provider {
		model = existing.Model
	}
	maxTokens := in.MaxTokens
	if maxTokens <= 0 {
		maxTokens = existing.MaxTokens
	}
	contextWindow := in.ContextWindow
	if contextWindow <= 0 {
		contextWindow = existing.ContextWindow
	}
	thinkingEnabled := existing.ThinkingEnabled
	if in.ThinkingEnabled != nil {
		thinkingEnabled = *in.ThinkingEnabled
	}
	effort := nonEmptyStr(in.ReasoningEffort, existing.ReasoningEffort)

	// Preserve existing API key when omitted on PUT.
	apiKey := strings.TrimSpace(in.APIKey)
	if apiKey == "" {
		apiKey = existing.APIKey
	}
	proxyURL := existing.ProxyURL
	if in.ProxyURL != nil {
		proxyURL = strings.TrimSpace(*in.ProxyURL)
	}

	updated := agent.LLMConfig{
		Provider:        provider,
		BaseURL:         baseURL,
		APIKey:          apiKey,
		ProxyURL:        proxyURL,
		Model:           model,
		MaxTokens:       maxTokens,
		ContextWindow:   contextWindow,
		ThinkingEnabled: thinkingEnabled,
		ReasoningEffort: effort,
	}.Normalize()

	s.engine.SetLLMConfig(updated)
	writeJSON(w, http.StatusOK, toAPILLMConfig(s.engine.GetLLMConfig()))
}

func (s *Server) handleTestLLMConfig(w http.ResponseWriter, r *http.Request) {
	existing := s.engine.GetLLMConfig()
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	trimmed := strings.TrimSpace(string(raw))

	start := time.Now()
	var err error
	testedModel := existing.Model

	if trimmed != "" && trimmed != "{}" {
		var in updateLLMConfigPayload
		if decErr := json.Unmarshal(raw, &in); decErr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体 JSON 格式无效"})
			return
		}
		thinkingEnabled := existing.ThinkingEnabled
		if in.ThinkingEnabled != nil {
			thinkingEnabled = *in.ThinkingEnabled
		}
		proxyURL := existing.ProxyURL
		if in.ProxyURL != nil {
			proxyURL = strings.TrimSpace(*in.ProxyURL)
		}
		merged := agent.LLMConfig{
			Provider:        nonEmptyStr(in.Provider, existing.Provider),
			BaseURL:         nonEmptyStr(in.BaseURL, existing.BaseURL),
			APIKey:          nonEmptyStr(in.APIKey, existing.APIKey),
			ProxyURL:        proxyURL,
			Model:           nonEmptyStr(in.Model, existing.Model),
			MaxTokens:       in.MaxTokens,
			ThinkingEnabled: thinkingEnabled,
			ReasoningEffort: nonEmptyStr(in.ReasoningEffort, existing.ReasoningEffort),
		}.Normalize()
		testedModel = merged.Model
		settings := s.engine.GetSettings()
		var client agent.LLMClient
		client, err = agent.NewLLMClientWithProxy(merged, merged.ProxyURL, settings.NoProxy)
		if err == nil {
			err = client.TestConnection(r.Context())
		}
	} else {
		err = s.engine.TestLLMConnection(r.Context())
	}

	latencyMs := time.Since(start).Milliseconds()
	if err != nil {
		writeJSON(w, http.StatusOK, apiLLMTestResult{
			OK:        false,
			Message:   err.Error(),
			Model:     testedModel,
			LatencyMs: latencyMs,
		})
		return
	}

	writeJSON(w, http.StatusOK, apiLLMTestResult{
		OK:        true,
		Message:   "模型连通性测试通过，可正常发起自主探索任务。",
		Model:     testedModel,
		LatencyMs: latencyMs,
	})
}

// --- Multi-Profile LLM Pool & Routing Handlers ---

func (s *Server) handleListLLMProfiles(w http.ResponseWriter, _ *http.Request) {
	pool := s.engine.LLMPool()
	writeJSON(w, http.StatusOK, map[string]any{
		"profiles":          pool.ListProfiles(),
		"routing":           pool.GetRouting(),
		"active_profile_id": pool.GetActiveProfileID(),
	})
}

func (s *Server) handleActivateLLMProfile(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	prof, ok := s.engine.LLMPool().ActivateProfile(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到对应的模型配置"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"active_profile_id": prof.ID,
		"profile":           prof,
	})
}

func (s *Server) handleCreateLLMProfile(w http.ResponseWriter, r *http.Request) {
	var in upsertLLMProfilePayload
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体 JSON 格式无效"})
		return
	}

	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	thinking := false
	if in.ThinkingEnabled != nil {
		thinking = *in.ThinkingEnabled
	} else {
		eff := strings.ToLower(strings.TrimSpace(in.ReasoningEffort))
		if eff == agent.ReasoningEffortLow || eff == agent.ReasoningEffortMedium || eff == agent.ReasoningEffortHigh || eff == agent.ReasoningEffortMax {
			thinking = true
		}
	}

	proxyURL := ""
	if in.ProxyURL != nil {
		proxyURL = strings.TrimSpace(*in.ProxyURL)
	}

	prof, err := s.engine.LLMPool().UpsertProfile(agent.LLMProfile{
		ID:              strings.TrimSpace(in.ID),
		Name:            strings.TrimSpace(in.Name),
		Provider:        in.Provider,
		BaseURL:         in.BaseURL,
		APIKey:          in.APIKey,
		ProxyURL:        proxyURL,
		Model:           in.Model,
		MaxTokens:       in.MaxTokens,
		ContextWindow:   in.ContextWindow,
		ThinkingEnabled: thinking,
		ReasoningEffort: in.ReasoningEffort,
		Enabled:         enabled,
		Priority:        in.Priority,
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, prof)
}

func (s *Server) handleUpdateLLMProfile(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	pool := s.engine.LLMPool()
	existing, ok := pool.GetProfile(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到对应的模型配置"})
		return
	}

	var in upsertLLMProfilePayload
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体 JSON 格式无效"})
		return
	}

	enabled := existing.Enabled
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	effort := existing.ReasoningEffort
	if strings.TrimSpace(in.ReasoningEffort) != "" {
		effort = in.ReasoningEffort
	}
	thinking := existing.ThinkingEnabled
	if in.ThinkingEnabled != nil {
		thinking = *in.ThinkingEnabled
	} else if strings.TrimSpace(in.ReasoningEffort) != "" {
		eff := strings.ToLower(strings.TrimSpace(in.ReasoningEffort))
		thinking = eff == agent.ReasoningEffortLow || eff == agent.ReasoningEffortMedium || eff == agent.ReasoningEffortHigh || eff == agent.ReasoningEffortMax
	}

	proxyURL := existing.ProxyURL
	if in.ProxyURL != nil {
		proxyURL = strings.TrimSpace(*in.ProxyURL)
	}

	updated, err := pool.UpsertProfile(agent.LLMProfile{
		ID:              id,
		Name:            nonEmptyStr(in.Name, existing.Name),
		Provider:        nonEmptyStr(in.Provider, existing.Provider),
		BaseURL:         in.BaseURL,
		APIKey:          in.APIKey, // Empty string preserves existing key inside UpsertProfile
		ProxyURL:        proxyURL,
		Model:           in.Model,
		MaxTokens:       in.MaxTokens,
		ContextWindow:   in.ContextWindow,
		ThinkingEnabled: thinking,
		ReasoningEffort: effort,
		Enabled:         enabled,
		Priority:        in.Priority,
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteLLMProfile(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if !s.engine.LLMPool().DeleteProfile(id) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到对应的模型配置"})
		return
	}
	s.engine.SyncAgentsFromRouting(s.engine.LLMPool().GetRouting())
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted_id": id})
}

func (s *Server) handleTestLLMProfile(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	prof, ok := s.engine.LLMPool().GetProfile(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到对应的模型配置"})
		return
	}

	start := time.Now()
	err := s.engine.LLMPool().TestProfile(r.Context(), id)
	latencyMs := time.Since(start).Milliseconds()
	if err != nil {
		writeJSON(w, http.StatusOK, apiLLMTestResult{
			OK:        false,
			Message:   err.Error(),
			Model:     prof.Model,
			LatencyMs: latencyMs,
		})
		return
	}
	writeJSON(w, http.StatusOK, apiLLMTestResult{
		OK:        true,
		Message:   "模型连通性测试通过。",
		Model:     prof.Model,
		LatencyMs: latencyMs,
	})
}

func (s *Server) handleUpdateLLMRouting(w http.ResponseWriter, r *http.Request) {
	var in agent.LLMRouting
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体 JSON 格式无效"})
		return
	}
	updated := s.engine.LLMPool().SetRouting(in)
	s.engine.SyncAgentsFromRouting(updated)
	writeJSON(w, http.StatusOK, map[string]any{"routing": updated})
}

func (s *Server) handleGetLLMUsage(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.engine.LLMPool().GetUsage())
}

func (s *Server) handleListLLMModels(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Provider  string  `json:"provider"`
		BaseURL   string  `json:"base_url"`
		APIKey    string  `json:"api_key"`
		ProfileID string  `json:"profile_id"`
		ProxyURL  *string `json:"proxy_url,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体 JSON 格式无效"})
		return
	}

	provider := strings.TrimSpace(in.Provider)
	baseURL := strings.TrimSpace(in.BaseURL)
	apiKey := strings.TrimSpace(in.APIKey)
	proxyURL := ""
	if in.ProxyURL != nil {
		proxyURL = strings.TrimSpace(*in.ProxyURL)
	}

	if pid := strings.TrimSpace(in.ProfileID); pid != "" {
		if prof, ok := s.engine.LLMPool().GetProfile(pid); ok {
			if apiKey == "" {
				apiKey = prof.APIKey
			}
			if provider == "" {
				provider = prof.Provider
			}
			if baseURL == "" {
				baseURL = prof.BaseURL
			}
			if in.ProxyURL == nil {
				proxyURL = prof.ProxyURL
			}
		}
	}

	cfg := agent.LLMConfig{
		Provider: provider,
		BaseURL:  baseURL,
		APIKey:   apiKey,
		ProxyURL: proxyURL,
	}.Normalize()

	if cfg.APIKey == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": agent.ErrLLMNotConfigured.Error()})
		return
	}

	settings := s.engine.GetSettings()
	models, err := agent.ListProviderModels(r.Context(), cfg, cfg.ProxyURL, settings.NoProxy)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"models": models,
	})
}
