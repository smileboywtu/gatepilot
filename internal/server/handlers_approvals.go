package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/smileboywtu/gatepilot/internal/engine"
)

func (s *Server) handleListTaskApprovals(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	approvals, mode, err := s.engine.ListTaskApprovals(taskID)
	if errors.Is(err, engine.ErrTaskNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if approvals == nil {
		approvals = []engine.ApprovalRecord{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"approvals":      approvals,
		"intercept_mode": string(mode),
	})
}

func (s *Server) handleUpdateTaskIntercept(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	var payload struct {
		InterceptMode string `json:"intercept_mode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体 JSON 格式无效"})
		return
	}
	raw := strings.ToLower(strings.TrimSpace(payload.InterceptMode))
	if raw != string(engine.InterceptModeOff) && raw != string(engine.InterceptModeManual) && raw != string(engine.InterceptModeCustody) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "intercept_mode 仅支持 off / manual / custody"})
		return
	}
	mode, err := s.engine.SetTaskInterceptMode(taskID, engine.InterceptMode(raw))
	if errors.Is(err, engine.ErrTaskNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"intercept_mode": string(mode),
	})
}

func (s *Server) handleListAllApprovals(w http.ResponseWriter, r *http.Request) {
	limit := 100
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		if n, err := strconv.Atoi(rawLimit); err == nil && n > 0 && n <= 500 {
			limit = n
		}
	}
	approvals := s.engine.ListAllApprovals(limit)
	if approvals == nil {
		approvals = []engine.ApprovalRecord{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"approvals": approvals,
	})
}

func (s *Server) handleDecideApproval(w http.ResponseWriter, r *http.Request) {
	approvalID := strings.TrimSpace(r.PathValue("id"))
	var payload struct {
		Decision string `json:"decision"`
		Note     string `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体 JSON 格式无效"})
		return
	}
	rec, err := s.engine.DecideApproval(approvalID, payload.Decision, payload.Note)
	if errors.Is(err, engine.ErrApprovalNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "审批记录不存在"})
		return
	}
	if errors.Is(err, engine.ErrApprovalDecided) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "该审批记录已裁决", "approval": rec})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) handleGetInterceptConfig(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.engine.GetInterceptConfig())
}

func (s *Server) handleUpdateInterceptConfig(w http.ResponseWriter, r *http.Request) {
	var payload engine.InterceptConfig
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体 JSON 格式无效"})
		return
	}
	if rawMode := strings.ToLower(strings.TrimSpace(string(payload.DefaultMode))); rawMode != "" {
		if rawMode != string(engine.InterceptModeOff) &&
			rawMode != string(engine.InterceptModeManual) &&
			rawMode != string(engine.InterceptModeCustody) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "default_mode 仅支持 off / manual / custody"})
			return
		}
	}
	if rawFallback := strings.ToLower(strings.TrimSpace(payload.CustodyFallback)); rawFallback != "" {
		if rawFallback != engine.CustodyFallbackEscalateManual && rawFallback != engine.CustodyFallbackAutoReject {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "custody_fallback 仅支持 escalate_manual / auto_reject"})
			return
		}
	}
	updated := s.engine.SetInterceptConfig(payload)
	writeJSON(w, http.StatusOK, updated)
}
