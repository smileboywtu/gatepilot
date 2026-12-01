package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/smileboywtu/gatepilot/internal/agent"
	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/engine"
	"github.com/smileboywtu/gatepilot/internal/guardrails"
	"github.com/smileboywtu/gatepilot/internal/importer"
	"github.com/smileboywtu/gatepilot/internal/report"
)

// --- API DTOs matching web/src/api/types.ts 100% ---

type apiTask struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	TargetID          string   `json:"target_id,omitempty"`
	MainDomain        string   `json:"main_domain,omitempty"`
	Company           string   `json:"company,omitempty"`
	TargetURL         string   `json:"target_url"`
	PrimaryObjective  string   `json:"primary_objective,omitempty"`
	InterceptMode     string   `json:"intercept_mode,omitempty"`
	TemplateIDs       []string `json:"template_ids"`
	Note              string   `json:"note,omitempty"`
	AllowedHosts      []string `json:"allowed_hosts,omitempty"`
	MaxQPS            float64  `json:"max_qps,omitempty"`
	MaxRequests         int      `json:"max_requests"`
	RequestsUsed        int      `json:"requests_used"`
	LLMTotalTokens      int64    `json:"llm_total_tokens"`
	LLMPromptTokens     int64    `json:"llm_prompt_tokens"`
	LLMCompletionTokens int64    `json:"llm_completion_tokens"`
	LLMRequests         int64    `json:"llm_requests"`
	LLMFailedRequests   int64    `json:"llm_failed_requests"`
	WorkerConcurrency    int      `json:"worker_concurrency"`
	TimeoutMinutes       int      `json:"timeout_minutes"`
	WorkerTimeoutSeconds   int      `json:"worker_timeout_seconds,omitempty"`
	WrapupGraceSeconds     int      `json:"wrapup_grace_seconds,omitempty"`
	PlannerIntervalSeconds int      `json:"planner_interval_seconds,omitempty"`
	LLMChain           []string `json:"llm_chain,omitempty"`
	PlannerProfileID   string   `json:"planner_profile_id,omitempty"`
	WorkerProfileID    string   `json:"worker_profile_id,omitempty"`
	RetesterProfileID  string   `json:"retester_profile_id,omitempty"`
	DyeHeader         string   `json:"dye_header,omitempty"`
	DyeValue          string   `json:"dye_value,omitempty"`
	Status            string   `json:"status"`
	ErrorMessage      string   `json:"error_message,omitempty"`
	TerminalReason    string   `json:"terminal_reason,omitempty"`
	WrapupSummary     string   `json:"wrapup_summary,omitempty"`
	FindingsCount     int      `json:"findings_count"`
	CriticalCount     int      `json:"critical_count"`
	HighCount         int      `json:"high_count"`
	MediumCount       int      `json:"medium_count"`
	LowCount          int      `json:"low_count"`
	AssetsCount       int      `json:"assets_count"`
	CreatedAt         string   `json:"created_at"`
	UpdatedAt         string   `json:"updated_at,omitempty"`
	StartedAt         string   `json:"started_at,omitempty"`
	DeadlineAt        string   `json:"deadline_at,omitempty"`
	FinishedAt        string   `json:"finished_at,omitempty"`
}

type apiTodoItem struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	Priority  int    `json:"priority,omitempty"`
	Worker    string `json:"worker,omitempty"`
	Note      string `json:"note,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

type apiIntent struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	GoalID    string `json:"goal_id,omitempty"`
	Worker    string `json:"worker,omitempty"`
	Status    string `json:"status"`
	Priority  int    `json:"priority,omitempty"`
	Summary   string `json:"summary,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

type apiActivityEvent struct {
	ID        string         `json:"id"`
	TaskID    string         `json:"task_id,omitempty"`
	Type      string         `json:"type"`
	Actor     string         `json:"actor,omitempty"`
	Worker    string         `json:"worker,omitempty"`
	ToolName  string         `json:"tool_name,omitempty"`
	Title     string         `json:"title"`
	Detail    string         `json:"detail,omitempty"`
	Summary   string         `json:"summary,omitempty"`
	Metadata  map[string]any `json:"metadata,omitempty"`
	CreatedAt string         `json:"created_at"`
}

type apiFinding struct {
	ID           string   `json:"id"`
	TaskID       string   `json:"task_id"`
	Title        string   `json:"title"`
	Severity     string   `json:"severity"`
	Status       string   `json:"status,omitempty"`
	Fingerprint  string   `json:"fingerprint,omitempty"`
	EntryPoint   string   `json:"entry_point"`
	AuthMethod   string   `json:"auth_method"`
	TemplateID   string   `json:"template_id,omitempty"`
	Summary      string   `json:"summary"`
	Remediation  string   `json:"remediation"`
	EvidenceIDs  []string `json:"evidence_ids"`
	RetestStatus string   `json:"retest_status,omitempty"`
	RetestNote   string   `json:"retest_note,omitempty"`
	RetestedAt   string   `json:"retested_at,omitempty"`
	CreatedAt    string   `json:"created_at"`
}

type apiTaskDetail struct {
	Task       apiTask                `json:"task"`
	Todos      []apiTodoItem          `json:"todos"`
	Intents    []apiIntent            `json:"intents"`
	Activities []apiActivityEvent     `json:"activities"`
	Broadcasts []engine.BroadcastItem `json:"broadcasts"`
	Findings   []apiFinding           `json:"findings"`
}

type apiExplorationNode struct {
	ID        string         `json:"id"`
	Kind      string         `json:"kind"`
	Label     string         `json:"label"`
	Summary   string         `json:"summary,omitempty"`
	Status    string         `json:"status,omitempty"`
	Severity  string         `json:"severity,omitempty"`
	AssetID   string         `json:"asset_id,omitempty"`
	TrafficID string         `json:"traffic_id,omitempty"`
	Metadata  map[string]any `json:"metadata,omitempty"`
}

type apiExplorationEdge struct {
	ID       string `json:"id"`
	Source   string `json:"source"`
	Target   string `json:"target"`
	Relation string `json:"relation,omitempty"`
	Label    string `json:"label,omitempty"`
	Animated bool   `json:"animated,omitempty"`
}

type apiGraphAnchor struct {
	NodeID  string `json:"node_id"`
	AssetID string `json:"asset_id"`
	Label   string `json:"label,omitempty"`
}

type apiTaskGraphResponse struct {
	Nodes   []apiExplorationNode `json:"nodes"`
	Edges   []apiExplorationEdge `json:"edges"`
	Anchors []apiGraphAnchor     `json:"anchors"`
}

type createTaskPayload struct {
	Name              string   `json:"name"`
	Company           string   `json:"company"`
	TargetURL         string   `json:"target_url"`
	PrimaryObjective  string   `json:"primary_objective,omitempty"`
	InterceptMode     string   `json:"intercept_mode,omitempty"`
	TemplateIDs       []string `json:"template_ids"`
	PresetID          string   `json:"preset_id"`
	Note              string   `json:"note"`
	HAROrCURL         string   `json:"har_or_curl"`
	Authorized        *bool    `json:"authorized"`
	AllowedHosts      []string `json:"allowed_hosts"`
	AllowedPaths      []string `json:"allowed_paths"`
	MaxQPS            float64  `json:"max_qps"`
	MaxRequests       int      `json:"max_requests"`
	WorkerCount          int      `json:"worker_count"`
	WorkerConcurrency    int      `json:"worker_concurrency"`
	TimeoutMinutes       int      `json:"timeout_minutes"`
	WorkerTimeoutSeconds   int      `json:"worker_timeout_seconds"`
	WrapupGraceSeconds     int      `json:"wrapup_grace_seconds"`
	PlannerIntervalSeconds int      `json:"planner_interval_seconds"`
	LLMChain           []string `json:"llm_chain"`
	PlannerProfileID   string   `json:"planner_profile_id"`
	WorkerProfileID    string   `json:"worker_profile_id"`
	RetesterProfileID  string   `json:"retester_profile_id"`
	DyeHeader         string   `json:"dye_header"`
	DyeValue          string   `json:"dye_value"`
	AutoStart         bool     `json:"auto_start"`
}

// --- Handlers ---

func (s *Server) handleGetTemplates(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"templates": agent.ListTemplates(),
		"presets":   agent.ListPresets(),
	})
}

func (s *Server) handleListTasks(w http.ResponseWriter, _ *http.Request) {
	tasks := s.engine.ListTasks()
	out := make([]apiTask, 0, len(tasks))
	for _, t := range tasks {
		out = append(out, s.toAPITask(t))
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": out})
}

func (s *Server) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	var in createTaskPayload
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体 JSON 格式无效"})
		return
	}

	targetURL := strings.TrimSpace(in.TargetURL)
	parsed, err := url.Parse(targetURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请填写合法的 http/https 目标地址（target_url）"})
		return
	}

	note := strings.TrimSpace(in.Note)
	if rawSeed := strings.TrimSpace(in.HAROrCURL); rawSeed != "" {
		importedEps, parseErr := parseHAROrCURL("auto", rawSeed)
		if parseErr == nil && len(importedEps) > 0 {
			built := importer.BuildAssetGraphWithCompany("global", in.Company, importedEps)
			for _, node := range built.Nodes {
				_ = s.graphStore.UpsertAssetNode(r.Context(), node)
			}
			for _, edge := range built.Edges {
				_ = s.graphStore.UpsertAssetEdge(r.Context(), edge)
			}
			var clues []string
			for _, ep := range importedEps {
				clues = append(clues, fmt.Sprintf("%s %s", ep.Method, ep.URL))
			}
			seedNote := fmt.Sprintf("用户导入的初始接口线索（%d 条）：%s", len(importedEps), strings.Join(clues, "; "))
			if note != "" {
				note += "\n" + seedNote
			} else {
				note = seedNote
			}
		} else {
			if note != "" {
				note += "\n" + rawSeed
			} else {
				note = rawSeed
			}
		}
	}

	authorized := true
	if in.Authorized != nil {
		authorized = *in.Authorized
	}

	dye := guardrails.DyeConfig{
		Enabled:     true,
		HeaderName:  strings.TrimSpace(in.DyeHeader),
		HeaderValue: strings.TrimSpace(in.DyeValue),
		HMACSecret:  s.cfg.DyeHMACSecret,
	}

	created, err := s.engine.CreateTask(r.Context(), engine.CreateTaskRequest{
		Company:           in.Company,
		TargetURL:         targetURL,
		PrimaryObjective:  in.PrimaryObjective,
		InterceptMode:     engine.InterceptMode(in.InterceptMode),
		TemplateIDs:       in.TemplateIDs,
		PresetID:          in.PresetID,
		Note:              note,
		Authorized:        authorized,
		AllowedHosts:      in.AllowedHosts,
		AllowedPaths:      in.AllowedPaths,
		MaxRequests:       in.MaxRequests,
		MaxQPS:            in.MaxQPS,
		WorkerCount:          in.WorkerCount,
		WorkerConcurrency:    in.WorkerConcurrency,
		TimeoutMinutes:       in.TimeoutMinutes,
		WorkerTimeoutSeconds:   in.WorkerTimeoutSeconds,
		WrapupGraceSeconds:     in.WrapupGraceSeconds,
		PlannerIntervalSeconds: in.PlannerIntervalSeconds,
		LLMChain:           in.LLMChain,
		PlannerProfileID:   in.PlannerProfileID,
		WorkerProfileID:    in.WorkerProfileID,
		RetesterProfileID:  in.RetesterProfileID,
		Dye:               dye,
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = "自主探索 · " + parsed.Host
	}
	s.setTaskName(created.ID, name)

	if in.AutoStart {
		if err := s.engine.StartTask(r.Context(), created.ID); err != nil {
			updated, _ := s.engine.GetTask(created.ID)
			status := http.StatusBadRequest
			if !errors.Is(err, agent.ErrLLMNotConfigured) {
				status = http.StatusInternalServerError
			}
			writeJSON(w, status, map[string]any{
				"error": err.Error(),
				"task":  s.toAPITask(updated),
			})
			return
		}
		if updated, getErr := s.engine.GetTask(created.ID); getErr == nil {
			created = updated
		}
	}

	writeJSON(w, http.StatusCreated, s.toAPITask(created))
}

func (s *Server) handleGetTask(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	task, err := s.engine.GetTask(taskID)
	if errors.Is(err, engine.ErrTaskNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	intents, _ := s.engine.GetTaskIntents(taskID)
	activities, _ := s.engine.GetTaskActivities(taskID)
	broadcasts, _ := s.engine.GetTaskBroadcasts(taskID)
	findings, _ := s.engine.GetTaskFindings(taskID)

	apiTodos := make([]apiTodoItem, 0, len(task.TodoList))
	for _, td := range task.TodoList {
		apiTodos = append(apiTodos, toAPITodoItem(td))
	}
	apiIntents := make([]apiIntent, 0, len(intents))
	for _, it := range intents {
		apiIntents = append(apiIntents, toAPIIntent(it))
	}
	apiActs := make([]apiActivityEvent, 0, len(activities))
	for _, evt := range activities {
		apiActs = append(apiActs, toAPIActivityEvent(evt))
	}
	apiFindings := s.buildAPITaskFindings(r.Context(), task.ID, task.TargetURL, findings)
	if broadcasts == nil {
		broadcasts = make([]engine.BroadcastItem, 0)
	}

	writeJSON(w, http.StatusOK, apiTaskDetail{
		Task:       s.toAPITask(task),
		Todos:      apiTodos,
		Intents:    apiIntents,
		Activities: apiActs,
		Broadcasts: broadcasts,
		Findings:   apiFindings,
	})
}

func (s *Server) handleStartTask(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	err := s.engine.StartTask(r.Context(), taskID)
	if err != nil {
		s.writeTaskControlError(w, err)
		return
	}
	task, _ := s.engine.GetTask(taskID)
	writeJSON(w, http.StatusOK, s.toAPITask(task))
}

func (s *Server) handlePauseTask(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	if err := s.engine.PauseTask(taskID); err != nil {
		s.writeTaskControlError(w, err)
		return
	}
	task, _ := s.engine.GetTask(taskID)
	writeJSON(w, http.StatusOK, s.toAPITask(task))
}

func (s *Server) handleResumeTask(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	if err := s.engine.ResumeTask(taskID); err != nil {
		s.writeTaskControlError(w, err)
		return
	}
	task, _ := s.engine.GetTask(taskID)
	writeJSON(w, http.StatusOK, s.toAPITask(task))
}

func (s *Server) handleStopTask(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	if err := s.engine.StopTask(taskID); err != nil {
		s.writeTaskControlError(w, err)
		return
	}
	task, _ := s.engine.GetTask(taskID)
	writeJSON(w, http.StatusOK, s.toAPITask(task))
}

func (s *Server) handleTaskHint(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	var payload struct {
		Content string `json:"content"`
		Hint    string `json:"hint"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体 JSON 格式无效"})
		return
	}
	content := strings.TrimSpace(payload.Content)
	if content == "" {
		content = strings.TrimSpace(payload.Hint)
	}
	if content == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "提示内容不能为空"})
		return
	}

	node, err := s.engine.AddHumanHint(taskID, content)
	if errors.Is(err, engine.ErrTaskNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"hint_id": node.ID,
		"node":    toAPIExplorationNode(node),
	})
}

func (s *Server) handleAskSideQuestion(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	var payload struct {
		Question string `json:"question"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体 JSON 格式无效"})
		return
	}
	question := strings.TrimSpace(payload.Question)
	if question == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "提问内容不能为空"})
		return
	}

	item, err := s.engine.AskSideQuestion(r.Context(), taskID, question)
	if errors.Is(err, engine.ErrTaskNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleListSideQA(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	if _, err := s.engine.GetTask(taskID); errors.Is(err, engine.ErrTaskNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return
	}
	items := s.engine.ListSideQA(taskID)
	if items == nil {
		items = make([]engine.SideQAItem, 0)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
	})
}

func (s *Server) handleTaskChat(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	var payload struct {
		Message string `json:"message"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体 JSON 格式无效"})
		return
	}
	msg := strings.TrimSpace(payload.Message)
	if msg == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "消息内容不能为空"})
		return
	}

	reply, err := s.engine.ChatWithMainAgent(r.Context(), taskID, msg)
	if errors.Is(err, engine.ErrTaskNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, reply)
}

func (s *Server) handleListTaskChat(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	if _, err := s.engine.GetTask(taskID); errors.Is(err, engine.ErrTaskNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return
	}
	msgs := s.engine.ListTaskChat(taskID)
	if msgs == nil {
		msgs = make([]engine.ChatMessage, 0)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"messages": msgs,
	})
}

func (s *Server) handleGetTaskGoals(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	goals, constraints, err := s.engine.GetTaskGoalsAndConstraints(taskID)
	if errors.Is(err, engine.ErrTaskNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"goals":       goals,
		"constraints": constraints,
	})
}

func (s *Server) handleAddTaskGoal(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	var payload struct {
		Text      string `json:"text"`
		IsPrimary bool   `json:"is_primary"`
		Category  string `json:"category"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体 JSON 格式无效"})
		return
	}
	goal, err := s.engine.AddTaskGoal(taskID, payload.Text, payload.IsPrimary, payload.Category)
	if errors.Is(err, engine.ErrTaskNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"ok":   true,
		"goal": goal,
	})
}

func (s *Server) handleEditTaskGoal(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	goalID := strings.TrimSpace(r.PathValue("goalId"))
	var payload struct {
		Text   string `json:"text"`
		Status string `json:"status"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体 JSON 格式无效"})
		return
	}
	goal, err := s.engine.EditTaskGoal(taskID, goalID, payload.Text, payload.Status)
	if errors.Is(err, engine.ErrTaskNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return
	}
	if errors.Is(err, engine.ErrGoalNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "测试目标不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"goal": goal,
	})
}

func (s *Server) handleDeleteTaskGoal(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	goalID := strings.TrimSpace(r.PathValue("goalId"))
	err := s.engine.DeleteTaskGoal(taskID, goalID)
	if errors.Is(err, engine.ErrTaskNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return
	}
	if errors.Is(err, engine.ErrGoalNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "测试目标不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"goal_id": goalID,
	})
}

func (s *Server) handleAddTaskConstraint(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	var payload struct {
		Type        string `json:"type"`
		Description string `json:"description"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体 JSON 格式无效"})
		return
	}
	c, err := s.engine.AddTaskConstraint(taskID, payload.Type, payload.Description)
	if errors.Is(err, engine.ErrTaskNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"ok":         true,
		"constraint": c,
	})
}

func (s *Server) handleDeleteTaskConstraint(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	constraintID := strings.TrimSpace(r.PathValue("constraintId"))
	err := s.engine.DeleteTaskConstraint(taskID, constraintID)
	if errors.Is(err, engine.ErrTaskNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return
	}
	if errors.Is(err, engine.ErrConstraintNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "运行约束不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"constraint_id": constraintID,
	})
}

func (s *Server) handleTaskEventsSSE(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	if _, err := s.engine.GetTask(taskID); errors.Is(err, engine.ErrTaskNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "streaming unsupported"})
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	ch, unsub := s.engine.SubscribeEvents(taskID)
	defer unsub()

	// Emit an initial comment frame so clients/proxies immediately establish the stream.
	_, _ = fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	keepAlive := time.NewTicker(15 * time.Second)
	defer keepAlive.Stop()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case evt, open := <-ch:
			if !open {
				return
			}
			raw, err := json.Marshal(toAPIActivityEvent(evt))
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(w, "data: %s\n\n", raw)
			flusher.Flush()
		case <-keepAlive.C:
			_, _ = fmt.Fprint(w, ": keep-alive\n\n")
			flusher.Flush()
		}
	}
}

func (s *Server) handleGetTaskGraph(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	tg, err := s.engine.GetTaskGraph(taskID)
	if errors.Is(err, engine.ErrTaskNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	nodes := make([]apiExplorationNode, 0, len(tg.Nodes))
	for _, n := range tg.Nodes {
		nodes = append(nodes, toAPIExplorationNode(n))
	}
	edges := make([]apiExplorationEdge, 0, len(tg.Edges))
	for _, e := range tg.Edges {
		edges = append(edges, apiExplorationEdge{
			ID:       e.ID,
			Source:   e.Source,
			Target:   e.Target,
			Relation: e.Relation,
			Label:    e.Relation,
			Animated: e.Relation == engine.EdgeSpawns || e.Relation == engine.EdgeProves,
		})
	}
	anchors := make([]apiGraphAnchor, 0, len(tg.Anchors))
	for _, a := range tg.Anchors {
		anchors = append(anchors, apiGraphAnchor{
			NodeID:  a.NodeID,
			AssetID: a.AssetID,
			Label:   a.Relation,
		})
	}

	writeJSON(w, http.StatusOK, apiTaskGraphResponse{
		Nodes:   nodes,
		Edges:   edges,
		Anchors: anchors,
	})
}

func (s *Server) handleGetTaskFindings(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	findings, err := s.engine.GetTaskFindings(taskID)
	if errors.Is(err, engine.ErrTaskNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	targetURL := ""
	if t, tErr := s.engine.GetTask(taskID); tErr == nil {
		targetURL = t.TargetURL
	}
	out := s.buildAPITaskFindings(r.Context(), taskID, targetURL, findings)
	writeJSON(w, http.StatusOK, map[string]any{"findings": out})
}

func (s *Server) handleRetestFinding(w http.ResponseWriter, r *http.Request) {
	findingID := strings.TrimSpace(r.PathValue("id"))
	if findingID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "finding id is required"})
		return
	}

	taskID, ok := s.engine.FindFindingTaskID(findingID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到对应的缺陷记录"})
		return
	}

	res, err := s.engine.RetestFinding(r.Context(), taskID, findingID)
	if errors.Is(err, engine.ErrFindingNotFound) || errors.Is(err, engine.ErrTaskNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到对应的缺陷记录"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	var updatedFinding *apiFinding
	if findings, err := s.engine.GetTaskFindings(taskID); err == nil {
		for _, f := range findings {
			if f.ID == findingID {
				af := toAPIFinding(f)
				updatedFinding = &af
				break
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"finding": updatedFinding,
		"result":  res,
		"message": res.Summary,
	})
}

func (s *Server) handleGetTaskReport(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "md"
	}

	switch format {
	case "md", "markdown", "json":
		// supported
	case "html", "pdf":
		writeJSON(w, http.StatusNotImplemented, map[string]any{
			"error": fmt.Sprintf("报告格式 %s 暂未实现，当前支持 md", format),
		})
		return
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": fmt.Sprintf("不支持的报告格式 %q，当前支持 md", format),
		})
		return
	}

	task, err := s.engine.GetTask(taskID)
	if errors.Is(err, engine.ErrTaskNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	findings, _ := s.engine.GetTaskFindings(taskID)
	tg, _ := s.engine.GetTaskGraph(taskID)

	inputs := make([]report.FindingInput, 0, len(findings))
	actions := make([]string, 0)
	for _, f := range findings {
		status := "bypassed"
		if strings.EqualFold(f.Severity, "info") {
			status = "blocked"
		} else if strings.EqualFold(f.Severity, "low") || strings.EqualFold(f.Severity, "medium") {
			status = "weak"
		}
		inputs = append(inputs, report.FindingInput{
			ID:           f.ID,
			PlaybookID:   nonEmptyStr(f.IntentID, "autonomous"),
			EntryPoint:   nonEmptyStr(f.EntryPoint, task.TargetURL),
			AuthMethod:   nonEmptyStr(f.AuthMethod, "unknown"),
			Status:       status,
			Severity:     f.Severity,
			Title:        f.Title,
			Summary:      f.Summary,
			Remediation:  f.Remediation,
			EvidenceIDs:  f.EvidenceIDs,
			RetestStatus: f.RetestStatus,
		})
		if strings.TrimSpace(f.Remediation) != "" && len(actions) < 5 {
			actions = append(actions, fmt.Sprintf("[%s] %s：%s", strings.ToUpper(f.Severity), f.Title, f.Remediation))
		}
	}

	taskName := s.getTaskName(task.ID, task.TargetURL)
	execSummary := fmt.Sprintf(
		"目标 %s（%s）自主探索任务状态为 %s，共消耗 %d 次染色请求，发现 %d 项安全短板，当前防御评分 %d/100（%s 级）。",
		taskName, task.TargetURL, task.Status, task.RequestsUsed, len(findings), task.Score, report.ScoreGrade(task.Score),
	)
	summary := report.BuildSummary(task.ProjectID, taskName, task.ID, inputs, execSummary, actions)
	summary.Score = task.Score
	summary.Grade = report.ScoreGrade(task.Score)
	summary.PrimaryObjective = task.PrimaryObjective
	summary.WrapupSummary = task.WrapupSummary
	summary.TaskMeta = &report.TaskMetadata{
		TaskID:         task.ID,
		TaskName:       taskName,
		TargetURL:      task.TargetURL,
		Status:         string(task.Status),
		TerminalReason: task.TerminalReason,
		CreatedAt:      task.CreatedAt,
		StartedAt:      task.StartedAt,
		FinishedAt:     task.FinishedAt,
		Duration:       formatTaskDuration(task),
		RequestsUsed:   task.RequestsUsed,
		MaxRequests:    task.MaxRequests,
		LLMRequests:    task.LLMRequests,
		LLMTotalTokens: task.LLMTotalTokens,
	}

	// 从探索图中索引目标节点的进展摘要（如有）
	goalNodeSummaries := make(map[string]string)
	for _, n := range tg.Nodes {
		if !strings.EqualFold(n.NodeType, engine.NodeTypeGoal) {
			continue
		}
		note := strings.TrimSpace(n.Summary)
		if note == "" {
			continue
		}
		if gid, ok := n.Metadata["goal_id"].(string); ok && strings.TrimSpace(gid) != "" {
			goalNodeSummaries[strings.TrimSpace(gid)] = note
		}
		if strings.TrimSpace(n.ID) != "" {
			goalNodeSummaries[strings.TrimSpace(n.ID)] = note
		}
	}

	// 组装目标与子目标
	goalItems := make([]report.GoalReportItem, 0, len(task.Goals))
	for _, g := range task.Goals {
		desc := strings.TrimSpace(g.Description)
		title := strings.TrimSpace(g.Title)
		if desc == "" {
			desc = title
		} else if title != "" && title != desc && !strings.HasSuffix(title, "...") && !strings.HasPrefix(desc, title) {
			desc = title + "：" + desc
		}
		progressNote := goalNodeSummaries[g.ID]
		if progressNote == "" && strings.TrimSpace(g.Category) != "" {
			progressNote = strings.TrimSpace(g.Category)
		}
		goalItems = append(goalItems, report.GoalReportItem{
			ID:           g.ID,
			Description:  desc,
			Priority:     g.Priority,
			Status:       g.Status,
			IsPrimary:    g.IsPrimary,
			ProgressNote: progressNote,
		})
	}
	summary.Goals = goalItems

	// 从探索图组装关键结论与事实（facts）
	factItems := make([]report.FactReportItem, 0)
	for _, n := range tg.Nodes {
		if !strings.EqualFold(n.NodeType, engine.NodeTypeFact) {
			continue
		}
		topic, _ := n.Metadata["topic"].(string)
		confidence, _ := n.Metadata["confidence"].(string)
		trafficIDs := extractStringSliceMeta(n.Metadata, "traffic_ids")
		if len(trafficIDs) == 0 {
			if tid, ok := n.Metadata["traffic_id"].(string); ok && strings.TrimSpace(tid) != "" {
				trafficIDs = []string{strings.TrimSpace(tid)}
			}
		}
		factItems = append(factItems, report.FactReportItem{
			ID:         n.ID,
			Title:      n.Label,
			Topic:      topic,
			Summary:    n.Summary,
			Confidence: confidence,
			TrafficIDs: trafficIDs,
		})
	}
	summary.Facts = factItems

	// 从任务关联资产图组装资产表格
	assetItems := make([]report.AssetReportItem, 0, len(tg.Assets.Nodes))
	for _, an := range tg.Assets.Nodes {
		urlVal, _ := an.Metadata["url"].(string)
		domainVal, _ := an.Metadata["domain"].(string)
		if domainVal == "" && strings.EqualFold(an.NodeType, "domain") {
			domainVal = an.Name
		}
		if domainVal == "" && urlVal != "" {
			if parsed, pErr := url.Parse(urlVal); pErr == nil && parsed.Host != "" {
				domainVal = parsed.Host
			}
		}
		methodVal, _ := an.Metadata["method"].(string)
		tested, _ := an.Metadata["tested"].(bool)
		defenses := extractStringSliceMeta(an.Metadata, "defenses")
		assetItems = append(assetItems, report.AssetReportItem{
			ID:       an.ID,
			Kind:     an.NodeType,
			Name:     an.Name,
			Domain:   domainVal,
			URL:      urlVal,
			Method:   methodVal,
			Tested:   tested,
			Defenses: defenses,
		})
	}
	summary.Assets = assetItems

	dateTag := summary.GeneratedAt.UTC().Format("20060102")
	safeTaskID := sanitizeReportFilenamePart(task.ID)

	if format == "markdown" || format == "md" {
		md := report.RenderMarkdown(summary)
		filename := fmt.Sprintf("gatepilot-report-%s-%s.md", safeTaskID, dateTag)
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(md))
		return
	}

	raw, err := report.RenderJSON(summary)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	filename := fmt.Sprintf("gatepilot-report-%s-%s.json", safeTaskID, dateTag)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func formatTaskDuration(t engine.Task) string {
	var start time.Time
	if t.StartedAt != nil && !t.StartedAt.IsZero() {
		start = *t.StartedAt
	} else if t.Status != engine.TaskStatusPending && !t.CreatedAt.IsZero() {
		start = t.CreatedAt
	} else {
		return "—"
	}
	end := time.Now().UTC()
	if t.FinishedAt != nil && !t.FinishedAt.IsZero() {
		end = *t.FinishedAt
	}
	d := end.Sub(start)
	if d < 0 {
		d = 0
	}
	sec := int(d.Seconds())
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	mins := sec / 60
	remSec := sec % 60
	if mins < 60 {
		return fmt.Sprintf("%dm %02ds", mins, remSec)
	}
	hrs := mins / 60
	remMin := mins % 60
	return fmt.Sprintf("%dh %02dm %02ds", hrs, remMin, remSec)
}

func sanitizeReportFilenamePart(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "task"
	}
	return b.String()
}

func extractStringSliceMeta(meta map[string]any, key string) []string {
	if len(meta) == 0 {
		return nil
	}
	val, ok := meta[key]
	if !ok || val == nil {
		return nil
	}
	switch typed := val.(type) {
	case []string:
		out := make([]string, 0, len(typed))
		for _, s := range typed {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if s, ok := item.(string); ok {
				if s = strings.TrimSpace(s); s != "" {
					out = append(out, s)
				}
			}
		}
		return out
	default:
		return nil
	}
}

// --- Mapping Helpers ---

func (s *Server) writeTaskControlError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, engine.ErrTaskNotFound):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
	case errors.Is(err, agent.ErrLLMNotConfigured):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
	case errors.Is(err, engine.ErrTaskDeleting):
		writeJSON(w, http.StatusConflict, map[string]any{"code": "TASK_DELETING", "error": "任务正在删除中，无法执行此操作"})
	case errors.Is(err, engine.ErrTaskRunning), errors.Is(err, engine.ErrTaskNotRunning), errors.Is(err, engine.ErrTaskNotPaused):
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error()})
	default:
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
	}
}

func (s *Server) setTaskName(taskID, name string) {
	s.metaMu.Lock()
	s.taskNames[taskID] = name
	s.metaMu.Unlock()
}

func (s *Server) getTaskName(taskID, fallback string) string {
	s.metaMu.RLock()
	name := s.taskNames[taskID]
	s.metaMu.RUnlock()
	if strings.TrimSpace(name) != "" {
		return name
	}
	return fallback
}

func (s *Server) toAPITask(t engine.Task) apiTask {
	findings, _ := s.engine.GetTaskFindings(t.ID)
	tg, _ := s.engine.GetTaskGraph(t.ID)

	crit, high, med, low := 0, 0, 0, 0
	for _, f := range findings {
		switch strings.ToLower(f.Severity) {
		case "critical":
			crit++
		case "high":
			high++
		case "medium":
			med++
		case "low":
			low++
		}
	}

	tpls := t.TemplateIDs
	if tpls == nil {
		tpls = []string{}
	}
	hosts := t.AllowedHosts
	if hosts == nil {
		hosts = []string{}
	}

	out := apiTask{
		ID:                t.ID,
		Name:              s.getTaskName(t.ID, t.TargetURL),
		TargetID:          t.TargetID,
		MainDomain:        t.MainDomain,
		Company:           t.Company,
		TargetURL:         t.TargetURL,
		PrimaryObjective:  t.PrimaryObjective,
		InterceptMode:     string(t.InterceptMode),
		TemplateIDs:       tpls,
		Note:              t.Note,
		AllowedHosts:      hosts,
		MaxQPS:            t.MaxQPS,
		MaxRequests:         t.MaxRequests,
		RequestsUsed:        t.RequestsUsed,
		LLMTotalTokens:      t.LLMTotalTokens,
		LLMPromptTokens:     t.LLMPromptTokens,
		LLMCompletionTokens: t.LLMCompletionTokens,
		LLMRequests:         t.LLMRequests,
		LLMFailedRequests:   t.LLMFailedRequests,
		WorkerConcurrency:    t.WorkerConcurrency,
		TimeoutMinutes:       t.TimeoutMinutes,
		WorkerTimeoutSeconds:   t.WorkerTimeoutSeconds,
		WrapupGraceSeconds:     t.WrapupGraceSeconds,
		PlannerIntervalSeconds: t.PlannerIntervalSeconds,
		LLMChain:           t.LLMChain,
		PlannerProfileID:   t.PlannerProfileID,
		WorkerProfileID:    t.WorkerProfileID,
		RetesterProfileID:  t.RetesterProfileID,
		DyeHeader:         t.Dye.HeaderName,
		DyeValue:          t.Dye.HeaderValue,
		Status:            string(t.Status),
		ErrorMessage:      t.Error,
		TerminalReason:    t.TerminalReason,
		WrapupSummary:     t.WrapupSummary,
		FindingsCount:     len(findings),
		CriticalCount:     crit,
		HighCount:         high,
		MediumCount:       med,
		LowCount:          low,
		AssetsCount:       len(tg.Assets.Nodes),
		CreatedAt:         t.CreatedAt.UTC().Format(time.RFC3339),
	}
	if t.StartedAt != nil {
		out.StartedAt = t.StartedAt.UTC().Format(time.RFC3339)
	}
	if t.DeadlineAt != nil {
		out.DeadlineAt = t.DeadlineAt.UTC().Format(time.RFC3339)
	}
	if t.FinishedAt != nil {
		out.FinishedAt = t.FinishedAt.UTC().Format(time.RFC3339)
		out.UpdatedAt = out.FinishedAt
	} else if out.StartedAt != "" {
		out.UpdatedAt = out.StartedAt
	} else {
		out.UpdatedAt = out.CreatedAt
	}
	return out
}

func toAPITodoItem(td engine.TodoItem) apiTodoItem {
	return apiTodoItem{
		ID:        td.ID,
		Title:     td.Title,
		Status:    td.Status,
		Priority:  priorityToInt(td.Priority),
		Note:      td.Notes,
		UpdatedAt: td.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

func toAPIIntent(it engine.Intent) apiIntent {
	status := it.Status
	if status == "done" {
		status = "completed"
	}
	out := apiIntent{
		ID:        it.ID,
		Title:     it.Title,
		GoalID:    it.GoalID,
		Worker:    it.WorkerID,
		Status:    status,
		Priority:  priorityToInt(it.Priority),
		Summary:   it.Summary,
		CreatedAt: it.CreatedAt.UTC().Format(time.RFC3339),
	}
	if it.FinishedAt != nil {
		out.UpdatedAt = it.FinishedAt.UTC().Format(time.RFC3339)
	} else if it.StartedAt != nil {
		out.UpdatedAt = it.StartedAt.UTC().Format(time.RFC3339)
	}
	return out
}

func toAPIActivityEvent(evt engine.ActivityEvent) apiActivityEvent {
	var worker, toolName, detail string
	if strings.HasPrefix(strings.ToLower(evt.Actor), "worker") {
		worker = evt.Actor
	}
	if evt.Data != nil {
		if v, ok := evt.Data["tool"].(string); ok {
			toolName = v
		}
		if v, ok := evt.Data["result_preview"].(string); ok && v != "" {
			detail = v
		} else if v, ok := evt.Data["arguments"].(string); ok && v != "" {
			detail = v
		} else if v, ok := evt.Data["error"].(string); ok && v != "" {
			detail = v
		}
	}
	meta := evt.Data
	if evt.IntentID != "" {
		if meta == nil {
			meta = map[string]any{"intent_id": evt.IntentID}
		} else {
			cp := make(map[string]any, len(meta)+1)
			for k, v := range meta {
				cp[k] = v
			}
			cp["intent_id"] = evt.IntentID
			meta = cp
		}
	}
	return apiActivityEvent{
		ID:        evt.ID,
		TaskID:    evt.TaskID,
		Type:      evt.Type,
		Actor:     evt.Actor,
		Worker:    worker,
		ToolName:  toolName,
		Title:     evt.Message,
		Detail:    detail,
		Summary:   evt.Message,
		Metadata:  meta,
		CreatedAt: evt.Timestamp.UTC().Format(time.RFC3339),
	}
}

func toAPIFinding(f engine.Finding) apiFinding {
	evIDs := f.EvidenceIDs
	if evIDs == nil {
		evIDs = []string{}
	}
	normStatus := db.NormalizeFindingStatus(f.RetestStatus)
	out := apiFinding{
		ID:           f.ID,
		TaskID:       f.TaskID,
		Title:        f.Title,
		Severity:     f.Severity,
		Status:       normStatus,
		Fingerprint:  f.Fingerprint,
		EntryPoint:   f.EntryPoint,
		AuthMethod:   f.AuthMethod,
		Summary:      f.Summary,
		Remediation:  f.Remediation,
		EvidenceIDs:  evIDs,
		RetestStatus: normStatus,
		RetestNote:   f.RetestNote,
		CreatedAt:    f.CreatedAt.UTC().Format(time.RFC3339),
	}
	if f.RetestedAt != nil {
		out.RetestedAt = f.RetestedAt.UTC().Format(time.RFC3339)
	}
	return out
}

func (s *Server) buildAPITaskFindings(ctx context.Context, taskID, targetURL string, findings []engine.Finding) []apiFinding {
	centralByID := make(map[string]db.CentralFinding)
	if s.store != nil && taskID != "" {
		if list, err := s.store.ListCentralFindings(ctx, db.FindingQuery{TaskID: taskID}); err == nil {
			for _, cf := range list {
				centralByID[cf.ID] = cf
			}
		}
	}
	out := make([]apiFinding, 0, len(findings))
	for _, f := range findings {
		af := toAPIFinding(f)
		if cf, ok := centralByID[f.ID]; ok {
			af.Status = db.NormalizeFindingStatus(cf.Status)
			af.RetestStatus = af.Status
			if cf.Severity != "" {
				af.Severity = cf.Severity
			}
			if cf.Fingerprint != "" {
				af.Fingerprint = cf.Fingerprint
			}
			if cf.RetestNote != "" {
				af.RetestNote = cf.RetestNote
			}
			if cf.RetestedAt != nil {
				af.RetestedAt = cf.RetestedAt.UTC().Format(time.RFC3339)
			}
		}
		if af.Fingerprint == "" {
			host, path, param := db.ExtractFindingLocation(targetURL, f.EntryPoint, f.Summary)
			vt := db.InferVulnType(f.Title, f.Summary, f.EntryPoint, f.AuthMethod)
			af.Fingerprint = db.ComputeFindingFingerprint(host, path, param, vt)
		}
		out = append(out, af)
	}
	return out
}

func toAPIExplorationNode(n engine.ExplorationNode) apiExplorationNode {
	out := apiExplorationNode{
		ID:       n.ID,
		Kind:     n.NodeType,
		Label:    n.Label,
		Summary:  n.Summary,
		Status:   n.Status,
		Metadata: n.Metadata,
	}
	if n.Metadata != nil {
		if v, ok := n.Metadata["severity"].(string); ok {
			out.Severity = v
		}
		if v, ok := n.Metadata["asset_id"].(string); ok {
			out.AssetID = v
		}
		if v, ok := n.Metadata["traffic_id"].(string); ok {
			out.TrafficID = v
		}
	}
	return out
}

func priorityToInt(p string) int {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "high":
		return 1
	case "medium":
		return 2
	case "low":
		return 3
	default:
		return 2
	}
}

func nonEmptyStr(v, fallback string) string {
	if strings.TrimSpace(v) != "" {
		return v
	}
	return fallback
}
