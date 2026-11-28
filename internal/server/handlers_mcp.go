package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/smileboywtu/gatepilot/internal/mcp"
)

type upsertMCPServerPayload struct {
	ID        string            `json:"id,omitempty"`
	Name      string            `json:"name"`
	Transport string            `json:"transport"`
	URL       string            `json:"url"`
	Headers   map[string]string `json:"headers,omitempty"`
	Enabled   *bool             `json:"enabled,omitempty"`
}

func (s *Server) handleListMCPServers(w http.ResponseWriter, _ *http.Request) {
	servers := s.engine.MCP().ListServersMasked()
	if servers == nil {
		servers = make([]mcp.ServerConfig, 0)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"servers": servers,
	})
}

func (s *Server) handleCreateMCPServer(w http.ResponseWriter, r *http.Request) {
	var in upsertMCPServerPayload
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体 JSON 格式无效"})
		return
	}

	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}

	created, err := s.engine.MCP().UpsertServer(mcp.ServerConfig{
		ID:        strings.TrimSpace(in.ID),
		Name:      in.Name,
		Transport: in.Transport,
		URL:       in.URL,
		Headers:   in.Headers,
		Enabled:   enabled,
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, created.MaskedCopy())
}

func (s *Server) handleUpdateMCPServer(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	existing, ok := s.engine.MCP().GetServer(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到对应的 MCP 服务"})
		return
	}

	var in upsertMCPServerPayload
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体 JSON 格式无效"})
		return
	}

	enabled := existing.Enabled
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = existing.Name
	}
	transport := strings.TrimSpace(in.Transport)
	if transport == "" {
		transport = existing.Transport
	}
	urlStr := strings.TrimSpace(in.URL)
	if urlStr == "" {
		urlStr = existing.URL
	}
	headers := in.Headers
	if headers == nil {
		headers = existing.Headers
	}

	updated, err := s.engine.MCP().UpsertServer(mcp.ServerConfig{
		ID:        id,
		Name:      name,
		Transport: transport,
		URL:       urlStr,
		Headers:   headers,
		Enabled:   enabled,
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, updated.MaskedCopy())
}

func (s *Server) handleDeleteMCPServer(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	err := s.engine.MCP().DeleteServer(id)
	if errors.Is(err, mcp.ErrServerNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到对应的 MCP 服务"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"deleted_id": id,
	})
}

func (s *Server) handleSyncMCPServer(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	synced, err := s.engine.MCP().SyncServer(r.Context(), id)
	if errors.Is(err, mcp.ErrServerNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到对应的 MCP 服务"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error":  err.Error(),
			"server": synced.MaskedCopy(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"server": synced.MaskedCopy(),
	})
}

func (s *Server) handleTestMCPServer(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	res, err := s.engine.MCP().TestServer(r.Context(), id)
	if errors.Is(err, mcp.ErrServerNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到对应的 MCP 服务"})
		return
	}
	writeJSON(w, http.StatusOK, res)
}
