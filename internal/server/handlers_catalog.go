package server

import (
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/smileboywtu/gatepilot/internal/agent"
	"github.com/smileboywtu/gatepilot/internal/netproxy"
)

// --- System Settings & Global Broadcast Board ---

type updateWebSearchPayload struct {
	Enabled        *bool   `json:"enabled,omitempty"`
	Provider       *string `json:"provider,omitempty"`
	APIKey         *string `json:"api_key,omitempty"`
	BaseURL        *string `json:"base_url,omitempty"`
	MaxResults     *int    `json:"max_results,omitempty"`
	SearchProxyURL *string `json:"search_proxy_url,omitempty"`
}

type updateSettingsPayload struct {
	DefaultWorkerConcurrency *int                    `json:"default_worker_concurrency,omitempty"`
	DefaultTimeoutMinutes    *int                    `json:"default_timeout_minutes,omitempty"`
	WrapupGraceSeconds       *int                    `json:"wrapup_grace_seconds,omitempty"`
	GlobalProxyURL           *string                 `json:"global_proxy_url,omitempty"`
	RequestProxyURL          *string                 `json:"request_proxy_url,omitempty"`
	SearchProxyURL           *string                 `json:"search_proxy_url,omitempty"`
	NoProxy                  *string                 `json:"no_proxy,omitempty"`
	ProbeInsecureSkipVerify  *bool                   `json:"probe_insecure_skip_verify,omitempty"`
	ProbeAllowLegacyTLS      *bool                   `json:"probe_allow_legacy_tls,omitempty"`
	ProbeCustomCAPEM         *string                 `json:"probe_custom_ca_pem,omitempty"`
	WebSearch                *updateWebSearchPayload `json:"web_search,omitempty"`
}

func (s *Server) handleGetSettings(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.engine.GetSettings())
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var in updateSettingsPayload
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体 JSON 格式无效"})
		return
	}

	merged := s.engine.GetSettings()
	if in.DefaultWorkerConcurrency != nil {
		merged.DefaultWorkerConcurrency = *in.DefaultWorkerConcurrency
	}
	if in.DefaultTimeoutMinutes != nil {
		merged.DefaultTimeoutMinutes = *in.DefaultTimeoutMinutes
	}
	if in.WrapupGraceSeconds != nil {
		merged.WrapupGraceSeconds = *in.WrapupGraceSeconds
	}
	if in.RequestProxyURL != nil {
		merged.RequestProxyURL = strings.TrimSpace(*in.RequestProxyURL)
	}
	if in.NoProxy != nil {
		merged.NoProxy = strings.TrimSpace(*in.NoProxy)
	}
	if in.ProbeInsecureSkipVerify != nil {
		merged.ProbeInsecureSkipVerify = *in.ProbeInsecureSkipVerify
	}
	if in.ProbeAllowLegacyTLS != nil {
		merged.ProbeAllowLegacyTLS = *in.ProbeAllowLegacyTLS
	}
	if in.ProbeCustomCAPEM != nil {
		merged.ProbeCustomCAPEM = strings.TrimSpace(*in.ProbeCustomCAPEM)
	}
	if merged.ProbeCustomCAPEM != "" {
		pool := x509.NewCertPool()
		if ok := pool.AppendCertsFromPEM([]byte(merged.ProbeCustomCAPEM)); !ok {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "probe_custom_ca_pem: 无效的 CA PEM 证书格式"})
			return
		}
	}
	if in.SearchProxyURL != nil && (in.WebSearch == nil || in.WebSearch.SearchProxyURL == nil) {
		merged.WebSearch.SearchProxyURL = strings.TrimSpace(*in.SearchProxyURL)
	}
	if in.WebSearch != nil {
		if in.WebSearch.Enabled != nil {
			merged.WebSearch.Enabled = *in.WebSearch.Enabled
		}
		if in.WebSearch.Provider != nil && strings.TrimSpace(*in.WebSearch.Provider) != "" {
			merged.WebSearch.Provider = strings.TrimSpace(*in.WebSearch.Provider)
		}
		if in.WebSearch.APIKey != nil && strings.TrimSpace(*in.WebSearch.APIKey) != "" {
			merged.WebSearch.APIKey = strings.TrimSpace(*in.WebSearch.APIKey)
		}
		if in.WebSearch.BaseURL != nil {
			merged.WebSearch.BaseURL = strings.TrimSpace(*in.WebSearch.BaseURL)
		}
		if in.WebSearch.MaxResults != nil {
			merged.WebSearch.MaxResults = *in.WebSearch.MaxResults
		}
		if in.WebSearch.SearchProxyURL != nil {
			merged.WebSearch.SearchProxyURL = strings.TrimSpace(*in.WebSearch.SearchProxyURL)
		}
	}

	for field, rawProxy := range map[string]string{
		"request_proxy_url":           merged.RequestProxyURL,
		"web_search.search_proxy_url": merged.WebSearch.SearchProxyURL,
	} {
		if rawProxy != "" {
			if _, err := netproxy.ValidateProxyURL(rawProxy); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": field + ": " + err.Error()})
				return
			}
		}
	}

	updated := s.engine.SetSettings(merged)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleTestProxy(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ProxyURL string `json:"proxy_url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体 JSON 格式无效"})
		return
	}

	start := time.Now()
	err := netproxy.TestProxy(r.Context(), in.ProxyURL)
	latencyMs := time.Since(start).Milliseconds()
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":         false,
			"latency_ms": latencyMs,
			"message":    err.Error(),
			"error":      err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"latency_ms": latencyMs,
		"message":    "代理连接测试通过。",
	})
}

func (s *Server) handleTestSearch(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	trimmed := strings.TrimSpace(string(raw))

	var in struct {
		Query          string `json:"query"`
		Provider       string `json:"provider,omitempty"`
		APIKey         string `json:"api_key,omitempty"`
		BaseURL        string `json:"base_url,omitempty"`
		MaxResults     int    `json:"max_results,omitempty"`
		SearchProxyURL string `json:"search_proxy_url,omitempty"`
	}
	if trimmed != "" && trimmed != "{}" {
		if err := json.Unmarshal(raw, &in); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体 JSON 格式无效"})
			return
		}
	}

	settings := s.engine.GetSettings()
	wsCfg := settings.WebSearch
	if strings.TrimSpace(in.Provider) != "" {
		wsCfg.Provider = in.Provider
	}
	if strings.TrimSpace(in.APIKey) != "" {
		wsCfg.APIKey = in.APIKey
	}
	if strings.TrimSpace(in.BaseURL) != "" {
		wsCfg.BaseURL = in.BaseURL
	}
	if in.MaxResults > 0 {
		wsCfg.MaxResults = in.MaxResults
	}
	if strings.TrimSpace(in.SearchProxyURL) != "" {
		wsCfg.SearchProxyURL = in.SearchProxyURL
	}

	query := strings.TrimSpace(in.Query)
	if query == "" {
		query = "gatepilot"
	}

	searcher, err := agent.NewWebSearcher(wsCfg, settings.NoProxy)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      false,
			"results": []agent.SearchResult{},
			"error":   err.Error(),
		})
		return
	}

	results, err := searcher.Search(r.Context(), query, wsCfg.MaxResults)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      false,
			"results": []agent.SearchResult{},
			"error":   err.Error(),
		})
		return
	}
	if results == nil {
		results = []agent.SearchResult{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"results": results,
		"error":   "",
	})
}

func (s *Server) handleListBroadcasts(w http.ResponseWriter, r *http.Request) {
	limit := 30
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"broadcasts": s.engine.ListBroadcasts(limit),
	})
}

// --- Agent Management ---

func (s *Server) handleListAgents(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"agents": s.engine.Agents().ListAgents(),
	})
}

func (s *Server) handleUpdateAgent(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	var patch agent.AgentUpdatePatch
	if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体 JSON 格式无效"})
		return
	}
	updated, ok := s.engine.Agents().UpdateAgent(id, patch)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到对应的 Agent"})
		return
	}
	if patch.LLMProfileID != nil {
		s.engine.SyncRoutingFromAgent(id, *patch.LLMProfileID)
	}
	writeJSON(w, http.StatusOK, updated)
}

// --- Tool Catalog ---

func (s *Server) handleListTools(w http.ResponseWriter, _ *http.Request) {
	tools := s.engine.Tools().ListTools()
	if mcpMgr := s.engine.MCP(); mcpMgr != nil {
		for _, rt := range mcpMgr.ListEnabledTools() {
			display := strings.TrimSpace(rt.Name)
			if display == "" {
				display = rt.QualifiedName
			}
			tools = append(tools, agent.ToolSpec{
				Name:             rt.QualifiedName,
				DisplayName:      display,
				Category:         "mcp",
				Description:      rt.Description,
				ParametersSchema: rt.InputSchema,
				Enabled:          s.engine.Tools().IsEnabled(rt.QualifiedName),
				CallCount:        0,
			})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tools": tools,
	})
}

func (s *Server) handleUpdateTool(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PathValue("name"))
	var payload struct {
		Enabled *bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload.Enabled == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体必须包含 enabled 布尔字段"})
		return
	}
	updated, ok := s.engine.Tools().SetToolEnabled(name, *payload.Enabled)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到对应的工具"})
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

// --- Skill Management ---

func (s *Server) handleListSkills(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"skills": s.engine.Skills().ListSkills(),
	})
}

func (s *Server) handleCreateSkill(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID          string `json:"id,omitempty"`
		Name        string `json:"name"`
		Category    string `json:"category"`
		Description string `json:"description"`
		Content     string `json:"content"`
		Enabled     *bool  `json:"enabled,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体 JSON 格式无效"})
		return
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	created, err := s.engine.Skills().CreateSkill(agent.SkillSpec{
		ID:          in.ID,
		Name:        in.Name,
		Category:    in.Category,
		Description: in.Description,
		Content:     in.Content,
		Enabled:     enabled,
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleUpdateSkill(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	existing, ok := s.engine.Skills().GetSkill(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": agent.ErrSkillNotFound.Error()})
		return
	}
	var in struct {
		Name        string `json:"name"`
		Category    string `json:"category"`
		Description string `json:"description"`
		Content     string `json:"content"`
		Enabled     *bool  `json:"enabled,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体 JSON 格式无效"})
		return
	}
	enabled := existing.Enabled
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	updated, err := s.engine.Skills().UpdateSkill(id, agent.SkillSpec{
		Name:        in.Name,
		Category:    in.Category,
		Description: in.Description,
		Content:     in.Content,
		Enabled:     enabled,
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteSkill(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	err := s.engine.Skills().DeleteSkill(id)
	if errors.Is(err, agent.ErrSkillNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
		return
	}
	if errors.Is(err, agent.ErrBuiltinSkill) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted_id": id})
}
