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
	Provider   string `json:"provider"`
	BaseURL    string `json:"base_url"`
	MaskedKey  string `json:"masked_key"`
	Model      string `json:"model"`
	MaxTokens  int    `json:"max_tokens"`
	Configured bool   `json:"configured"`
}

type updateLLMConfigPayload struct {
	Provider  string `json:"provider"`
	BaseURL   string `json:"base_url"`
	APIKey    string `json:"api_key"`
	Model     string `json:"model"`
	MaxTokens int    `json:"max_tokens"`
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
		Provider:   norm.Provider,
		BaseURL:    norm.BaseURL,
		MaskedKey:  norm.MaskedKey(),
		Model:      norm.Model,
		MaxTokens:  norm.MaxTokens,
		Configured: norm.Configured,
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

	// Preserve existing API key when omitted on PUT.
	apiKey := strings.TrimSpace(in.APIKey)
	if apiKey == "" {
		apiKey = existing.APIKey
	}

	updated := agent.LLMConfig{
		Provider:  provider,
		BaseURL:   baseURL,
		APIKey:    apiKey,
		Model:     model,
		MaxTokens: maxTokens,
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
		merged := agent.LLMConfig{
			Provider:  nonEmptyStr(in.Provider, existing.Provider),
			BaseURL:   nonEmptyStr(in.BaseURL, existing.BaseURL),
			APIKey:    nonEmptyStr(in.APIKey, existing.APIKey),
			Model:     nonEmptyStr(in.Model, existing.Model),
			MaxTokens: in.MaxTokens,
		}.Normalize()
		testedModel = merged.Model
		var client agent.LLMClient
		client, err = agent.NewLLMClient(merged, nil)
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
