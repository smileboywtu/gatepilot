package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/smileboywtu/gatepilot/internal/agent"
	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/graph"
	"github.com/smileboywtu/gatepilot/internal/guardrails"
	"github.com/smileboywtu/gatepilot/internal/mail"
	"github.com/smileboywtu/gatepilot/internal/recorder"
)

const (
	defaultWorkerCount      = 2
	defaultMaxRequests      = 80
	defaultMaxQPS           = 8.0
	defaultMaxWorkerTurns   = 8
	defaultMaxPlannerRounds = 24
	defaultGlobalProjectID  = "global"
)

var (
	ErrTaskNotFound    = errors.New("engine: task not found")
	ErrFindingNotFound = errors.New("engine: finding not found")
	ErrInvalidTarget   = errors.New("engine: valid http/https target_url is required")
	ErrTaskRunning     = errors.New("engine: task is already running")
	ErrTaskNotRunning  = errors.New("engine: task is not running")
	ErrTaskNotPaused   = errors.New("engine: task is not paused")
)

// ManagerConfig configures an exploration engine Manager.
type ManagerConfig struct {
	LLMConfig        agent.LLMConfig
	LLMClient        agent.LLMClient // Optional override (e.g. mock LLMClient in tests)
	Store            db.Store
	GraphStore       graph.GraphStore
	MailChannel      mail.VerificationChannel
	BaseTransport    http.RoundTripper
	MaxWorkerTurns   int
	MaxPlannerRounds int
}

// Manager coordinates autonomous exploration tasks, dual-graph persistence, LLM config, and SSE event streams.
type Manager struct {
	mu               sync.RWMutex
	llmConfig        agent.LLMConfig
	llmOverride      agent.LLMClient
	store            db.Store
	graphStore       graph.GraphStore
	mailChannel      mail.VerificationChannel
	baseTransport    http.RoundTripper
	maxWorkerTurns   int
	maxPlannerRounds int

	tasks     map[string]*TaskRunner
	taskOrder []string

	subMu       sync.RWMutex
	subscribers map[string]map[chan ActivityEvent]struct{}
}

// NewManager creates a new autonomous exploration engine Manager.
func NewManager(cfg ManagerConfig) *Manager {
	store := cfg.Store
	if store == nil {
		store = db.NewMemStore()
	}
	gStore := cfg.GraphStore
	if gStore == nil {
		gStore = graph.NewMemGraphStore()
	}
	maxTurns := cfg.MaxWorkerTurns
	if maxTurns <= 0 {
		maxTurns = defaultMaxWorkerTurns
	}
	maxRounds := cfg.MaxPlannerRounds
	if maxRounds <= 0 {
		maxRounds = defaultMaxPlannerRounds
	}
	return &Manager{
		llmConfig:        cfg.LLMConfig.Normalize(),
		llmOverride:      cfg.LLMClient,
		store:            store,
		graphStore:       gStore,
		mailChannel:      cfg.MailChannel,
		baseTransport:    cfg.BaseTransport,
		maxWorkerTurns:   maxTurns,
		maxPlannerRounds: maxRounds,
		tasks:            make(map[string]*TaskRunner),
		subscribers:      make(map[string]map[chan ActivityEvent]struct{}),
	}
}

// GetLLMConfig returns the normalized LLM configuration (APIKey is excluded from JSON).
func (m *Manager) GetLLMConfig() agent.LLMConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.llmConfig
}

// SetLLMConfig updates the active LLM configuration.
func (m *Manager) SetLLMConfig(cfg agent.LLMConfig) {
	m.mu.Lock()
	defer m.mu.Unlock()
	// Preserve existing APIKey if caller omits it while updating other fields.
	if strings.TrimSpace(cfg.APIKey) == "" && m.llmConfig.APIKey != "" && cfg.Configured {
		cfg.APIKey = m.llmConfig.APIKey
	}
	m.llmConfig = cfg.Normalize()
}

// SetMailChannel updates the optional email verification channel for future tasks.
func (m *Manager) SetMailChannel(ch mail.VerificationChannel) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mailChannel = ch
}

// TestLLMConnection validates the currently configured LLM endpoint and API key.
func (m *Manager) TestLLMConnection(ctx context.Context) error {
	client, err := m.resolveLLMClient()
	if err != nil {
		return err
	}
	return client.TestConnection(ctx)
}

func (m *Manager) resolveLLMClient() (agent.LLMClient, error) {
	m.mu.RLock()
	override := m.llmOverride
	cfg := m.llmConfig
	m.mu.RUnlock()

	if override != nil {
		return override, nil
	}
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, agent.ErrLLMNotConfigured
	}
	return agent.NewLLMClient(cfg, nil)
}

// CreateTask initializes a new autonomous exploration task from templates and a target URL.
func (m *Manager) CreateTask(_ context.Context, req CreateTaskRequest) (Task, error) {
	targetURL := strings.TrimSpace(req.TargetURL)
	parsed, err := url.Parse(targetURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return Task{}, ErrInvalidTarget
	}

	templateIDs := slices.Clone(req.TemplateIDs)
	if len(templateIDs) == 0 && strings.TrimSpace(req.PresetID) != "" {
		if preset, ok := agent.GetPreset(req.PresetID); ok {
			templateIDs = preset.TemplateIDs
		}
	}

	goals, constraints := agent.BuildInitialGoals(targetURL, templateIDs, req.Note)
	resolvedTemplateIDs := make([]string, 0, len(goals))
	for _, g := range goals {
		resolvedTemplateIDs = append(resolvedTemplateIDs, g.TemplateID)
	}

	taskID := newID("task")
	projectID := strings.TrimSpace(req.ProjectID)
	if projectID == "" {
		projectID = defaultGlobalProjectID
	}

	allowedHosts := slices.Clone(req.AllowedHosts)
	if len(allowedHosts) == 0 {
		allowedHosts = []string{parsed.Host}
	}
	maxReq := req.MaxRequests
	if maxReq <= 0 {
		maxReq = defaultMaxRequests
	}
	maxQPS := req.MaxQPS
	if maxQPS <= 0 {
		maxQPS = defaultMaxQPS
	}
	workers := req.WorkerCount
	if workers <= 0 {
		workers = defaultWorkerCount
	}
	if workers > 8 {
		workers = 8
	}

	dye := req.Dye
	if !dye.Enabled && strings.TrimSpace(dye.HeaderName) == "" {
		dye.Enabled = true
	}
	if dye.Enabled {
		if strings.TrimSpace(dye.HeaderName) == "" {
			dye.HeaderName = guardrails.DefaultDyeHeader
		}
		if strings.TrimSpace(dye.HeaderValue) == "" {
			dye.HeaderValue = "authorized-eval"
		}
		if strings.TrimSpace(dye.RunID) == "" {
			dye.RunID = taskID
		}
	}

	now := time.Now().UTC()
	todos := make([]TodoItem, 0, len(goals))
	nodes := make([]ExplorationNode, 0, len(goals))
	goalProven := make(map[string]bool, len(goals))

	for i, g := range goals {
		goalProven[g.ID] = false
		nodes = append(nodes, ExplorationNode{
			ID:        g.ID,
			TaskID:    taskID,
			NodeType:  NodeTypeGoal,
			Label:     g.Title,
			Summary:   g.Description,
			Status:    "pending",
			Metadata:  map[string]any{"template_id": g.TemplateID, "priority": g.Priority},
			CreatedAt: now,
		})
		todos = append(todos, TodoItem{
			ID:        fmt.Sprintf("todo_%d", i+1),
			GoalID:    g.ID,
			Title:     g.Title,
			Status:    "pending",
			Priority:  g.Priority,
			UpdatedAt: now,
		})
	}

	task := Task{
		ID:           taskID,
		ProjectID:    projectID,
		TargetURL:    targetURL,
		TemplateIDs:  resolvedTemplateIDs,
		Note:         strings.TrimSpace(req.Note),
		Status:       TaskStatusPending,
		Authorized:   req.Authorized,
		AllowedHosts: allowedHosts,
		AllowedPaths: slices.Clone(req.AllowedPaths),
		MaxRequests:  maxReq,
		MaxQPS:       maxQPS,
		WorkerCount:  workers,
		Score:        100,
		Goals:        goals,
		Constraints:  constraints,
		TodoList:     todos,
		HumanHints:   make([]string, 0),
		CreatedAt:    now,
		Dye:          dye,
	}

	runner := &TaskRunner{
		manager:      m,
		task:         task,
		nodes:        nodes,
		edges:        make([]ExplorationEdge, 0),
		anchors:      make([]Anchor, 0),
		assetNodes:   make(map[string]graph.AssetNode),
		assetOrder:   make([]string, 0),
		assetEdges:   make([]graph.AssetEdge, 0),
		findings:     make([]Finding, 0),
		frontier:     make([]*Intent, 0),
		intentsByID:  make(map[string]*Intent),
		goalProven:   goalProven,
		traces:       make([]agent.TraceEntry, 0),
		plannerWake:  make(chan struct{}, 1),
		frontierWake: make(chan struct{}, 1),
	}

	m.mu.Lock()
	m.tasks[taskID] = runner
	m.taskOrder = append(m.taskOrder, taskID)
	m.mu.Unlock()

	return runner.snapshotTask(), nil
}

// StartTask starts the autonomous Planner + Worker Pool loop for taskID.
// If LLM is not configured, it fails gracefully with a clear Chinese error rather than faking results.
func (m *Manager) StartTask(_ context.Context, taskID string) error {
	runner, err := m.getRunner(taskID)
	if err != nil {
		return err
	}

	llmClient, err := m.resolveLLMClient()
	if err != nil {
		runner.mu.Lock()
		runner.task.Status = TaskStatusFailed
		runner.task.Error = err.Error()
		now := time.Now().UTC()
		runner.task.FinishedAt = &now
		runner.mu.Unlock()
		m.publish(ActivityEvent{
			ID:        newID("evt"),
			TaskID:    taskID,
			Type:      EventTaskStatus,
			Actor:     "engine",
			Message:   err.Error(),
			Data:      map[string]any{"status": TaskStatusFailed, "error": err.Error()},
			Timestamp: now,
		})
		return err
	}

	return runner.start(llmClient)
}

// PauseTask pauses a running task without cancelling in-progress state.
func (m *Manager) PauseTask(taskID string) error {
	runner, err := m.getRunner(taskID)
	if err != nil {
		return err
	}
	return runner.pause()
}

// ResumeTask resumes a paused task.
func (m *Manager) ResumeTask(taskID string) error {
	runner, err := m.getRunner(taskID)
	if err != nil {
		return err
	}
	return runner.resume()
}

// StopTask cancels a running or paused task immediately.
func (m *Manager) StopTask(taskID string) error {
	runner, err := m.getRunner(taskID)
	if err != nil {
		return err
	}
	return runner.stop()
}

// AddHumanHint injects a human guidance hint into the exploration graph and wakes the Planner.
func (m *Manager) AddHumanHint(taskID, hint string) (ExplorationNode, error) {
	hint = strings.TrimSpace(hint)
	if hint == "" {
		return ExplorationNode{}, errors.New("hint cannot be empty")
	}
	runner, err := m.getRunner(taskID)
	if err != nil {
		return ExplorationNode{}, err
	}
	return runner.addHumanHint(hint), nil
}

// RetestFinding replays recorded evidence traffic for a finding through guardrails+recorder to verify if it is fixed.
func (m *Manager) RetestFinding(ctx context.Context, taskID, findingID string) (RetestResult, error) {
	runner, err := m.getRunner(taskID)
	if err != nil {
		return RetestResult{}, err
	}
	return runner.retestFinding(ctx, findingID)
}

// SubscribeEvents returns a buffered channel receiving real-time ActivityEvents for taskID and an unsubscribe func.
func (m *Manager) SubscribeEvents(taskID string) (<-chan ActivityEvent, func()) {
	ch := make(chan ActivityEvent, 128)
	m.subMu.Lock()
	if m.subscribers[taskID] == nil {
		m.subscribers[taskID] = make(map[chan ActivityEvent]struct{})
	}
	m.subscribers[taskID][ch] = struct{}{}
	m.subMu.Unlock()

	unsubscribe := func() {
		m.subMu.Lock()
		if subs, ok := m.subscribers[taskID]; ok {
			if _, exists := subs[ch]; exists {
				delete(subs, ch)
				close(ch)
			}
			if len(subs) == 0 {
				delete(m.subscribers, taskID)
			}
		}
		m.subMu.Unlock()
	}
	return ch, unsubscribe
}

func (m *Manager) publish(evt ActivityEvent) {
	if evt.ID == "" {
		evt.ID = newID("evt")
	}
	if evt.Timestamp.IsZero() {
		evt.Timestamp = time.Now().UTC()
	}
	if r, err := m.getRunner(evt.TaskID); err == nil {
		r.appendActivity(evt)
	}
	m.subMu.RLock()
	subs := m.subscribers[evt.TaskID]
	for ch := range subs {
		select {
		case ch <- evt:
		default:
			// Drop if subscriber buffer is full so engine execution never stalls.
		}
	}
	m.subMu.RUnlock()
}

// GetTask returns a snapshot of a task by ID.
func (m *Manager) GetTask(taskID string) (Task, error) {
	runner, err := m.getRunner(taskID)
	if err != nil {
		return Task{}, err
	}
	return runner.snapshotTask(), nil
}

// ListTasks returns snapshots of all tasks, newest first.
func (m *Manager) ListTasks() []Task {
	m.mu.RLock()
	order := slices.Clone(m.taskOrder)
	runners := make([]*TaskRunner, 0, len(order))
	for i := len(order) - 1; i >= 0; i-- {
		if r, ok := m.tasks[order[i]]; ok {
			runners = append(runners, r)
		}
	}
	m.mu.RUnlock()

	out := make([]Task, 0, len(runners))
	for _, r := range runners {
		out = append(out, r.snapshotTask())
	}
	return out
}

// GetTaskGraph returns the dual-graph snapshot (Exploration Graph + Asset Graph + Anchors) for a task.
func (m *Manager) GetTaskGraph(taskID string) (TaskGraph, error) {
	runner, err := m.getRunner(taskID)
	if err != nil {
		return TaskGraph{}, err
	}
	return runner.snapshotGraph(), nil
}

// GetGlobalAssetGraph returns the persisted Asset Graph for projectID (defaults to "global").
func (m *Manager) GetGlobalAssetGraph(ctx context.Context, projectID string) (graph.AssetGraph, error) {
	if strings.TrimSpace(projectID) == "" {
		projectID = defaultGlobalProjectID
	}
	return m.graphStore.GetAssetGraph(ctx, projectID)
}

// GetTaskFindings returns all findings recorded for a task.
func (m *Manager) GetTaskFindings(taskID string) ([]Finding, error) {
	runner, err := m.getRunner(taskID)
	if err != nil {
		return nil, err
	}
	return runner.snapshotFindings(), nil
}

// GetTaskIntents returns all exploration intents dispatched for a task.
func (m *Manager) GetTaskIntents(taskID string) ([]Intent, error) {
	runner, err := m.getRunner(taskID)
	if err != nil {
		return nil, err
	}
	return runner.snapshotIntents(), nil
}

// GetTaskActivities returns recent activity events recorded for a task.
func (m *Manager) GetTaskActivities(taskID string) ([]ActivityEvent, error) {
	runner, err := m.getRunner(taskID)
	if err != nil {
		return nil, err
	}
	return runner.snapshotActivities(), nil
}

// FindFindingTaskID locates the task ID owning findingID.
func (m *Manager) FindFindingTaskID(findingID string) (string, bool) {
	m.mu.RLock()
	runners := make([]*TaskRunner, 0, len(m.tasks))
	for _, r := range m.tasks {
		runners = append(runners, r)
	}
	m.mu.RUnlock()

	for _, r := range runners {
		r.mu.RLock()
		for _, f := range r.findings {
			if f.ID == findingID {
				taskID := r.task.ID
				r.mu.RUnlock()
				return taskID, true
			}
		}
		r.mu.RUnlock()
	}
	return "", false
}

// ListTaskTraffic returns recorded HTTP traffic for a task.
func (m *Manager) ListTaskTraffic(ctx context.Context, taskID string, limit int) ([]db.TrafficRecord, error) {
	return m.store.ListTraffic(ctx, taskID, limit)
}

func (m *Manager) getRunner(taskID string) (*TaskRunner, error) {
	m.mu.RLock()
	r, ok := m.tasks[taskID]
	m.mu.RUnlock()
	if !ok {
		return nil, ErrTaskNotFound
	}
	return r, nil
}

// --- TaskRunner: ARTEX-style Event-Driven Planner + Concurrent Worker Pool ---

// TaskRunner owns the runtime execution state of a single autonomous exploration task.
type TaskRunner struct {
	manager *Manager

	mu          sync.RWMutex
	task        Task
	nodes       []ExplorationNode
	edges       []ExplorationEdge
	anchors     []Anchor
	assetNodes  map[string]graph.AssetNode
	assetOrder  []string
	assetEdges  []graph.AssetEdge
	findings    []Finding
	frontier    []*Intent
	intentsByID map[string]*Intent
	goalProven  map[string]bool
	traces      []agent.TraceEntry
	activities  []ActivityEvent

	activeWorkers int
	paused        bool
	resumeCh      chan struct{}
	cancel        context.CancelFunc
	guard         *guardrails.Guard
	llmClient     agent.LLMClient
	toolbox       *agent.ToolBox

	plannerWake  chan struct{}
	frontierWake chan struct{}
	wg           sync.WaitGroup
}

func (r *TaskRunner) start(llmClient agent.LLMClient) error {
	r.mu.Lock()
	if r.task.Status == TaskStatusRunning || r.task.Status == TaskStatusPaused {
		r.mu.Unlock()
		return ErrTaskRunning
	}

	now := time.Now().UTC()
	r.task.Status = TaskStatusRunning
	r.task.Error = ""
	r.task.StartedAt = &now
	r.task.FinishedAt = nil
	r.paused = false
	r.resumeCh = nil
	r.llmClient = llmClient

	r.guard = guardrails.New(guardrails.Policy{
		Authorized:   r.task.Authorized,
		AllowedHosts: r.task.AllowedHosts,
		AllowedPaths: r.task.AllowedPaths,
		MaxRequests:  r.task.MaxRequests,
		MaxQPS:       r.task.MaxQPS,
		Dye:          r.task.Dye,
	})

	r.manager.mu.RLock()
	mailCh := r.manager.mailChannel
	baseTransport := r.manager.baseTransport
	r.manager.mu.RUnlock()

	r.toolbox = agent.NewToolBox(agent.ToolBoxConfig{
		Guard:         r.guard,
		Store:         r.manager.store,
		BaseTransport: baseTransport,
		Meta: recorder.Meta{
			ProjectID: r.task.ProjectID,
			RunID:     r.task.ID,
		},
		MailChannel: mailCh,
		Sink:        r,
	})

	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	workerCount := r.task.WorkerCount
	taskID := r.task.ID
	r.mu.Unlock()

	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventTaskStatus,
		Actor:     "engine",
		Message:   "自主探索任务已启动",
		Data:      map[string]any{"status": TaskStatusRunning},
		Timestamp: now,
	})

	r.wg.Add(1 + workerCount)
	go r.plannerLoop(ctx)
	for i := 1; i <= workerCount; i++ {
		workerID := fmt.Sprintf("worker-%d", i)
		go r.workerLoop(ctx, workerID)
	}

	r.wakePlanner()
	return nil
}

func (r *TaskRunner) pause() error {
	r.mu.Lock()
	if r.task.Status != TaskStatusRunning {
		r.mu.Unlock()
		return ErrTaskNotRunning
	}
	r.paused = true
	r.resumeCh = make(chan struct{})
	r.task.Status = TaskStatusPaused
	taskID := r.task.ID
	r.mu.Unlock()

	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventTaskStatus,
		Actor:     "engine",
		Message:   "任务已暂停",
		Data:      map[string]any{"status": TaskStatusPaused},
		Timestamp: time.Now().UTC(),
	})
	return nil
}

func (r *TaskRunner) resume() error {
	r.mu.Lock()
	if r.task.Status != TaskStatusPaused {
		r.mu.Unlock()
		return ErrTaskNotPaused
	}
	r.paused = false
	if r.resumeCh != nil {
		close(r.resumeCh)
		r.resumeCh = nil
	}
	r.task.Status = TaskStatusRunning
	taskID := r.task.ID
	r.mu.Unlock()

	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventTaskStatus,
		Actor:     "engine",
		Message:   "任务已恢复执行",
		Data:      map[string]any{"status": TaskStatusRunning},
		Timestamp: time.Now().UTC(),
	})
	r.wakePlanner()
	r.wakeWorkers()
	return nil
}

func (r *TaskRunner) stop() error {
	r.mu.Lock()
	cancel := r.cancel
	if r.paused && r.resumeCh != nil {
		close(r.resumeCh)
		r.resumeCh = nil
		r.paused = false
	}
	if r.task.Status == TaskStatusRunning || r.task.Status == TaskStatusPaused {
		r.task.Status = TaskStatusStopped
		now := time.Now().UTC()
		r.task.FinishedAt = &now
	}
	taskID := r.task.ID
	r.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	r.wg.Wait()

	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventTaskStatus,
		Actor:     "engine",
		Message:   "任务已手动停止",
		Data:      map[string]any{"status": TaskStatusStopped},
		Timestamp: time.Now().UTC(),
	})
	return nil
}

func (r *TaskRunner) waitIfPaused(ctx context.Context) bool {
	for {
		r.mu.RLock()
		paused := r.paused
		ch := r.resumeCh
		r.mu.RUnlock()
		if !paused || ch == nil {
			return ctx.Err() == nil
		}
		select {
		case <-ctx.Done():
			return false
		case <-ch:
		}
	}
}

func (r *TaskRunner) wakePlanner() {
	select {
	case r.plannerWake <- struct{}{}:
	default:
	}
}

func (r *TaskRunner) wakeWorkers() {
	select {
	case r.frontierWake <- struct{}{}:
	default:
	}
}

func (r *TaskRunner) addHumanHint(hint string) ExplorationNode {
	now := time.Now().UTC()
	r.mu.Lock()
	node := ExplorationNode{
		ID:        newID("hint"),
		TaskID:    r.task.ID,
		NodeType:  NodeTypeHint,
		Label:     "人工提示",
		Summary:   hint,
		Status:    "active",
		CreatedAt: now,
	}
	r.nodes = append(r.nodes, node)
	r.task.HumanHints = append(r.task.HumanHints, hint)
	taskID := r.task.ID
	r.mu.Unlock()

	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventHumanHint,
		Actor:     "human",
		Message:   hint,
		Data:      map[string]any{"node_id": node.ID},
		Timestamp: now,
	})
	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventGraphUpdated,
		Actor:     "human",
		Message:   "新增人工提示节点",
		Data:      map[string]any{"node_id": node.ID, "node_type": NodeTypeHint},
		Timestamp: now,
	})
	r.wakePlanner()
	return node
}

// --- GraphSink implementation (called by Worker ToolBox) ---

func (r *TaskRunner) RecordAsset(ctx context.Context, input agent.AssetInput) (string, error) {
	now := time.Now().UTC()
	r.mu.Lock()
	// Deduplicate by (node_type, name) within task.
	for _, id := range r.assetOrder {
		existing := r.assetNodes[id]
		if existing.NodeType == input.NodeType && strings.EqualFold(existing.Name, input.Name) {
			if len(input.Metadata) > 0 {
				if existing.Metadata == nil {
					existing.Metadata = make(map[string]any)
				}
				maps.Copy(existing.Metadata, input.Metadata)
				r.assetNodes[id] = existing
			}
			r.mu.Unlock()
			_ = r.manager.graphStore.UpsertAssetNode(ctx, existing)
			return id, nil
		}
	}

	assetID := newID("asset")
	meta := make(map[string]any)
	maps.Copy(meta, input.Metadata)
	node := graph.AssetNode{
		ID:        assetID,
		ProjectID: r.task.ProjectID,
		NodeType:  input.NodeType,
		Name:      input.Name,
		Metadata:  meta,
		CreatedAt: now,
	}
	r.assetNodes[assetID] = node
	r.assetOrder = append(r.assetOrder, assetID)

	var createdEdge *graph.AssetEdge
	if strings.TrimSpace(input.ParentID) != "" {
		rel := strings.TrimSpace(input.Relation)
		if rel == "" {
			rel = graph.RelExposes
		}
		edge := graph.AssetEdge{
			ID:           newID("aedge"),
			ProjectID:    r.task.ProjectID,
			SourceNodeID: input.ParentID,
			TargetNodeID: assetID,
			Relation:     rel,
			CreatedAt:    now,
		}
		r.assetEdges = append(r.assetEdges, edge)
		createdEdge = &edge
	}
	taskID := r.task.ID
	r.mu.Unlock()

	_ = r.manager.graphStore.UpsertAssetNode(ctx, node)
	if createdEdge != nil {
		_ = r.manager.graphStore.UpsertAssetEdge(ctx, *createdEdge)
	}

	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventGraphUpdated,
		Actor:     "worker",
		Message:   fmt.Sprintf("发现新资产 [%s] %s", input.NodeType, input.Name),
		Data:      map[string]any{"asset_id": assetID, "node_type": input.NodeType, "name": input.Name},
		Timestamp: now,
	})
	r.wakePlanner()
	return assetID, nil
}

func (r *TaskRunner) RecordFact(_ context.Context, input agent.FactInput) (string, error) {
	now := time.Now().UTC()
	factID := newID("fact")
	conf := strings.TrimSpace(input.Confidence)
	if conf == "" {
		conf = "medium"
	}

	r.mu.Lock()
	node := ExplorationNode{
		ID:       factID,
		TaskID:   r.task.ID,
		NodeType: NodeTypeFact,
		Label:    input.Summary,
		Summary:  input.Detail,
		Status:   conf,
		Metadata: map[string]any{
			"intent_id":  input.IntentID,
			"asset_id":   input.AssetID,
			"traffic_id": input.TrafficID,
			"confidence": conf,
		},
		CreatedAt: now,
	}
	r.nodes = append(r.nodes, node)
	if input.IntentID != "" {
		r.edges = append(r.edges, ExplorationEdge{
			ID:       newID("edge"),
			Source:   input.IntentID,
			Target:   factID,
			Relation: EdgeYields,
		})
	}
	if input.AssetID != "" {
		r.anchors = append(r.anchors, Anchor{
			ID:       newID("anc"),
			NodeID:   factID,
			AssetID:  input.AssetID,
			Relation: "anchors",
		})
	}
	taskID := r.task.ID
	r.mu.Unlock()

	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventGraphUpdated,
		Actor:     "worker",
		IntentID:  input.IntentID,
		Message:   fmt.Sprintf("记录事实：%s", input.Summary),
		Data:      map[string]any{"node_id": factID, "node_type": NodeTypeFact, "traffic_id": input.TrafficID},
		Timestamp: now,
	})
	r.wakePlanner()
	return factID, nil
}

func (r *TaskRunner) RecordFinding(ctx context.Context, input agent.FindingInput) (string, error) {
	now := time.Now().UTC()
	findingID := newID("find")
	sev := strings.ToLower(strings.TrimSpace(input.Severity))
	if sev == "" {
		sev = graph.SeverityMedium
	}

	r.mu.Lock()
	finding := Finding{
		ID:           findingID,
		TaskID:       r.task.ID,
		ProjectID:    r.task.ProjectID,
		IntentID:     input.IntentID,
		AssetID:      input.AssetID,
		Severity:     sev,
		Title:        input.Title,
		EntryPoint:   input.EntryPoint,
		AuthMethod:   input.AuthMethod,
		Summary:      input.Summary,
		Remediation:  input.Remediation,
		EvidenceIDs:  slices.Clone(input.EvidenceIDs),
		RetestStatus: graph.RetestStatusOpen,
		CreatedAt:    now,
	}
	if finding.EvidenceIDs == nil {
		finding.EvidenceIDs = make([]string, 0)
	}
	r.findings = append(r.findings, finding)
	r.task.Score = computeDefenseScore(r.findings)

	node := ExplorationNode{
		ID:       findingID,
		TaskID:   r.task.ID,
		NodeType: NodeTypeFinding,
		Label:    input.Title,
		Summary:  input.Summary,
		Status:   sev,
		Metadata: map[string]any{
			"severity":     sev,
			"entry_point":  input.EntryPoint,
			"auth_method":  input.AuthMethod,
			"evidence_ids": finding.EvidenceIDs,
		},
		CreatedAt: now,
	}
	r.nodes = append(r.nodes, node)
	if input.IntentID != "" {
		r.edges = append(r.edges, ExplorationEdge{
			ID:       newID("edge"),
			Source:   input.IntentID,
			Target:   findingID,
			Relation: EdgeYields,
		})
	}
	if input.AssetID != "" {
		r.anchors = append(r.anchors, Anchor{
			ID:       newID("anc"),
			NodeID:   findingID,
			AssetID:  input.AssetID,
			Relation: "anchors",
		})
	}
	taskID := r.task.ID
	r.mu.Unlock()

	_ = r.manager.graphStore.SaveFinding(ctx, graph.Finding{
		ID:           finding.ID,
		ProjectID:    finding.ProjectID,
		RunID:        finding.TaskID,
		EntryPoint:   finding.EntryPoint,
		AuthMethod:   finding.AuthMethod,
		Severity:     finding.Severity,
		Title:        finding.Title,
		Remediation:  finding.Remediation,
		EvidenceIDs:  finding.EvidenceIDs,
		RetestStatus: finding.RetestStatus,
		CreatedAt:    finding.CreatedAt,
	})

	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventFindingCreated,
		Actor:     "worker",
		IntentID:  input.IntentID,
		Message:   fmt.Sprintf("发现 [%s] %s", strings.ToUpper(sev), input.Title),
		Data:      map[string]any{"finding_id": findingID, "severity": sev, "title": input.Title},
		Timestamp: now,
	})
	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventGraphUpdated,
		Actor:     "worker",
		IntentID:  input.IntentID,
		Message:   fmt.Sprintf("新增缺陷节点：%s", input.Title),
		Data:      map[string]any{"node_id": findingID, "node_type": NodeTypeFinding},
		Timestamp: now,
	})
	r.wakePlanner()
	return findingID, nil
}

func (r *TaskRunner) SearchTraces(keyword string, limit int) []agent.TraceEntry {
	kw := strings.ToLower(strings.TrimSpace(keyword))
	if limit <= 0 {
		limit = 10
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]agent.TraceEntry, 0, min(limit, len(r.traces)))
	for i := len(r.traces) - 1; i >= 0 && len(out) < limit; i-- {
		tr := r.traces[i]
		if kw == "" ||
			strings.Contains(strings.ToLower(tr.Summary), kw) ||
			strings.Contains(strings.ToLower(tr.ToolName), kw) ||
			strings.Contains(strings.ToLower(tr.WorkerID), kw) {
			out = append(out, tr)
		}
	}
	return out
}

func (r *TaskRunner) appendTrace(entry agent.TraceEntry) {
	r.mu.Lock()
	r.traces = append(r.traces, entry)
	if len(r.traces) > 500 {
		r.traces = r.traces[len(r.traces)-500:]
	}
	r.mu.Unlock()
}

// --- Planner Loop ---

func plannerToolDefinitions() []agent.ToolDefinition {
	return []agent.ToolDefinition{
		{
			Name:        "update_todo_list",
			Description: "更新跨轮共享的 TodoList（新增、更新状态或备注），用于跨轮规划和进度追踪。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"items": map[string]any{
						"type": "array",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"id":       map[string]any{"type": "string"},
								"goal_id":  map[string]any{"type": "string"},
								"title":    map[string]any{"type": "string"},
								"status":   map[string]any{"type": "string", "enum": []string{"pending", "in_progress", "done", "blocked", "skipped"}},
								"priority": map[string]any{"type": "string", "enum": []string{"high", "medium", "low"}},
								"notes":    map[string]any{"type": "string"},
							},
							"required": []string{"title", "status"},
						},
					},
				},
				"required": []string{"items"},
			},
		},
		{
			Name:        "dispatch_intent",
			Description: "向 Frontier 队列派发一个新的探索意图（Intent），交由并发 Worker 执行多轮工具探测。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"goal_id":     map[string]any{"type": "string", "description": "关联的 Goal ID"},
					"todo_id":     map[string]any{"type": "string", "description": "可选关联的 Todo ID"},
					"title":       map[string]any{"type": "string", "description": "简短意图标题"},
					"instruction": map[string]any{"type": "string", "description": "给 Worker 的详细执行指令"},
					"target_hint": map[string]any{"type": "string", "description": "可选目标 URL 或接口路径提示"},
					"priority":    map[string]any{"type": "string", "enum": []string{"high", "medium", "low"}},
				},
				"required": []string{"title", "instruction"},
			},
		},
		{
			Name:        "mark_goal_proven",
			Description: "将某个测试目标（Goal）标记为已验证完成，并关联佐证 Fact 或 Finding 节点。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"goal_id":      map[string]any{"type": "string"},
					"summary":      map[string]any{"type": "string"},
					"evidence_ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
				"required": []string{"goal_id", "summary"},
			},
		},
		{
			Name:        "finish_exploration",
			Description: "当所有目标均已验证完毕或预算已充分使用时，结束本次自主探索任务。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"summary": map[string]any{"type": "string"},
				},
				"required": []string{"summary"},
			},
		},
	}
}

func (r *TaskRunner) plannerLoop(ctx context.Context) {
	defer r.wg.Done()

	idleRounds := 0
	for round := 1; round <= r.manager.maxPlannerRounds; round++ {
		select {
		case <-ctx.Done():
			return
		case <-r.plannerWake:
		}

		if !r.waitIfPaused(ctx) {
			return
		}

		if r.isDoneByState() {
			r.finishTask(TaskStatusCompleted, "", "所有测试目标已验证完成")
			return
		}

		// Sync request count from guard.
		r.syncRequestsUsed()
		if r.guard != nil && r.guard.Used() >= r.task.MaxRequests {
			r.finishTask(TaskStatusCompleted, "", "已达到请求预算上限，结束探索")
			return
		}

		digest := r.buildDualGraphDigest()
		resp, err := r.llmClient.ChatWithTools(ctx, agent.ChatRequest{
			SystemPrompt: plannerSystemPrompt,
			Messages: []agent.Message{
				{Role: "user", Content: digest},
			},
			Tools:       plannerToolDefinitions(),
			Temperature: 0.2,
		})
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			r.finishTask(TaskStatusFailed, err.Error(), fmt.Sprintf("Planner 调用模型失败：%v", err))
			return
		}

		if strings.TrimSpace(resp.Content) != "" {
			r.manager.publish(ActivityEvent{
				ID:        newID("evt"),
				TaskID:    r.task.ID,
				Type:      EventPlannerThink,
				Actor:     "planner",
				Message:   resp.Content,
				Data:      map[string]any{"round": round},
				Timestamp: time.Now().UTC(),
			})
		}

		dispatched := 0
		finishedRequested := false
		finishSummary := ""

		for _, tc := range resp.ToolCalls {
			switch tc.Name {
			case "update_todo_list":
				r.applyTodoUpdates(tc.Arguments)
			case "dispatch_intent":
				if r.applyDispatchIntent(tc.Arguments) {
					dispatched++
				}
			case "mark_goal_proven":
				r.applyMarkGoalProven(tc.Arguments)
			case "finish_exploration":
				var args struct {
					Summary string `json:"summary"`
				}
				_ = json.Unmarshal([]byte(tc.Arguments), &args)
				finishedRequested = true
				finishSummary = args.Summary
			}
		}

		if dispatched > 0 {
			idleRounds = 0
			r.wakeWorkers()
		}

		r.mu.RLock()
		allProven := r.allGoalsProvenLocked()
		pendingWork := r.activeWorkers + r.queuedIntentsLocked()
		r.mu.RUnlock()

		if (allProven || finishedRequested) && pendingWork == 0 {
			msg := finishSummary
			if msg == "" {
				msg = "所有测试目标已验证完成"
			}
			r.finishTask(TaskStatusCompleted, "", msg)
			return
		}

		if dispatched == 0 && pendingWork == 0 {
			idleRounds++
			if idleRounds >= 2 {
				r.finishTask(TaskStatusCompleted, "", "探索队列已清空，任务完成")
				return
			}
			r.wakePlanner()
		}
	}

	r.finishTask(TaskStatusCompleted, "", "已达到最大规划轮次，任务完成")
}

func (r *TaskRunner) applyTodoUpdates(rawArgs string) {
	var args struct {
		Items []TodoItem `json:"items"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil || len(args.Items) == 0 {
		return
	}
	now := time.Now().UTC()
	r.mu.Lock()
	for _, item := range args.Items {
		item.UpdatedAt = now
		if item.Priority == "" {
			item.Priority = "medium"
		}
		updated := false
		for i := range r.task.TodoList {
			if (item.ID != "" && r.task.TodoList[i].ID == item.ID) ||
				(item.ID == "" && strings.EqualFold(r.task.TodoList[i].Title, item.Title)) {
				if item.Title != "" {
					r.task.TodoList[i].Title = item.Title
				}
				if item.Status != "" {
					r.task.TodoList[i].Status = item.Status
				}
				if item.Priority != "" {
					r.task.TodoList[i].Priority = item.Priority
				}
				if item.Notes != "" {
					r.task.TodoList[i].Notes = item.Notes
				}
				r.task.TodoList[i].UpdatedAt = now
				updated = true
				break
			}
		}
		if !updated {
			if item.ID == "" {
				item.ID = fmt.Sprintf("todo_%d", len(r.task.TodoList)+1)
			}
			if item.Status == "" {
				item.Status = "pending"
			}
			r.task.TodoList = append(r.task.TodoList, item)
		}
	}
	taskID := r.task.ID
	r.mu.Unlock()

	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventGraphUpdated,
		Actor:     "planner",
		Message:   "Planner 更新了共享 TodoList",
		Timestamp: now,
	})
}

func (r *TaskRunner) applyDispatchIntent(rawArgs string) bool {
	var args struct {
		GoalID      string `json:"goal_id"`
		TodoID      string `json:"todo_id"`
		Title       string `json:"title"`
		Instruction string `json:"instruction"`
		TargetHint  string `json:"target_hint"`
		Priority    string `json:"priority"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return false
	}
	if strings.TrimSpace(args.Title) == "" || strings.TrimSpace(args.Instruction) == "" {
		return false
	}
	prio := strings.ToLower(strings.TrimSpace(args.Priority))
	if prio != "high" && prio != "medium" && prio != "low" {
		prio = "medium"
	}

	now := time.Now().UTC()
	intentID := newID("intent")

	r.mu.Lock()
	intent := &Intent{
		ID:          intentID,
		TaskID:      r.task.ID,
		GoalID:      strings.TrimSpace(args.GoalID),
		TodoID:      strings.TrimSpace(args.TodoID),
		Title:       strings.TrimSpace(args.Title),
		Instruction: strings.TrimSpace(args.Instruction),
		TargetHint:  strings.TrimSpace(args.TargetHint),
		Priority:    prio,
		Status:      "queued",
		CreatedAt:   now,
	}
	r.frontier = append(r.frontier, intent)
	r.intentsByID[intentID] = intent

	r.nodes = append(r.nodes, ExplorationNode{
		ID:       intentID,
		TaskID:   r.task.ID,
		NodeType: NodeTypeIntent,
		Label:    intent.Title,
		Summary:  intent.Instruction,
		Status:   "queued",
		Metadata: map[string]any{
			"goal_id":     intent.GoalID,
			"target_hint": intent.TargetHint,
			"priority":    intent.Priority,
		},
		CreatedAt: now,
	})
	if intent.GoalID != "" {
		r.edges = append(r.edges, ExplorationEdge{
			ID:       newID("edge"),
			Source:   intent.GoalID,
			Target:   intentID,
			Relation: EdgeSpawns,
		})
	}
	taskID := r.task.ID
	r.mu.Unlock()

	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventIntentDispatched,
		Actor:     "planner",
		IntentID:  intentID,
		Message:   fmt.Sprintf("派发探索意图：%s", intent.Title),
		Data:      map[string]any{"intent_id": intentID, "goal_id": intent.GoalID, "priority": intent.Priority},
		Timestamp: now,
	})
	return true
}

func (r *TaskRunner) applyMarkGoalProven(rawArgs string) {
	var args struct {
		GoalID      string   `json:"goal_id"`
		Summary     string   `json:"summary"`
		EvidenceIDs []string `json:"evidence_ids"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil || strings.TrimSpace(args.GoalID) == "" {
		return
	}
	now := time.Now().UTC()

	r.mu.Lock()
	r.goalProven[args.GoalID] = true
	for i := range r.nodes {
		if r.nodes[i].ID == args.GoalID && r.nodes[i].NodeType == NodeTypeGoal {
			r.nodes[i].Status = "proven"
			if strings.TrimSpace(args.Summary) != "" {
				r.nodes[i].Summary = args.Summary
			}
			break
		}
	}
	for _, evID := range args.EvidenceIDs {
		if strings.TrimSpace(evID) != "" {
			r.edges = append(r.edges, ExplorationEdge{
				ID:       newID("edge"),
				Source:   evID,
				Target:   args.GoalID,
				Relation: EdgeProves,
			})
		}
	}
	for i := range r.task.TodoList {
		if r.task.TodoList[i].GoalID == args.GoalID {
			r.task.TodoList[i].Status = "done"
			r.task.TodoList[i].Notes = args.Summary
			r.task.TodoList[i].UpdatedAt = now
		}
	}
	taskID := r.task.ID
	r.mu.Unlock()

	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventGraphUpdated,
		Actor:     "planner",
		Message:   fmt.Sprintf("目标已验证完成：%s", args.GoalID),
		Data:      map[string]any{"goal_id": args.GoalID, "status": "proven", "summary": args.Summary},
		Timestamp: now,
	})
}

// --- Worker Pool ---

func (r *TaskRunner) workerLoop(ctx context.Context, workerID string) {
	defer r.wg.Done()

	for {
		if !r.waitIfPaused(ctx) {
			return
		}

		intent := r.claimNextIntent(workerID)
		if intent == nil {
			select {
			case <-ctx.Done():
				return
			case <-r.frontierWake:
				continue
			}
		}

		r.executeIntent(ctx, workerID, intent)
	}
}

func (r *TaskRunner) claimNextIntent(workerID string) *Intent {
	r.mu.Lock()
	defer r.mu.Unlock()

	bestIdx := -1
	bestScore := -1
	for i, it := range r.frontier {
		if it.Status != "queued" {
			continue
		}
		score := priorityRank(it.Priority)
		if score > bestScore {
			bestScore = score
			bestIdx = i
		}
	}
	if bestIdx == -1 {
		return nil
	}

	now := time.Now().UTC()
	it := r.frontier[bestIdx]
	it.Status = "running"
	it.WorkerID = workerID
	it.StartedAt = &now
	r.activeWorkers++

	for i := range r.nodes {
		if r.nodes[i].ID == it.ID {
			r.nodes[i].Status = "running"
			break
		}
	}
	return it
}

func (r *TaskRunner) executeIntent(ctx context.Context, workerID string, intent *Intent) {
	defer func() {
		r.mu.Lock()
		r.activeWorkers--
		r.mu.Unlock()
		r.syncRequestsUsed()
		r.wakePlanner()
		r.wakeWorkers()
	}()

	messages := []agent.Message{
		{
			Role:    "user",
			Content: r.buildWorkerPrompt(intent),
		},
	}

	var finalSummary string
	var execErr error
	toolDefs := r.toolbox.Definitions()

	for turn := 1; turn <= r.manager.maxWorkerTurns; turn++ {
		if !r.waitIfPaused(ctx) {
			return
		}
		if ctx.Err() != nil {
			return
		}

		resp, err := r.llmClient.ChatWithTools(ctx, agent.ChatRequest{
			SystemPrompt: workerSystemPrompt,
			Messages:     messages,
			Tools:        toolDefs,
			Temperature:  0.1,
		})
		if err != nil {
			execErr = err
			break
		}

		if strings.TrimSpace(resp.Content) != "" {
			finalSummary = resp.Content
		}

		if len(resp.ToolCalls) == 0 {
			break
		}

		messages = append(messages, agent.Message{
			Role:      "assistant",
			Content:   resp.Content,
			ToolCalls: resp.ToolCalls,
		})

		for _, tc := range resp.ToolCalls {
			r.manager.publish(ActivityEvent{
				ID:        newID("evt"),
				TaskID:    r.task.ID,
				Type:      EventWorkerToolCall,
				Actor:     workerID,
				IntentID:  intent.ID,
				Message:   fmt.Sprintf("调用工具 %s", tc.Name),
				Data:      map[string]any{"tool": tc.Name, "arguments": tc.Arguments},
				Timestamp: time.Now().UTC(),
			})

			toolResult, toolErr := r.toolbox.Execute(ctx, intent.ID, tc.Name, tc.Arguments)
			if toolErr != nil {
				toolResult = fmt.Sprintf(`{"error":%q}`, toolErr.Error())
			}

			r.appendTrace(agent.TraceEntry{
				WorkerID:  workerID,
				IntentID:  intent.ID,
				ToolName:  tc.Name,
				Summary:   truncateSnippet(toolResult, 300),
				Timestamp: time.Now().UTC(),
			})

			r.manager.publish(ActivityEvent{
				ID:        newID("evt"),
				TaskID:    r.task.ID,
				Type:      EventWorkerToolResult,
				Actor:     workerID,
				IntentID:  intent.ID,
				Message:   fmt.Sprintf("工具 %s 执行完成", tc.Name),
				Data:      map[string]any{"tool": tc.Name, "result_preview": truncateSnippet(toolResult, 400)},
				Timestamp: time.Now().UTC(),
			})

			messages = append(messages, agent.Message{
				Role:       "tool",
				ToolCallID: tc.ID,
				Name:       tc.Name,
				Content:    toolResult,
			})
		}
	}

	now := time.Now().UTC()
	r.mu.Lock()
	intent.FinishedAt = &now
	intent.Summary = finalSummary
	if execErr != nil {
		intent.Status = "failed"
		intent.Error = execErr.Error()
	} else {
		intent.Status = "done"
	}
	for i := range r.nodes {
		if r.nodes[i].ID == intent.ID {
			r.nodes[i].Status = intent.Status
			if finalSummary != "" {
				r.nodes[i].Summary = finalSummary
			}
			break
		}
	}
	r.mu.Unlock()
}

// --- RetestFinding ---

func (r *TaskRunner) retestFinding(ctx context.Context, findingID string) (RetestResult, error) {
	r.mu.RLock()
	var target *Finding
	targetIdx := -1
	for i := range r.findings {
		if r.findings[i].ID == findingID {
			cp := r.findings[i]
			target = &cp
			targetIdx = i
			break
		}
	}
	taskSnap := r.task
	r.mu.RUnlock()

	if target == nil {
		return RetestResult{}, ErrFindingNotFound
	}

	// Look up original recorded traffic records matching EvidenceIDs.
	records, err := r.manager.store.ListTraffic(ctx, taskSnap.ID, 500)
	if err != nil {
		return RetestResult{}, err
	}
	evidenceSet := make(map[string]struct{}, len(target.EvidenceIDs))
	for _, id := range target.EvidenceIDs {
		evidenceSet[id] = struct{}{}
	}
	matched := make([]db.TrafficRecord, 0, len(target.EvidenceIDs))
	for _, rec := range records {
		if _, ok := evidenceSet[rec.ID]; ok {
			matched = append(matched, rec)
		}
	}

	// Build a dedicated guarded+recorded HTTP client for retesting.
	retestGuard := guardrails.New(guardrails.Policy{
		Authorized:   taskSnap.Authorized,
		AllowedHosts: taskSnap.AllowedHosts,
		AllowedPaths: taskSnap.AllowedPaths,
		MaxRequests:  max(10, len(matched)*2),
		MaxQPS:       taskSnap.MaxQPS,
		Dye:          taskSnap.Dye,
	})
	r.manager.mu.RLock()
	baseTransport := r.manager.baseTransport
	r.manager.mu.RUnlock()

	retestToolBox := agent.NewToolBox(agent.ToolBoxConfig{
		Guard:         retestGuard,
		Store:         r.manager.store,
		BaseTransport: baseTransport,
		Meta: recorder.Meta{
			ProjectID: taskSnap.ProjectID,
			RunID:     taskSnap.ID,
			StepID:    "retest_" + findingID,
		},
	})

	newEvidence := make([]string, 0)
	newStatus := graph.RetestStatusOpen
	var summary string

	if len(matched) == 0 {
		// Fall back to probing EntryPoint if it's a full URL or relative path under TargetURL.
		probeURL := resolveRetestURL(taskSnap.TargetURL, target.EntryPoint)
		rawOut, probeErr := retestToolBox.Execute(ctx, target.IntentID, "http_probe", mustJSONString(map[string]any{
			"method": http.MethodGet,
			"url":    probeURL,
			"repeat": 1,
		}))
		if probeErr != nil {
			return RetestResult{}, probeErr
		}
		var parsed struct {
			Attempts []struct {
				StatusCode int    `json:"status_code"`
				TrafficID  string `json:"traffic_id"`
			} `json:"attempts"`
		}
		_ = json.Unmarshal([]byte(rawOut), &parsed)
		if len(parsed.Attempts) > 0 {
			if parsed.Attempts[0].TrafficID != "" {
				newEvidence = append(newEvidence, parsed.Attempts[0].TrafficID)
			}
			sc := parsed.Attempts[0].StatusCode
			if sc == http.StatusTooManyRequests || sc == http.StatusForbidden || sc == http.StatusUnauthorized || sc == http.StatusBadRequest {
				newStatus = graph.RetestStatusFixed
				summary = fmt.Sprintf("复测请求被拦截（HTTP %d），判定为已修复", sc)
			} else {
				newStatus = graph.RetestStatusRegressed
				summary = fmt.Sprintf("复测请求仍返回 HTTP %d，风险尚未消除", sc)
			}
		}
	} else {
		allBlocked := true
		statusNotes := make([]string, 0, len(matched))
		for _, rec := range matched {
			hdrs := make(map[string]string, len(rec.ReqHeaders))
			for k, vals := range rec.ReqHeaders {
				if strings.HasPrefix(strings.ToLower(k), "x-gatepilot-") || len(vals) == 0 || vals[0] == "[REDACTED]" {
					continue
				}
				hdrs[k] = vals[0]
			}
			rawOut, probeErr := retestToolBox.Execute(ctx, target.IntentID, "http_probe", mustJSONString(map[string]any{
				"method":  rec.Method,
				"url":     rec.URL,
				"headers": hdrs,
				"body":    rec.ReqBody,
				"repeat":  1,
			}))
			if probeErr != nil {
				allBlocked = false
				statusNotes = append(statusNotes, fmt.Sprintf("%s %s 复测失败: %v", rec.Method, rec.URL, probeErr))
				continue
			}
			var parsed struct {
				Attempts []struct {
					StatusCode int    `json:"status_code"`
					TrafficID  string `json:"traffic_id"`
				} `json:"attempts"`
			}
			_ = json.Unmarshal([]byte(rawOut), &parsed)
			if len(parsed.Attempts) > 0 {
				att := parsed.Attempts[0]
				if att.TrafficID != "" {
					newEvidence = append(newEvidence, att.TrafficID)
				}
				statusNotes = append(statusNotes, fmt.Sprintf("%s %s -> HTTP %d (原 %d)", rec.Method, rec.URL, att.StatusCode, rec.StatusCode))
				if att.StatusCode >= 200 && att.StatusCode < 300 {
					allBlocked = false
				}
			}
		}
		if allBlocked {
			newStatus = graph.RetestStatusFixed
			summary = "复测已拦截：" + strings.Join(statusNotes, "; ")
		} else {
			newStatus = graph.RetestStatusRegressed
			summary = "复测仍可复现：" + strings.Join(statusNotes, "; ")
		}
	}

	now := time.Now().UTC()
	prevStatus := target.RetestStatus

	r.mu.Lock()
	if targetIdx >= 0 && targetIdx < len(r.findings) {
		r.findings[targetIdx].RetestStatus = newStatus
		r.findings[targetIdx].RetestNote = summary
		r.findings[targetIdx].RetestedAt = &now
		r.task.Score = computeDefenseScore(r.findings)
	}
	r.mu.Unlock()

	_ = r.manager.graphStore.UpdateFindingRetestStatus(ctx, findingID, newStatus)
	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskSnap.ID,
		Type:      EventGraphUpdated,
		Actor:     "engine",
		Message:   fmt.Sprintf("缺陷 %s 复测完成：%s -> %s", findingID, prevStatus, newStatus),
		Data:      map[string]any{"finding_id": findingID, "retest_status": newStatus, "summary": summary},
		Timestamp: now,
	})

	return RetestResult{
		FindingID:      findingID,
		PreviousStatus: prevStatus,
		NewStatus:      newStatus,
		Summary:        summary,
		EvidenceIDs:    newEvidence,
		CheckedAt:      now,
	}, nil
}

// --- Helpers & Digest Builders ---

func (r *TaskRunner) finishTask(status TaskStatus, errMsg, message string) {
	now := time.Now().UTC()
	r.mu.Lock()
	if r.task.Status == TaskStatusStopped {
		r.mu.Unlock()
		return
	}
	r.task.Status = status
	r.task.Error = errMsg
	r.task.FinishedAt = &now
	if r.guard != nil {
		r.task.RequestsUsed = r.guard.Used()
	}
	r.task.Score = computeDefenseScore(r.findings)
	cancel := r.cancel
	taskID := r.task.ID
	r.mu.Unlock()

	if cancel != nil {
		cancel()
	}

	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventTaskStatus,
		Actor:     "engine",
		Message:   message,
		Data:      map[string]any{"status": status, "error": errMsg},
		Timestamp: now,
	})
}

func (r *TaskRunner) syncRequestsUsed() {
	r.mu.Lock()
	if r.guard != nil {
		r.task.RequestsUsed = r.guard.Used()
	}
	r.mu.Unlock()
}

func (r *TaskRunner) isDoneByState() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.allGoalsProvenLocked() && r.activeWorkers == 0 && r.queuedIntentsLocked() == 0
}

func (r *TaskRunner) allGoalsProvenLocked() bool {
	if len(r.goalProven) == 0 {
		return false
	}
	for _, proven := range r.goalProven {
		if !proven {
			return false
		}
	}
	return true
}

func (r *TaskRunner) queuedIntentsLocked() int {
	n := 0
	for _, it := range r.frontier {
		if it.Status == "queued" {
			n++
		}
	}
	return n
}

func (r *TaskRunner) buildDualGraphDigest() string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	var b strings.Builder
	fmt.Fprintf(&b, "目标 URL: %s\n", r.task.TargetURL)
	if r.task.Note != "" {
		fmt.Fprintf(&b, "用户备注/线索: %s\n", r.task.Note)
	}
	used := 0
	if r.guard != nil {
		used = r.guard.Used()
	}
	fmt.Fprintf(&b, "请求预算: %d / %d，活跃 Worker: %d，队列中 Intent: %d\n\n", used, r.task.MaxRequests, r.activeWorkers, r.queuedIntentsLocked())

	b.WriteString("## 测试目标 (Goals)\n")
	for _, g := range r.task.Goals {
		st := "pending"
		if r.goalProven[g.ID] {
			st = "proven"
		}
		fmt.Fprintf(&b, "- [%s] (%s) %s: %s\n", g.ID, st, g.Title, g.Description)
	}

	b.WriteString("\n## 共享 TodoList\n")
	for _, td := range r.task.TodoList {
		fmt.Fprintf(&b, "- [%s] (%s/%s) %s", td.ID, td.Status, td.Priority, td.Title)
		if td.Notes != "" {
			fmt.Fprintf(&b, " — %s", td.Notes)
		}
		b.WriteByte('\n')
	}

	b.WriteString("\n## 已发现资产 (Asset Graph)\n")
	if len(r.assetOrder) == 0 {
		b.WriteString("- 暂无（请先派发注册面测绘 Intent，使用 fetch_page_and_js 发现动态入口）\n")
	} else {
		for _, id := range r.assetOrder {
			a := r.assetNodes[id]
			fmt.Fprintf(&b, "- [%s] %s: %s\n", a.ID, a.NodeType, a.Name)
		}
	}

	b.WriteString("\n## 近期事实与发现 (Facts & Findings)\n")
	factCount := 0
	for _, n := range r.nodes {
		if n.NodeType == NodeTypeFact || n.NodeType == NodeTypeFinding {
			fmt.Fprintf(&b, "- [%s] (%s) %s: %s\n", n.ID, n.NodeType, n.Label, truncateSnippet(n.Summary, 200))
			factCount++
		}
	}
	if factCount == 0 {
		b.WriteString("- 暂无\n")
	}

	if len(r.task.HumanHints) > 0 {
		b.WriteString("\n## 人工提示 (Human Hints)\n")
		for _, h := range r.task.HumanHints {
			fmt.Fprintf(&b, "- %s\n", h)
		}
	}

	return b.String()
}

func (r *TaskRunner) buildWorkerPrompt(intent *Intent) string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	var b strings.Builder
	fmt.Fprintf(&b, "目标 URL: %s\n", r.task.TargetURL)
	fmt.Fprintf(&b, "当前探索意图 [%s]: %s\n", intent.ID, intent.Title)
	fmt.Fprintf(&b, "执行指令: %s\n", intent.Instruction)
	if intent.TargetHint != "" {
		fmt.Fprintf(&b, "目标提示: %s\n", intent.TargetHint)
	}
	if len(r.assetOrder) > 0 {
		b.WriteString("\n已知资产:\n")
		for _, id := range r.assetOrder {
			a := r.assetNodes[id]
			fmt.Fprintf(&b, "- [%s] %s: %s\n", a.ID, a.NodeType, a.Name)
		}
	}
	b.WriteString("\n安全约束:\n")
	for _, c := range r.task.Constraints {
		fmt.Fprintf(&b, "- %s\n", c.Rule)
	}
	return b.String()
}

func (r *TaskRunner) snapshotTask() Task {
	r.mu.RLock()
	defer r.mu.RUnlock()

	cp := r.task
	cp.TemplateIDs = slices.Clone(r.task.TemplateIDs)
	cp.AllowedHosts = slices.Clone(r.task.AllowedHosts)
	cp.AllowedPaths = slices.Clone(r.task.AllowedPaths)
	cp.Goals = slices.Clone(r.task.Goals)
	cp.Constraints = slices.Clone(r.task.Constraints)
	cp.TodoList = slices.Clone(r.task.TodoList)
	cp.HumanHints = slices.Clone(r.task.HumanHints)
	if r.task.StartedAt != nil {
		t := *r.task.StartedAt
		cp.StartedAt = &t
	}
	if r.task.FinishedAt != nil {
		t := *r.task.FinishedAt
		cp.FinishedAt = &t
	}
	if r.guard != nil {
		cp.RequestsUsed = r.guard.Used()
	}
	return cp
}

func (r *TaskRunner) snapshotGraph() TaskGraph {
	r.mu.RLock()
	defer r.mu.RUnlock()

	nodes := make([]ExplorationNode, len(r.nodes))
	for i, n := range r.nodes {
		cp := n
		cp.Metadata = maps.Clone(n.Metadata)
		nodes[i] = cp
	}
	assets := make([]graph.AssetNode, 0, len(r.assetOrder))
	for _, id := range r.assetOrder {
		a := r.assetNodes[id]
		a.Metadata = maps.Clone(a.Metadata)
		assets = append(assets, a)
	}
	return TaskGraph{
		TaskID:  r.task.ID,
		Nodes:   nodes,
		Edges:   slices.Clone(r.edges),
		Anchors: slices.Clone(r.anchors),
		Assets: graph.AssetGraph{
			ProjectID: r.task.ProjectID,
			Nodes:     assets,
			Edges:     slices.Clone(r.assetEdges),
		},
	}
}

func (r *TaskRunner) appendActivity(evt ActivityEvent) {
	r.mu.Lock()
	r.activities = append(r.activities, evt)
	if len(r.activities) > 500 {
		r.activities = r.activities[len(r.activities)-500:]
	}
	r.mu.Unlock()
}

func (r *TaskRunner) snapshotIntents() []Intent {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]Intent, len(r.frontier))
	for i, it := range r.frontier {
		cp := *it
		if it.StartedAt != nil {
			t := *it.StartedAt
			cp.StartedAt = &t
		}
		if it.FinishedAt != nil {
			t := *it.FinishedAt
			cp.FinishedAt = &t
		}
		out[i] = cp
	}
	return out
}

func (r *TaskRunner) snapshotActivities() []ActivityEvent {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]ActivityEvent, len(r.activities))
	for i, evt := range r.activities {
		cp := evt
		cp.Data = maps.Clone(evt.Data)
		out[i] = cp
	}
	return out
}

func (r *TaskRunner) snapshotFindings() []Finding {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]Finding, len(r.findings))
	for i, f := range r.findings {
		cp := f
		cp.EvidenceIDs = slices.Clone(f.EvidenceIDs)
		if f.RetestedAt != nil {
			t := *f.RetestedAt
			cp.RetestedAt = &t
		}
		out[i] = cp
	}
	return out
}

func computeDefenseScore(findings []Finding) int {
	score := 100
	for _, f := range findings {
		if f.RetestStatus == graph.RetestStatusFixed {
			continue
		}
		switch strings.ToLower(f.Severity) {
		case graph.SeverityCritical:
			score -= 30
		case graph.SeverityHigh:
			score -= 20
		case graph.SeverityMedium:
			score -= 10
		case graph.SeverityLow:
			score -= 5
		}
	}
	if score < 0 {
		return 0
	}
	return score
}

func priorityRank(p string) int {
	switch strings.ToLower(p) {
	case "high":
		return 3
	case "medium":
		return 2
	case "low":
		return 1
	default:
		return 2
	}
}

func resolveRetestURL(targetURL, entryPoint string) string {
	ep := strings.TrimSpace(entryPoint)
	if strings.HasPrefix(ep, "http://") || strings.HasPrefix(ep, "https://") {
		return ep
	}
	base, err := url.Parse(targetURL)
	if err != nil || ep == "" {
		return targetURL
	}
	ref, err := url.Parse(ep)
	if err != nil {
		return targetURL
	}
	return base.ResolveReference(ref).String()
}

func truncateSnippet(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

func mustJSONString(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func newID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}

const plannerSystemPrompt = `你是 GatePilot 注册防线自主红队测试引擎的 Planner（规划器）。
你的职责是基于双图谱摘要（Asset Graph + Exploration Graph）和跨轮共享 TodoList，自主规划注册防御测试路径：
1. 不要假设任何固定 API 路径，先派发入口测绘 Intent 让 Worker 使用 fetch_page_and_js 动态发现注册页、表单与 JS 中的接口路径。
2. 结合新发现的资产、事实（Fact）、缺陷（Finding）与人工提示（Human Hints），通过 update_todo_list 维护共享任务清单，并通过 dispatch_intent 派发针对性的验证意图。
3. 当某个测试目标已有充分证据（证明存在缺陷或证明防御有效）时，调用 mark_goal_proven 标记目标完成。
4. 当所有目标均已验证完毕或无更多有效探测方向时，调用 finish_exploration 结束任务。`

const workerSystemPrompt = `你是 GatePilot 注册防线自主红队测试引擎的 Worker（执行代理）。
你必须通过提供的工具完成当前探索意图：
1. 先调用 fetch_page_and_js 抓取页面和同源 JS，动态发现注册/发码/校验端点与风控线索，严禁凭空猜测固定路径。
2. 使用 http_probe 发送受护栏和流量染色保护的 HTTP 探测请求，严格记录每次请求返回的 traffic_id。
3. 发现入口、接口、认证方式或风控控件后，立即调用 record_asset 写入资产图谱。
4. 观察到关键响应、限流行为或防御特征时，调用 record_fact 写入探索图谱。
5. 确认存在真实注册防线缺陷时，调用 record_finding 并附上 traffic_id 列表与可落地修复建议。
6. 如有需要，可调用 search_worker_traces 查看同任务其他 Worker 的近期操作。`
