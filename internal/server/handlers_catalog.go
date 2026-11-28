package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/smileboywtu/gatepilot/internal/agent"
	"github.com/smileboywtu/gatepilot/internal/engine"
)

// --- System Settings & Global Broadcast Board ---

func (s *Server) handleGetSettings(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.engine.GetSettings())
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var in engine.SystemSettings
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体 JSON 格式无效"})
		return
	}
	updated := s.engine.SetSettings(in)
	writeJSON(w, http.StatusOK, updated)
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
	writeJSON(w, http.StatusOK, map[string]any{
		"tools": s.engine.Tools().ListTools(),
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
