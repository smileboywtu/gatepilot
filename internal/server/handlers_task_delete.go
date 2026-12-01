package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/engine"
)

type apiTaskDeletePreview struct {
	engine.TaskDeletePreview
	Name string `json:"name"`
}

type apiBatchTaskDeletePreview struct {
	Items      []apiTaskDeletePreview               `json:"items"`
	MissingIDs []string                             `json:"missing_ids"`
	Summary    engine.BatchTaskDeletePreviewSummary `json:"summary"`
}

type batchDeleteTasksPayload struct {
	TaskIDs             []string                  `json:"task_ids"`
	Options             *engine.DeleteTaskOptions `json:"options,omitempty"`
	DeleteConversations bool                      `json:"delete_conversations"`
	DeleteTraces        bool                      `json:"delete_traces"`
	DeleteTraffic       bool                      `json:"delete_traffic"`
	DeleteFindings      bool                      `json:"delete_findings"`
	DeleteAssets        bool                      `json:"delete_assets"`
	PruneOrphanTarget   bool                      `json:"prune_orphan_target"`
	Force               bool                      `json:"force"`
}

func (p batchDeleteTasksPayload) resolvedOptions() engine.DeleteTaskOptions {
	if p.Options != nil {
		return *p.Options
	}
	return engine.DeleteTaskOptions{
		DeleteConversations: p.DeleteConversations,
		DeleteTraces:        p.DeleteTraces,
		DeleteTraffic:       p.DeleteTraffic,
		DeleteFindings:      p.DeleteFindings,
		DeleteAssets:        p.DeleteAssets,
		PruneOrphanTarget:   p.PruneOrphanTarget,
		Force:               p.Force,
	}
}

func (s *Server) deleteTaskName(taskID string) {
	s.metaMu.Lock()
	delete(s.taskNames, taskID)
	s.metaMu.Unlock()
}

func (s *Server) handlePreviewTaskDelete(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	preview, err := s.engine.PreviewTaskDelete(r.Context(), taskID)
	if errors.Is(err, engine.ErrTaskNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"code": "TASK_NOT_FOUND", "error": "任务不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"code": "PREVIEW_FAILED", "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, apiTaskDeletePreview{
		TaskDeletePreview: preview,
		Name:              s.getTaskName(preview.TaskID, preview.TargetURL),
	})
}

func (s *Server) handlePreviewBatchTaskDelete(w http.ResponseWriter, r *http.Request) {
	var payload struct {
		TaskIDs []string `json:"task_ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "INVALID_REQUEST", "error": "请求体 JSON 格式无效"})
		return
	}
	if len(payload.TaskIDs) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "INVALID_REQUEST", "error": "task_ids 不能为空"})
		return
	}
	preview, err := s.engine.PreviewBatchTaskDelete(r.Context(), payload.TaskIDs)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "INVALID_REQUEST", "error": err.Error()})
		return
	}

	items := make([]apiTaskDeletePreview, 0, len(preview.Items))
	for _, it := range preview.Items {
		items = append(items, apiTaskDeletePreview{
			TaskDeletePreview: it,
			Name:              s.getTaskName(it.TaskID, it.TargetURL),
		})
	}
	writeJSON(w, http.StatusOK, apiBatchTaskDeletePreview{
		Items:      items,
		MissingIDs: preview.MissingIDs,
		Summary:    preview.Summary,
	})
}

func (s *Server) handleDeleteTask(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	if taskID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "INVALID_REQUEST", "error": "任务 ID 不能为空"})
		return
	}

	var opts engine.DeleteTaskOptions
	if r.Body != nil {
		if err := json.NewDecoder(r.Body).Decode(&opts); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"code": "INVALID_REQUEST", "error": "请求体 JSON 格式无效"})
			return
		}
	}

	res, err := s.engine.DeleteTask(r.Context(), taskID, opts)
	if err != nil {
		s.writeTaskDeleteError(w, err)
		return
	}
	s.deleteTaskName(taskID)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleDeleteTasksBatch(w http.ResponseWriter, r *http.Request) {
	var payload batchDeleteTasksPayload
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "INVALID_REQUEST", "error": "请求体 JSON 格式无效"})
		return
	}
	if len(payload.TaskIDs) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "INVALID_REQUEST", "error": "task_ids 不能为空"})
		return
	}

	res, err := s.engine.DeleteTasksBatch(r.Context(), payload.TaskIDs, payload.resolvedOptions())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "INVALID_REQUEST", "error": err.Error()})
		return
	}
	for _, it := range res.Items {
		if it.OK {
			s.deleteTaskName(it.TaskID)
		}
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleListConversations(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 200
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			limit = v
		}
	}
	detachedOnly := strings.EqualFold(strings.TrimSpace(q.Get("detached_only")), "true") ||
		strings.TrimSpace(q.Get("detached_only")) == "1"

	items, err := s.engine.ListConversations(r.Context(), db.ConversationQuery{
		TaskID:       strings.TrimSpace(q.Get("task_id")),
		SourceTaskID: strings.TrimSpace(q.Get("source_task_id")),
		DetachedOnly: detachedOnly,
		Limit:        limit,
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if items == nil {
		items = make([]db.ConversationMessageRecord, 0)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"total": len(items),
	})
}

func (s *Server) handleListTaskDeleteAudits(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 50
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			limit = v
		}
	}
	items, err := s.engine.ListTaskDeleteAudits(r.Context(), strings.TrimSpace(q.Get("task_id")), limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if items == nil {
		items = make([]db.TaskDeleteAuditRecord, 0)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"total": len(items),
	})
}

func (s *Server) writeTaskDeleteError(w http.ResponseWriter, err error) {
	code := engine.ClassifyDeleteErrorCode(err)
	switch {
	case errors.Is(err, engine.ErrTaskRunning):
		writeJSON(w, http.StatusConflict, map[string]any{
			"code":  code,
			"error": "任务处于运行或暂停状态，默认拦截删除；请勾选「强制停止并删除」后重试",
		})
	case errors.Is(err, engine.ErrTaskDeleting):
		writeJSON(w, http.StatusConflict, map[string]any{
			"code":  code,
			"error": "任务正在删除中，请勿重复提交",
		})
	case errors.Is(err, engine.ErrTaskDeleteDrainTimeout):
		writeJSON(w, http.StatusConflict, map[string]any{
			"code":  code,
			"error": "停止运行中任务排空超时，任务已安全回滚为暂停状态，请稍后重试",
		})
	default:
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"code":  code,
			"error": err.Error(),
		})
	}
}
