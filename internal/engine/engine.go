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
	"github.com/smileboywtu/gatepilot/internal/mcp"
	"github.com/smileboywtu/gatepilot/internal/netproxy"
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
	LLMPool          *agent.LLMPool
	LLMClient        agent.LLMClient // Optional override (e.g. mock LLMClient in tests)
	MCPManager       *mcp.Manager
	Settings         *SystemSettings
	Store            db.Store
	GraphStore       graph.GraphStore
	MailChannel      mail.VerificationChannel
	BaseTransport    http.RoundTripper
	MaxWorkerTurns   int
	MaxPlannerRounds int
}

// Manager coordinates autonomous exploration tasks, dual-graph persistence, LLM pool, catalogs, MCP servers, and SSE event streams.
type Manager struct {
	mu               sync.RWMutex
	llmPool          *agent.LLMPool
	llmOverride      agent.LLMClient
	mcpManager       *mcp.Manager
	settings         SystemSettings
	agents           *agent.AgentRegistry
	tools            *agent.ToolRegistry
	skills           *agent.SkillRegistry
	store            db.Store
	graphStore       graph.GraphStore
	mailChannel      mail.VerificationChannel
	baseTransport    http.RoundTripper
	maxWorkerTurns   int
	maxPlannerRounds int

	tasks      map[string]*TaskRunner
	taskOrder  []string
	broadcasts []BroadcastItem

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
	pool := cfg.LLMPool
	if pool == nil {
		pool = agent.NewLLMPoolFromConfig(cfg.LLMConfig)
	}
	mcpMgr := cfg.MCPManager
	if mcpMgr == nil {
		mcpMgr = mcp.NewManager(nil)
	}
	settings := DefaultSystemSettings()
	if cfg.Settings != nil {
		settings = cfg.Settings.Normalize()
	}
	if settings.GlobalProxyURL != "" {
		_ = pool.SetProxy(settings.GlobalProxyURL, settings.NoProxy)
		_ = mcpMgr.SetProxy(settings.GlobalProxyURL, settings.NoProxy)
	}
	return &Manager{
		llmPool:          pool,
		llmOverride:      cfg.LLMClient,
		mcpManager:       mcpMgr,
		settings:         settings,
		agents:           agent.NewAgentRegistry(),
		tools:            agent.NewToolRegistry(),
		skills:           agent.NewSkillRegistry(),
		store:            store,
		graphStore:       gStore,
		mailChannel:      cfg.MailChannel,
		baseTransport:    cfg.BaseTransport,
		maxWorkerTurns:   cfg.MaxWorkerTurns,
		maxPlannerRounds: cfg.MaxPlannerRounds,
		tasks:            make(map[string]*TaskRunner),
		broadcasts:       make([]BroadcastItem, 0),
		subscribers:      make(map[string]map[chan ActivityEvent]struct{}),
	}
}

// LLMPool returns the manager's multi-profile LLM pool.
func (m *Manager) LLMPool() *agent.LLMPool {
	return m.llmPool
}

// MCP returns the manager's remote MCP server registry and dispatcher.
func (m *Manager) MCP() *mcp.Manager {
	return m.mcpManager
}

// Agents returns the built-in agent registry.
func (m *Manager) Agents() *agent.AgentRegistry {
	return m.agents
}

// Tools returns the built-in tool catalog registry.
func (m *Manager) Tools() *agent.ToolRegistry {
	return m.tools
}

// Skills returns the built-in and custom skill registry.
func (m *Manager) Skills() *agent.SkillRegistry {
	return m.skills
}

// HasConfiguredLLM reports whether an override client or at least one enabled profile with an API key exists.
func (m *Manager) HasConfiguredLLM() bool {
	m.mu.RLock()
	override := m.llmOverride
	m.mu.RUnlock()
	if override != nil {
		return true
	}
	return m.llmPool.HasConfiguredProfile()
}

// GetSettings returns the current normalized SystemSettings.
func (m *Manager) GetSettings() SystemSettings {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.settings
}

// SetSettings updates and normalizes SystemSettings, preserving existing WebSearch.APIKey when omitted
// and propagating GlobalProxyURL + NoProxy to LLMPool.
func (m *Manager) SetSettings(in SystemSettings) SystemSettings {
	m.mu.Lock()
	if strings.TrimSpace(in.WebSearch.APIKey) == "" && m.settings.WebSearch.APIKey != "" {
		in.WebSearch.APIKey = m.settings.WebSearch.APIKey
	}
	norm := in.Normalize()
	m.settings = norm
	m.mu.Unlock()

	_ = m.llmPool.SetProxy(norm.GlobalProxyURL, norm.NoProxy)
	if m.mcpManager != nil {
		_ = m.mcpManager.SetProxy(norm.GlobalProxyURL, norm.NoProxy)
	}
	return norm
}

// SyncRoutingFromAgent updates LLMRouting when an agent's llm_profile_id is edited.
func (m *Manager) SyncRoutingFromAgent(agentID, profileID string) {
	routing := m.llmPool.GetRouting()
	switch strings.ToLower(strings.TrimSpace(agentID)) {
	case agent.RolePlanner:
		routing.PlannerProfileID = strings.TrimSpace(profileID)
	case agent.RoleWorker:
		routing.WorkerProfileID = strings.TrimSpace(profileID)
	case agent.RoleRetester:
		routing.RetesterProfileID = strings.TrimSpace(profileID)
	default:
		return
	}
	m.llmPool.SetRouting(routing)
}

// SyncAgentsFromRouting updates AgentRegistry role bindings when LLMRouting is edited.
func (m *Manager) SyncAgentsFromRouting(r agent.LLMRouting) {
	m.agents.SetAgentLLMProfile(agent.RolePlanner, r.PlannerProfileID)
	m.agents.SetAgentLLMProfile(agent.RoleWorker, r.WorkerProfileID)
	m.agents.SetAgentLLMProfile(agent.RoleRetester, r.RetesterProfileID)
}

// ListBroadcasts returns up to limit recent global broadcasts across all tasks (newest first).
func (m *Manager) ListBroadcasts(limit int) []BroadcastItem {
	if limit <= 0 {
		limit = 30
	}
	if limit > 200 {
		limit = 200
	}
	m.mu.RLock()
	defer m.mu.RUnlock()

	n := len(m.broadcasts)
	out := make([]BroadcastItem, 0, min(limit, n))
	for i := n - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, m.broadcasts[i])
	}
	return out
}

// GetTaskBroadcasts returns broadcasts recorded for a single task (oldest first).
func (m *Manager) GetTaskBroadcasts(taskID string) ([]BroadcastItem, error) {
	runner, err := m.getRunner(taskID)
	if err != nil {
		return nil, err
	}
	return runner.snapshotBroadcasts(), nil
}

func (m *Manager) appendGlobalBroadcast(item BroadcastItem) {
	m.mu.Lock()
	m.broadcasts = append(m.broadcasts, item)
	if len(m.broadcasts) > 500 {
		m.broadcasts = m.broadcasts[len(m.broadcasts)-500:]
	}
	m.mu.Unlock()
}

// GetLLMConfig returns the normalized default LLM configuration (APIKey is excluded from JSON).
func (m *Manager) GetLLMConfig() agent.LLMConfig {
	return m.llmPool.GetDefaultConfig()
}

// SetLLMConfig updates the active default LLM configuration in LLMPool.
func (m *Manager) SetLLMConfig(cfg agent.LLMConfig) {
	m.llmPool.SetDefaultConfig(cfg)
}

// SetMailChannel updates the optional email verification channel for future tasks.
func (m *Manager) SetMailChannel(ch mail.VerificationChannel) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mailChannel = ch
}

// TestLLMConnection validates the currently configured default LLM endpoint and API key.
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
	m.mu.RUnlock()

	if override != nil {
		return override, nil
	}
	cfg := m.llmPool.GetDefaultConfig()
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, agent.ErrLLMNotConfigured
	}
	settings := m.GetSettings()
	return agent.NewLLMClientWithProxy(cfg, settings.GlobalProxyURL, settings.NoProxy)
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
	settings := m.GetSettings()
	workers := req.WorkerConcurrency
	if workers <= 0 {
		workers = req.WorkerCount
	}
	if workers <= 0 {
		workers = settings.DefaultWorkerConcurrency
	}
	if workers < 1 {
		workers = 1
	}
	if workers > 8 {
		workers = 8
	}

	timeoutMin := req.TimeoutMinutes
	if timeoutMin <= 0 {
		timeoutMin = settings.DefaultTimeoutMinutes
	}
	if timeoutMin < 1 {
		timeoutMin = 1
	}
	if timeoutMin > 240 {
		timeoutMin = 240
	}

	wrapupGraceSec := req.WrapupGraceSeconds
	if wrapupGraceSec <= 0 {
		wrapupGraceSec = settings.WrapupGraceSeconds
	}
	if wrapupGraceSec < 3 {
		wrapupGraceSec = 3
	}
	if wrapupGraceSec > 120 {
		wrapupGraceSec = 120
	}

	company := strings.TrimSpace(req.Company)
	if company == "" {
		company = graph.InferCompanyFromDomain(parsed.Host)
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
		ID:                taskID,
		ProjectID:         projectID,
		Company:           company,
		TargetURL:         targetURL,
		TemplateIDs:       resolvedTemplateIDs,
		Note:              strings.TrimSpace(req.Note),
		Status:            TaskStatusPending,
		Authorized:        req.Authorized,
		AllowedHosts:      allowedHosts,
		AllowedPaths:      slices.Clone(req.AllowedPaths),
		MaxRequests:       maxReq,
		MaxQPS:            maxQPS,
		WorkerCount:        workers,
		WorkerConcurrency:  workers,
		TimeoutMinutes:     timeoutMin,
		WrapupGraceSeconds: wrapupGraceSec,
		LLMChain:           slices.Clone(req.LLMChain),
		PlannerProfileID:   strings.TrimSpace(req.PlannerProfileID),
		WorkerProfileID:    strings.TrimSpace(req.WorkerProfileID),
		RetesterProfileID:  strings.TrimSpace(req.RetesterProfileID),
		Score:             100,
		Goals:             goals,
		Constraints:       constraints,
		TodoList:          todos,
		HumanHints:        make([]string, 0),
		Broadcasts:        make([]BroadcastItem, 0),
		CreatedAt:         now,
		Dye:               dye,
	}

	runner := &TaskRunner{
		manager:             m,
		task:                task,
		nodes:               nodes,
		edges:               make([]ExplorationEdge, 0),
		anchors:             make([]Anchor, 0),
		assetNodes:          make(map[string]graph.AssetNode),
		assetOrder:          make([]string, 0),
		assetEdges:          make([]graph.AssetEdge, 0),
		findings:            make([]Finding, 0),
		frontier:            make([]*Intent, 0),
		intentsByID:         make(map[string]*Intent),
		goalProven:          goalProven,
		traces:              make([]agent.TraceEntry, 0),
		broadcasts:          make([]BroadcastItem, 0),
		timeoutOverride:     req.TimeoutOverride,
		wrapupGraceOverride: req.WrapupGraceOverride,
		plannerWake:         make(chan struct{}, 1),
		frontierWake:        make(chan struct{}, 1),
	}

	// Seed 3-tier Asset Graph hierarchy (company -> domain -> url) for the target URL.
	seedNodes, seedEdges, _ := graph.BuildThreeTierAssets(graph.HierarchyInput{
		ProjectID: projectID,
		Company:   company,
		RawURL:    targetURL,
		Method:    http.MethodGet,
		Name:      "GET " + nonEmptyPath(parsed.Path),
		EntryType: "web",
		Tested:    false,
		TaskID:    taskID,
		Now:       now,
	})
	runner.upsertAssetBatch(context.Background(), seedNodes, seedEdges)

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

	m.mu.RLock()
	override := m.llmOverride
	m.mu.RUnlock()

	if override == nil && !m.llmPool.HasConfiguredProfile() {
		err := agent.ErrLLMNotConfigured
		runner.mu.Lock()
		runner.task.Status = TaskStatusFailed
		runner.task.Error = err.Error()
		runner.task.TerminalReason = TerminalReasonError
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

	return runner.start(override)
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
	broadcasts  []BroadcastItem

	sideQAMu sync.RWMutex
	sideQA   []SideQAItem

	activeWorkers       int
	paused              bool
	wrappingUp          bool
	resumeCh            chan struct{}
	deadlineCancel      context.CancelFunc
	plannerCancel       context.CancelFunc
	workerCancel        context.CancelFunc
	guard               *guardrails.Guard
	llmClient           agent.LLMClient
	toolbox             *agent.ToolBox
	timeoutOverride     time.Duration
	wrapupGraceOverride time.Duration
	wrapupGraceDur      time.Duration
	wrapupOnce          sync.Once

	plannerWake  chan struct{}
	frontierWake chan struct{}
	workersWG    sync.WaitGroup
	wg           sync.WaitGroup
}

func (r *TaskRunner) start(llmClient agent.LLMClient) error {
	r.mu.Lock()
	if r.task.Status == TaskStatusRunning || r.task.Status == TaskStatusPaused || r.task.Status == TaskStatusWrappingUp {
		r.mu.Unlock()
		return ErrTaskRunning
	}

	settings := r.manager.GetSettings()
	timeoutDur := r.timeoutOverride
	if timeoutDur <= 0 {
		timeoutDur = time.Duration(r.task.TimeoutMinutes) * time.Minute
	}
	if timeoutDur <= 0 {
		timeoutDur = time.Duration(settings.DefaultTimeoutMinutes) * time.Minute
	}
	graceDur := r.wrapupGraceOverride
	if graceDur <= 0 && r.task.WrapupGraceSeconds > 0 {
		graceDur = time.Duration(r.task.WrapupGraceSeconds) * time.Second
	}
	if graceDur <= 0 {
		graceDur = time.Duration(settings.WrapupGraceSeconds) * time.Second
	}

	now := time.Now().UTC()
	deadline := now.Add(timeoutDur)
	r.task.Status = TaskStatusRunning
	r.task.Error = ""
	r.task.TerminalReason = ""
	r.task.WrapupSummary = ""
	r.task.StartedAt = &now
	r.task.DeadlineAt = &deadline
	r.task.FinishedAt = nil
	r.paused = false
	r.wrappingUp = false
	r.wrapupOnce = sync.Once{}
	r.wrapupGraceDur = graceDur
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

	if baseTransport == nil {
		if tr, trErr := netproxy.NewHTTPTransport(settings.RequestProxyURL, settings.NoProxy); trErr == nil {
			baseTransport = tr
		}
	}

	var webSearcher *agent.WebSearcher
	if settings.WebSearch.Enabled {
		searchFallback := netproxy.ResolveProxy(settings.SearchProxyURL, settings.GlobalProxyURL)
		if ws, wsErr := agent.NewWebSearcher(settings.WebSearch, searchFallback, settings.NoProxy); wsErr == nil {
			webSearcher = ws
		}
	}

	var workerAllowedTools []string
	if wa, ok := r.manager.agents.GetAgent(agent.RoleWorker); ok && len(wa.EnabledTools) > 0 {
		workerAllowedTools = wa.EnabledTools
	}

	r.toolbox = agent.NewToolBox(agent.ToolBoxConfig{
		Guard:         r.guard,
		Store:         r.manager.store,
		BaseTransport: baseTransport,
		Meta: recorder.Meta{
			ProjectID: r.task.ProjectID,
			RunID:     r.task.ID,
		},
		MailChannel:  mailCh,
		WebSearch:    webSearcher,
		MCPManager:   r.manager.mcpManager,
		Sink:         r,
		ToolRegistry: r.manager.tools,
		AllowedTools: workerAllowedTools,
	})

	deadlineCtx, deadlineCancel := context.WithCancel(context.Background())
	plannerCtx, plannerCancel := context.WithCancel(context.Background())
	workerCtx, workerCancel := context.WithCancel(context.Background())
	r.deadlineCancel = deadlineCancel
	r.plannerCancel = plannerCancel
	r.workerCancel = workerCancel

	workerCount := r.task.WorkerConcurrency
	if workerCount <= 0 {
		workerCount = r.task.WorkerCount
	}
	if workerCount <= 0 {
		workerCount = settings.DefaultWorkerConcurrency
	}
	taskID := r.task.ID
	targetURL := r.task.TargetURL
	goalsCount := len(r.task.Goals)
	timeoutMin := r.task.TimeoutMinutes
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
	r.emitBroadcast("info", "lifecycle", "自主探索任务已启动", fmt.Sprintf("目标：%s，并发 Worker：%d，超时上限：%d 分钟", targetURL, workerCount, timeoutMin), "engine")
	r.emitBroadcast("info", "lifecycle", fmt.Sprintf("测试目标已就绪（共 %d 项）", goalsCount), "Planner 已开始基于双图谱制定探索计划", "planner")

	r.wg.Add(2 + workerCount)
	r.workersWG.Add(workerCount)
	go r.deadlineWatcher(deadlineCtx, timeoutDur)
	go r.plannerLoop(plannerCtx)
	for i := 1; i <= workerCount; i++ {
		workerID := fmt.Sprintf("worker-%d", i)
		go r.workerLoop(workerCtx, workerID)
	}

	r.wakePlanner()
	return nil
}

func (r *TaskRunner) deadlineWatcher(ctx context.Context, timeoutDur time.Duration) {
	defer r.wg.Done()
	timer := time.NewTimer(timeoutDur)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return
	case <-timer.C:
		r.triggerGracefulWrapup(
			TerminalReasonTimeoutWrapup,
			"任务到达超时上限，进入优雅收尾阶段",
			fmt.Sprintf("已停止派发新意图，等待在途 Worker 完成当前步骤（最长宽限 %d 秒）", int(r.wrapupGraceDur.Seconds())),
		)
	}
}

func (r *TaskRunner) triggerGracefulWrapup(reason, title, detail string) {
	r.wrapupOnce.Do(func() {
		r.mu.Lock()
		if r.task.Status == TaskStatusCompleted || r.task.Status == TaskStatusStopped || r.task.Status == TaskStatusFailed {
			r.mu.Unlock()
			return
		}
		if r.paused && r.resumeCh != nil {
			close(r.resumeCh)
			r.resumeCh = nil
			r.paused = false
		}
		r.wrappingUp = true
		r.task.Status = TaskStatusWrappingUp
		plannerCancel := r.plannerCancel
		workerCancel := r.workerCancel
		deadlineCancel := r.deadlineCancel
		graceDur := r.wrapupGraceDur
		taskID := r.task.ID
		r.mu.Unlock()

		now := time.Now().UTC()
		r.manager.publish(ActivityEvent{
			ID:        newID("evt"),
			TaskID:    taskID,
			Type:      EventTaskStatus,
			Actor:     "engine",
			Message:   title,
			Data:      map[string]any{"status": TaskStatusWrappingUp, "reason": reason},
			Timestamp: now,
		})
		r.emitBroadcast("warn", "wrapup", title, detail, "engine")

		if deadlineCancel != nil {
			deadlineCancel()
		}
		if plannerCancel != nil {
			plannerCancel()
		}
		// Wake idle workers so they see wrappingUp and exit immediately.
		for i := 0; i < 16; i++ {
			r.wakeWorkers()
		}

		// Wait up to graceDur for in-flight workers to finish their current step cleanly.
		workersDone := make(chan struct{})
		go func() {
			r.workersWG.Wait()
			close(workersDone)
		}()

		if graceDur <= 0 {
			graceDur = 5 * time.Second
		}
		select {
		case <-workersDone:
		case <-time.After(graceDur):
			if workerCancel != nil {
				workerCancel()
			}
			<-workersDone
		}

		if workerCancel != nil {
			workerCancel()
		}

		summary := r.buildWrapupSummary(reason)
		finNow := time.Now().UTC()

		r.mu.Lock()
		if r.task.Status == TaskStatusStopped {
			r.mu.Unlock()
			return
		}
		r.task.Status = TaskStatusCompleted
		r.task.TerminalReason = reason
		r.task.WrapupSummary = summary
		r.task.FinishedAt = &finNow
		if r.guard != nil {
			r.task.RequestsUsed = r.guard.Used()
		}
		r.task.Score = computeDefenseScore(r.findings)
		r.mu.Unlock()

		r.emitBroadcast("success", "wrapup", "任务优雅收尾完成", summary, "engine")
		r.manager.publish(ActivityEvent{
			ID:        newID("evt"),
			TaskID:    taskID,
			Type:      EventTaskStatus,
			Actor:     "engine",
			Message:   "任务已优雅收尾并完成",
			Data:      map[string]any{"status": TaskStatusCompleted, "terminal_reason": reason, "wrapup_summary": summary},
			Timestamp: finNow,
		})
	})
}

func (r *TaskRunner) isWrappingUp() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.wrappingUp
}

func (r *TaskRunner) buildWrapupSummary(reason string) string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	assetCount := 0
	for _, id := range r.assetOrder {
		if a, ok := r.assetNodes[id]; ok && (a.NodeType == graph.NodeTypeURL || a.NodeType == graph.NodeTypeEndpoint) {
			assetCount++
		}
	}
	if assetCount == 0 {
		assetCount = len(r.assetOrder)
	}

	todoDone := 0
	for _, td := range r.task.TodoList {
		if td.Status == "done" {
			todoDone++
		}
	}

	crit, high, med, low := 0, 0, 0, 0
	for _, f := range r.findings {
		switch strings.ToLower(f.Severity) {
		case graph.SeverityCritical:
			crit++
		case graph.SeverityHigh:
			high++
		case graph.SeverityMedium:
			med++
		case graph.SeverityLow:
			low++
		}
	}

	reasonText := "全部目标已验证完成"
	recommend := "建议针对已发现的高危缺陷逐项加固并通过「一键复测」验证修复效果。"
	switch reason {
	case TerminalReasonTimeoutWrapup:
		reasonText = "任务到达超时上限并已完成优雅收尾"
		recommend = "仍有部分探索目标未完全穷举，可适当调大超时时间或增加并发 Worker 后复跑未完成项。"
	case TerminalReasonBudgetExhausted:
		reasonText = "已达到请求预算上限并完成优雅收尾"
		recommend = "可结合已发现的高风险入口，在下一轮适当提高请求预算做定向深挖。"
	case TerminalReasonManualStop:
		reasonText = "任务由人工手动停止"
	}

	return fmt.Sprintf(
		"%s。共测绘资产节点 %d 个，确认安全缺陷 %d 项（严重 %d / 高危 %d / 中危 %d / 低危 %d），Todo 完成度 %d/%d，当前防御评分 %d/100。%s",
		reasonText, assetCount, len(r.findings), crit, high, med, low, todoDone, len(r.task.TodoList), computeDefenseScore(r.findings), recommend,
	)
}

func (r *TaskRunner) emitBroadcast(level, category, title, detail, worker string) {
	now := time.Now().UTC()
	r.mu.Lock()
	item := BroadcastItem{
		ID:        newID("bc"),
		TaskID:    r.task.ID,
		Level:     level,
		Category:  category,
		Title:     title,
		Detail:    detail,
		Worker:    worker,
		CreatedAt: now,
	}
	r.broadcasts = append(r.broadcasts, item)
	if len(r.broadcasts) > 200 {
		r.broadcasts = r.broadcasts[len(r.broadcasts)-200:]
	}
	taskID := r.task.ID
	r.mu.Unlock()

	r.manager.appendGlobalBroadcast(item)
	r.manager.publish(ActivityEvent{
		ID:      newID("evt"),
		TaskID:  taskID,
		Type:    EventBroadcast,
		Actor:   nonEmptyWorker(worker),
		Message: title,
		Data: map[string]any{
			"broadcast_id": item.ID,
			"level":        item.Level,
			"category":     item.Category,
			"title":        item.Title,
			"detail":       item.Detail,
			"worker":       item.Worker,
		},
		Timestamp: now,
	})
}

func (r *TaskRunner) chatForRole(ctx context.Context, role string, req agent.ChatRequest) (agent.ChatResponse, error) {
	r.mu.RLock()
	override := r.llmClient
	taskChain := slices.Clone(r.task.LLMChain)
	var roleOverride string
	switch role {
	case agent.RolePlanner:
		roleOverride = r.task.PlannerProfileID
	case agent.RoleWorker:
		roleOverride = r.task.WorkerProfileID
	case agent.RoleRetester:
		roleOverride = r.task.RetesterProfileID
	}
	r.mu.RUnlock()

	if override != nil {
		return override.ChatWithTools(ctx, req)
	}

	resp, _, err := r.manager.llmPool.ChatForRole(ctx, role, taskChain, roleOverride, req, func(from, to agent.LLMProfile, failErr error) {
		r.emitBroadcast(
			"warn",
			"llm_failover",
			fmt.Sprintf("模型自动切换：%s -> %s", from.Name, to.Name),
			fmt.Sprintf("角色 %s 调用 %s 失败（%v），已自动降级切换至 %s", role, from.Model, failErr, to.Model),
			role,
		)
	})
	return resp, err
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
	deadlineCancel := r.deadlineCancel
	plannerCancel := r.plannerCancel
	workerCancel := r.workerCancel
	if r.paused && r.resumeCh != nil {
		close(r.resumeCh)
		r.resumeCh = nil
		r.paused = false
	}
	if r.task.Status == TaskStatusRunning || r.task.Status == TaskStatusPaused || r.task.Status == TaskStatusWrappingUp {
		r.task.Status = TaskStatusStopped
		r.task.TerminalReason = TerminalReasonManualStop
		now := time.Now().UTC()
		r.task.FinishedAt = &now
	}
	taskID := r.task.ID
	r.mu.Unlock()

	if deadlineCancel != nil {
		deadlineCancel()
	}
	if plannerCancel != nil {
		plannerCancel()
	}
	if workerCancel != nil {
		workerCancel()
	}
	r.wg.Wait()

	r.emitBroadcast("warn", "lifecycle", "任务已手动停止", "人工触发停止操作，全部 Worker 已安全退出", "engine")
	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventTaskStatus,
		Actor:     "engine",
		Message:   "任务已手动停止",
		Data:      map[string]any{"status": TaskStatusStopped, "terminal_reason": TerminalReasonManualStop},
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
	r.emitBroadcast("info", "human", "收到人工引导提示", hint, "human")
	r.wakePlanner()
	return node
}

// --- GraphSink implementation (called by Worker ToolBox) ---

func (r *TaskRunner) upsertAssetBatch(ctx context.Context, nodes []graph.AssetNode, edges []graph.AssetEdge) {
	r.mu.Lock()
	edgeSeen := make(map[string]struct{}, len(r.assetEdges))
	for _, e := range r.assetEdges {
		edgeSeen[e.ID] = struct{}{}
	}
	for _, n := range nodes {
		if existing, ok := r.assetNodes[n.ID]; ok {
			if existing.Metadata == nil {
				existing.Metadata = make(map[string]any)
			}
			maps.Copy(existing.Metadata, n.Metadata)
			r.assetNodes[n.ID] = existing
		} else {
			r.assetNodes[n.ID] = n
			r.assetOrder = append(r.assetOrder, n.ID)
		}
	}
	for _, e := range edges {
		if _, ok := edgeSeen[e.ID]; !ok {
			r.assetEdges = append(r.assetEdges, e)
			edgeSeen[e.ID] = struct{}{}
		}
	}
	r.mu.Unlock()

	for _, n := range nodes {
		_ = r.manager.graphStore.UpsertAssetNode(ctx, n)
	}
	for _, e := range edges {
		_ = r.manager.graphStore.UpsertAssetEdge(ctx, e)
	}
}

func (r *TaskRunner) RecordAsset(ctx context.Context, input agent.AssetInput) (string, error) {
	now := time.Now().UTC()
	r.mu.RLock()
	projectID := r.task.ProjectID
	taskID := r.task.ID
	targetURL := r.task.TargetURL
	company := r.task.Company
	r.mu.RUnlock()

	nt := strings.ToLower(strings.TrimSpace(input.NodeType))
	if nt == graph.NodeTypeDefenseControl {
		// Attach defense_control as a leaf node under ParentID (or target URL node).
		defID := graph.DeterministicAssetID("def", projectID+"|"+strings.ToLower(strings.TrimSpace(input.Name)))
		meta := make(map[string]any)
		maps.Copy(meta, input.Metadata)
		meta["company"] = company
		meta["domain"] = graph.NormalizeDomain(targetURL)
		if _, ok := meta["control_type"]; !ok {
			meta["control_type"] = strings.ToLower(strings.TrimSpace(input.Name))
		}
		node := graph.AssetNode{
			ID:        defID,
			ProjectID: projectID,
			NodeType:  graph.NodeTypeDefenseControl,
			Name:      input.Name,
			Metadata:  meta,
			CreatedAt: now,
		}
		var edges []graph.AssetEdge
		parentID := strings.TrimSpace(input.ParentID)
		if parentID != "" {
			rel := strings.TrimSpace(input.Relation)
			if rel == "" {
				rel = graph.RelProtectedBy
			}
			edges = append(edges, graph.AssetEdge{
				ID:           graph.DeterministicAssetID("aedge", projectID+"|"+parentID+"|"+defID+"|"+rel),
				ProjectID:    projectID,
				SourceNodeID: parentID,
				TargetNodeID: defID,
				Relation:     rel,
				CreatedAt:    now,
			})
		}
		r.upsertAssetBatch(ctx, []graph.AssetNode{node}, edges)
		r.manager.publish(ActivityEvent{
			ID:        newID("evt"),
			TaskID:    taskID,
			Type:      EventGraphUpdated,
			Actor:     "worker",
			Message:   fmt.Sprintf("发现防御控件 %s", input.Name),
			Data:      map[string]any{"asset_id": defID, "node_type": graph.NodeTypeDefenseControl, "name": input.Name},
			Timestamp: now,
		})
		r.emitBroadcast("info", "asset", "发现防御控件", input.Name, "worker")
		r.wakePlanner()
		return defID, nil
	}

	// Resolve URL for 3-tier hierarchy (company -> domain -> url).
	rawURL := ""
	method := ""
	if input.Metadata != nil {
		if u, ok := input.Metadata["url"].(string); ok {
			rawURL = strings.TrimSpace(u)
		}
		if m, ok := input.Metadata["method"].(string); ok {
			method = strings.TrimSpace(m)
		}
		if c, ok := input.Metadata["company"].(string); ok && strings.TrimSpace(c) != "" {
			company = strings.TrimSpace(c)
		}
	}
	if rawURL == "" {
		// Extract path/URL from input.Name (e.g. "POST /custom-signup/v9/create" or "/custom-signup/v9/create")
		parts := strings.Fields(strings.TrimSpace(input.Name))
		candidate := strings.TrimSpace(input.Name)
		if len(parts) >= 2 && isHTTPMethod(parts[0]) {
			if method == "" {
				method = strings.ToUpper(parts[0])
			}
			candidate = parts[1]
		}
		rawURL = resolveRetestURL(targetURL, candidate)
	} else {
		rawURL = resolveRetestURL(targetURL, rawURL)
	}

	nodes, edges, urlNodeID := graph.BuildThreeTierAssets(graph.HierarchyInput{
		ProjectID: projectID,
		Company:   company,
		RawURL:    rawURL,
		Method:    method,
		Name:      input.Name,
		Tested:    true,
		TaskID:    taskID,
		Metadata:  input.Metadata,
		Now:       now,
	})

	r.mu.RLock()
	_, existed := r.assetNodes[urlNodeID]
	r.mu.RUnlock()

	r.upsertAssetBatch(ctx, nodes, edges)

	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventGraphUpdated,
		Actor:     "worker",
		Message:   fmt.Sprintf("发现新资产 [%s] %s", graph.NodeTypeURL, input.Name),
		Data:      map[string]any{"asset_id": urlNodeID, "node_type": graph.NodeTypeURL, "name": input.Name, "url": rawURL},
		Timestamp: now,
	})
	if !existed {
		r.emitBroadcast("info", "asset", fmt.Sprintf("发现新资产：%s", input.Name), rawURL, "worker")
	}
	r.wakePlanner()
	return urlNodeID, nil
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
	bcLevel := "warn"
	if sev == graph.SeverityCritical || sev == graph.SeverityHigh {
		bcLevel = "critical"
	}
	r.emitBroadcast(bcLevel, "finding", fmt.Sprintf("确认 [%s] 缺陷：%s", strings.ToUpper(sev), input.Title), input.Summary, "worker")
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

	maxRounds := r.manager.maxPlannerRounds
	if maxRounds <= 0 {
		if pa, ok := r.manager.agents.GetAgent(agent.RolePlanner); ok && pa.MaxTurns > 0 {
			maxRounds = pa.MaxTurns
		} else {
			maxRounds = defaultMaxPlannerRounds
		}
	}

	idleRounds := 0
	for round := 1; round <= maxRounds; round++ {
		select {
		case <-ctx.Done():
			return
		case <-r.plannerWake:
		}

		if !r.waitIfPaused(ctx) || r.isWrappingUp() {
			return
		}

		if r.isDoneByState() {
			r.finishTask(TaskStatusCompleted, TerminalReasonGoalProven, "", "所有测试目标已验证完成")
			return
		}

		// Sync request count from guard.
		r.syncRequestsUsed()
		if r.guard != nil && r.guard.Used() >= r.task.MaxRequests {
			go r.triggerGracefulWrapup(
				TerminalReasonBudgetExhausted,
				"请求预算已耗尽，进入优雅收尾阶段",
				fmt.Sprintf("已消耗 %d/%d 次染色请求，等待在途 Worker 收尾汇总", r.guard.Used(), r.task.MaxRequests),
			)
			return
		}

		sysPrompt := plannerSystemPrompt
		if pa, ok := r.manager.agents.GetAgent(agent.RolePlanner); ok && strings.TrimSpace(pa.SystemPrompt) != "" {
			sysPrompt = pa.SystemPrompt
		}
		sysPrompt += r.manager.skills.BuildPromptAppendix()

		digest := r.buildDualGraphDigest()
		resp, err := r.chatForRole(ctx, agent.RolePlanner, agent.ChatRequest{
			SystemPrompt: sysPrompt,
			Messages: []agent.Message{
				{Role: "user", Content: digest},
			},
			Tools:       plannerToolDefinitions(),
			Temperature: 0.2,
		})
		if err != nil {
			if ctx.Err() != nil || r.isWrappingUp() {
				return
			}
			r.finishTask(TaskStatusFailed, TerminalReasonError, err.Error(), fmt.Sprintf("Planner 调用模型失败：%v", err))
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
				if !r.isWrappingUp() && r.applyDispatchIntent(tc.Arguments) {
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
			r.finishTask(TaskStatusCompleted, TerminalReasonGoalProven, "", msg)
			return
		}

		if dispatched == 0 && pendingWork == 0 {
			idleRounds++
			if idleRounds >= 2 {
				r.finishTask(TaskStatusCompleted, TerminalReasonGoalProven, "", "探索队列已清空，任务完成")
				return
			}
			r.wakePlanner()
		}
	}

	r.finishTask(TaskStatusCompleted, TerminalReasonGoalProven, "", "已达到最大规划轮次，任务完成")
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
	r.emitBroadcast("info", "planner", fmt.Sprintf("派发意图：%s", intent.Title), intent.Instruction, "planner")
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
	defer r.workersWG.Done()
	defer r.wg.Done()

	for {
		if !r.waitIfPaused(ctx) {
			return
		}
		if r.isWrappingUp() {
			return
		}

		intent := r.claimNextIntent(workerID)
		if intent == nil {
			if r.isWrappingUp() {
				return
			}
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

	if r.wrappingUp {
		return nil
	}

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

	maxTurns := r.manager.maxWorkerTurns
	if maxTurns <= 0 {
		if wa, ok := r.manager.agents.GetAgent(agent.RoleWorker); ok && wa.MaxTurns > 0 {
			maxTurns = wa.MaxTurns
		} else {
			maxTurns = defaultMaxWorkerTurns
		}
	}
	sysPrompt := workerSystemPrompt
	if wa, ok := r.manager.agents.GetAgent(agent.RoleWorker); ok && strings.TrimSpace(wa.SystemPrompt) != "" {
		sysPrompt = wa.SystemPrompt
	}
	sysPrompt += r.manager.skills.BuildPromptAppendix()

	for turn := 1; turn <= maxTurns; turn++ {
		if !r.waitIfPaused(ctx) {
			return
		}
		if ctx.Err() != nil {
			return
		}

		resp, err := r.chatForRole(ctx, agent.RoleWorker, agent.ChatRequest{
			SystemPrompt: sysPrompt,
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

		// If wrap-up was triggered during this turn, finish cleanly after completing in-flight tool calls.
		if r.isWrappingUp() {
			if finalSummary == "" {
				finalSummary = "收到优雅收尾指令，已完成当前探测步骤并保存证据"
			}
			break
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

	if baseTransport == nil {
		settings := r.manager.GetSettings()
		if tr, trErr := netproxy.NewHTTPTransport(settings.RequestProxyURL, settings.NoProxy); trErr == nil {
			baseTransport = tr
		}
	}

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

	if allBlockedText := summary; taskSnap.RetesterProfileID != "" && r.llmClient == nil && r.manager.llmPool.HasConfiguredProfile() {
		retestPrompt := agent.DefaultRetesterSystemPrompt
		if spec, ok := r.manager.agents.GetAgent(agent.RoleRetester); ok && strings.TrimSpace(spec.SystemPrompt) != "" {
			retestPrompt = spec.SystemPrompt
		}
		llmCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		resp, llmErr := r.chatForRole(llmCtx, agent.RoleRetester, agent.ChatRequest{
			SystemPrompt: retestPrompt,
			Messages: []agent.Message{
				{
					Role: "user",
					Content: fmt.Sprintf("缺陷标题：%s\n入口：%s\n初步复测判定：%s\n重放摘要：%s\n请用一句简短中文总结复测结论与建议。",
						target.Title, target.EntryPoint, newStatus, allBlockedText),
				},
			},
			Temperature: 0.1,
			MaxTokens:   256,
		})
		cancel()
		if llmErr == nil && strings.TrimSpace(resp.Content) != "" {
			summary = allBlockedText + " | AI复测结论：" + strings.TrimSpace(resp.Content)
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

func (r *TaskRunner) finishTask(status TaskStatus, terminalReason, errMsg, message string) {
	now := time.Now().UTC()
	var summary string
	if status == TaskStatusCompleted {
		summary = r.buildWrapupSummary(terminalReason)
	}

	r.mu.Lock()
	if r.task.Status == TaskStatusStopped || r.task.Status == TaskStatusCompleted {
		r.mu.Unlock()
		return
	}
	r.task.Status = status
	r.task.TerminalReason = terminalReason
	r.task.Error = errMsg
	if summary != "" {
		r.task.WrapupSummary = summary
	}
	r.task.FinishedAt = &now
	if r.guard != nil {
		r.task.RequestsUsed = r.guard.Used()
	}
	r.task.Score = computeDefenseScore(r.findings)
	deadlineCancel := r.deadlineCancel
	plannerCancel := r.plannerCancel
	workerCancel := r.workerCancel
	taskID := r.task.ID
	r.mu.Unlock()

	if deadlineCancel != nil {
		deadlineCancel()
	}
	if plannerCancel != nil {
		plannerCancel()
	}
	if workerCancel != nil {
		workerCancel()
	}

	bcLevel := "success"
	if status == TaskStatusFailed {
		bcLevel = "critical"
	}
	bcDetail := summary
	if bcDetail == "" {
		bcDetail = message
	}
	r.emitBroadcast(bcLevel, "lifecycle", message, bcDetail, "engine")

	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventTaskStatus,
		Actor:     "engine",
		Message:   message,
		Data:      map[string]any{"status": status, "error": errMsg, "terminal_reason": terminalReason},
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
	cp.LLMChain = slices.Clone(r.task.LLMChain)
	cp.Goals = slices.Clone(r.task.Goals)
	cp.Constraints = slices.Clone(r.task.Constraints)
	cp.TodoList = slices.Clone(r.task.TodoList)
	cp.HumanHints = slices.Clone(r.task.HumanHints)
	cp.Broadcasts = slices.Clone(r.broadcasts)
	if r.task.StartedAt != nil {
		t := *r.task.StartedAt
		cp.StartedAt = &t
	}
	if r.task.DeadlineAt != nil {
		t := *r.task.DeadlineAt
		cp.DeadlineAt = &t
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

func (r *TaskRunner) snapshotBroadcasts() []BroadcastItem {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if len(r.broadcasts) == 0 {
		return make([]BroadcastItem, 0)
	}
	return slices.Clone(r.broadcasts)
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

func nonEmptyPath(p string) string {
	if strings.TrimSpace(p) == "" {
		return "/"
	}
	return p
}

func nonEmptyWorker(w string) string {
	if strings.TrimSpace(w) == "" {
		return "engine"
	}
	return w
}

func isHTTPMethod(s string) bool {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead, http.MethodOptions:
		return true
	default:
		return false
	}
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
