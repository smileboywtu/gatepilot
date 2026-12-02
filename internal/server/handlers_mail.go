package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/smileboywtu/gatepilot/internal/agent"
	"github.com/smileboywtu/gatepilot/internal/mail"
)

type apiMailConfig struct {
	Domain      string `json:"domain"`
	Mode        string `json:"mode"`
	WorkerURL   string `json:"worker_url"`
	WebhookURL  string `json:"webhook_url"`
	SecretToken string `json:"secret_token"`
	MaskedToken string `json:"masked_token,omitempty"`
	HasSecret   bool   `json:"has_secret"`
	Enabled     bool   `json:"enabled"`
	Configured  bool   `json:"configured"`
}

type mailTestResponse struct {
	OK         bool   `json:"ok"`
	Status     string `json:"status,omitempty"`
	StatusCode int    `json:"status_code,omitempty"`
	LatencyMs  int64  `json:"latency_ms,omitempty"`
	Message    string `json:"message"`
	CheckedAt  string `json:"checked_at"`
}

func toAPIMailConfig(cfg mail.CloudflareConfig) apiMailConfig {
	configured := cfg.Enabled && strings.TrimSpace(cfg.Domain) != "" &&
		(strings.TrimSpace(cfg.WorkerURL) != "" || strings.EqualFold(cfg.Mode, mail.ModePush))
	rawSecret := strings.TrimSpace(cfg.SecretToken)
	return apiMailConfig{
		Domain:      cfg.Domain,
		Mode:        cfg.Mode,
		WorkerURL:   cfg.WorkerURL,
		WebhookURL:  cfg.WebhookURL,
		SecretToken: "",
		MaskedToken: agent.MaskAPIKey(rawSecret),
		HasSecret:   rawSecret != "",
		Enabled:     cfg.Enabled,
		Configured:  configured,
	}
}

func resolvePreservedMailSecret(incoming, existing string) string {
	trimmed := strings.TrimSpace(incoming)
	prev := strings.TrimSpace(existing)
	if trimmed == "" {
		return prev
	}
	if prev != "" && trimmed == agent.MaskAPIKey(prev) {
		return prev
	}
	return trimmed
}

func (s *Server) handleGetMailConfig(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, toAPIMailConfig(s.mailProvider.Config()))
}

func (s *Server) handleUpdateMailConfig(w http.ResponseWriter, r *http.Request) {
	var cfg mail.CloudflareConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体 JSON 格式无效"})
		return
	}
	cfg.Mode = strings.ToLower(strings.TrimSpace(cfg.Mode))
	if cfg.Mode == "" {
		cfg.Mode = mail.ModePull
	}
	if cfg.Mode != mail.ModePull && cfg.Mode != mail.ModePush {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "mode 仅支持 pull 或 push"})
		return
	}
	prev := s.mailProvider.Config()
	cfg.SecretToken = resolvePreservedMailSecret(cfg.SecretToken, prev.SecretToken)
	s.mailProvider.UpdateConfig(cfg)
	if cfg.Enabled && strings.TrimSpace(cfg.Domain) != "" {
		s.engine.SetMailChannel(s.mailProvider)
	} else {
		s.engine.SetMailChannel(nil)
	}
	writeJSON(w, http.StatusOK, toAPIMailConfig(s.mailProvider.Config()))
}

func (s *Server) handleTestMailConfig(w http.ResponseWriter, r *http.Request) {
	provider := s.mailProvider

	raw, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	trimmed := strings.TrimSpace(string(raw))
	if trimmed != "" && trimmed != "{}" {
		var override mail.CloudflareConfig
		if err := json.Unmarshal(raw, &override); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体 JSON 格式无效"})
			return
		}
		prev := s.mailProvider.Config()
		override.SecretToken = resolvePreservedMailSecret(override.SecretToken, prev.SecretToken)
		provider = mail.NewCloudflareProvider(override)
	}

	start := time.Now()
	err := provider.TestConnectivity(r.Context())
	latency := time.Since(start).Milliseconds()

	if err != nil {
		statusCode := http.StatusBadGateway
		if errors.Is(err, mail.ErrInvalidConfig) {
			statusCode = http.StatusBadRequest
		} else if errors.Is(err, mail.ErrUnauthorized) {
			statusCode = http.StatusUnauthorized
		}
		writeJSON(w, http.StatusOK, mailTestResponse{
			OK:         false,
			Status:     "error",
			StatusCode: statusCode,
			LatencyMs:  latency,
			Message:    err.Error(),
			CheckedAt:  time.Now().UTC().Format(time.RFC3339),
		})
		return
	}

	writeJSON(w, http.StatusOK, mailTestResponse{
		OK:         true,
		Status:     "ok",
		StatusCode: http.StatusOK,
		LatencyMs:  latency,
		Message:    "Cloudflare Email Worker 连通性检查通过。",
		CheckedAt:  time.Now().UTC().Format(time.RFC3339),
	})
}

func (s *Server) handleMailWebhook(w http.ResponseWriter, r *http.Request) {
	s.mailProvider.HTTPWebhookHandler("").ServeHTTP(w, r)
}
