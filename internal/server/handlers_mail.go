package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/smileboywtu/gatepilot/internal/mail"
)

type mailTestResponse struct {
	OK         bool   `json:"ok"`
	StatusCode int    `json:"status_code,omitempty"`
	LatencyMs  int64  `json:"latency_ms,omitempty"`
	Message    string `json:"message"`
	CheckedAt  string `json:"checked_at"`
}

func (s *Server) handleGetMailConfig(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.mailProvider.Config())
}

func (s *Server) handleUpdateMailConfig(w http.ResponseWriter, r *http.Request) {
	var cfg mail.CloudflareConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json payload"})
		return
	}
	cfg.Mode = strings.ToLower(strings.TrimSpace(cfg.Mode))
	if cfg.Mode == "" {
		cfg.Mode = mail.ModePull
	}
	if cfg.Mode != mail.ModePull && cfg.Mode != mail.ModePush {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "mode must be pull or push"})
		return
	}
	s.mailProvider.UpdateConfig(cfg)
	writeJSON(w, http.StatusOK, s.mailProvider.Config())
}

func (s *Server) handleTestMailConfig(w http.ResponseWriter, r *http.Request) {
	provider := s.mailProvider

	raw, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if strings.TrimSpace(string(raw)) != "" {
		var override mail.CloudflareConfig
		if err := json.Unmarshal(raw, &override); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json payload"})
			return
		}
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
			StatusCode: statusCode,
			LatencyMs:  latency,
			Message:    err.Error(),
			CheckedAt:  time.Now().UTC().Format(time.RFC3339),
		})
		return
	}

	writeJSON(w, http.StatusOK, mailTestResponse{
		OK:         true,
		StatusCode: http.StatusOK,
		LatencyMs:  latency,
		Message:    "Cloudflare Email Worker health check passed.",
		CheckedAt:  time.Now().UTC().Format(time.RFC3339),
	})
}

func (s *Server) handleMailWebhook(w http.ResponseWriter, r *http.Request) {
	s.mailProvider.HTTPWebhookHandler("").ServeHTTP(w, r)
}
